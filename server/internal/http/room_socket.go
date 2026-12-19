package http

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cowatch/internal/domain/room"
	"github.com/cowatch/internal/model"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type roomSocket struct {
	id        uuid.UUID
	privateID model.PrivateID
	conn      *websocket.Conn
	room      *room.Room
	done      chan struct{}
	stopOnce  sync.Once
	outbound  chan outboundMessage

	failedPingCount uint8
	pingSentAt      time.Time
	pingDone        chan bool
}

type roomPing struct {
	payload string
	sentAt  time.Time
}

const (
	roomSubprotocol = "cowatch.v1.json"
	maxRoomMessage  = 512
	decimalBase     = 10

	pingTotalFails  = 3
	pingPeriod      = 10 * time.Second
	pongWait        = 5 * time.Second
	socketWriteWait = 15 * time.Second
	socketCloseWait = 2 * time.Second
)

func (s *Server) joinRoom(w http.ResponseWriter, r *http.Request, user *model.User) {
	id, err := uuid.Parse(r.PathValue("roomId"))
	if err != nil {
		sendRoomError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	requestedRoom, exists := s.findRoom(room.RoomID(id.String()))
	if !exists {
		sendRoomError(w, http.StatusNotFound, "room_not_found")
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		sendRoomError(w, http.StatusBadRequest, "invalid_upgrade")
		return
	}
	if !slices.Contains(websocket.Subprotocols(r), roomSubprotocol) {
		sendRoomError(w, http.StatusBadRequest, "unsupported_protocol")
		return
	}

	if s.isInExistingRoom(user) {
		sendRoomError(w, http.StatusConflict, "already_connected")
		return
	}

	upgrader := *s.upgrader
	upgrader.Subprotocols = []string{roomSubprotocol}
	upgrader.Error = func(w http.ResponseWriter, _ *http.Request, _ int, _ error) {
		sendRoomError(w, http.StatusBadRequest, "invalid_upgrade")
	}
	s.upgradeRoomSocket(w, r, requestedRoom, user, &upgrader)
}

func (s *Server) upgradeRoomSocket(w http.ResponseWriter, r *http.Request, requestedRoom *room.Room, user *model.User, upgrader *websocket.Upgrader) {
	switch err := requestedRoom.ReserveJoin(user.Id); {
	case errors.Is(err, room.ErrRoomFull):
		sendRoomError(w, http.StatusConflict, "room_full")
		return
	case err != nil:
		sendRoomError(w, http.StatusNotFound, "room_not_found")
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		requestedRoom.CancelJoin(user.Id)
		return
	}
	socket := &roomSocket{
		id: uuid.New(), privateID: user.Id, conn: conn, room: requestedRoom,
		done: make(chan struct{}), outbound: make(chan outboundMessage, 128),
		pingDone: make(chan bool),
	}
	s.mu.Lock()
	s.sockets[socket.id] = socket
	s.mu.Unlock()
	if !requestedRoom.Join(user, socket.id) {
		s.closeRoomSocket(socket)
		return
	}

	s.mu.Lock()
	s.privateIDInRoom[user.Id] = requestedRoom
	s.mu.Unlock()

	go socket.readPump(s)
	go socket.writePump()
}

func (socket *roomSocket) readPump(server *Server) {
	defer server.closeRoomSocket(socket)

	socket.conn.SetReadLimit(maxRoomMessage)
	socket.conn.SetPongHandler(socket.handlePong)

	leaving := false

	for {
		kind, message, err := socket.conn.ReadMessage()
		if err != nil {
			log.Printf("(%s) Error while reading next message %s", socket.privateID, err.Error())
			return
		}

		if leaving {
			continue
		}

		log.Printf("(%s) Received message: %s", socket.privateID, message)

		isTextMessage := kind == websocket.TextMessage
		if isTextMessage {
			leaving = socket.dispatchCommand(message)
		}
	}
}

func (socket *roomSocket) dispatchCommand(message []byte) (leaving bool) {
	var command room.Command
	if err := json.Unmarshal(message, &command); err != nil {
		return false
	}

	hasRequestID := len(strings.TrimSpace(command.RequestID)) > 0
	hasObject := len(command.Data) > 0 && command.Data[0] == '{'
	if !hasRequestID || !hasObject || len(command.Type) == 0 {
		return false
	}

	request := room.Request{ID: command.RequestID, PrivateID: socket.privateID, SocketID: socket.id}

	switch command.Type {
	case room.CommandRoomLeave:
		socket.room.Leave(request)
		return true

	case room.CommandRoomAdminSet:
		var data room.RoomAdminSet
		if err := json.Unmarshal(command.Data, &data); err != nil {
			return false
		}

		hasRoleChange := data.MemberID != nil && data.IsAdministrator != nil
		if hasRoleChange {
			socket.room.SetAdministrator(request, *data.MemberID, *data.IsAdministrator)
		}

	case room.CommandRoomPolicySet:
		var data room.RoomPolicySet
		if err := json.Unmarshal(command.Data, &data); err != nil {
			return false
		}

		if policy, complete := data.FullPolicy(); complete {
			socket.room.SetPolicy(request, policy)
		}

	case room.CommandQueueAdd:
		var data room.QueueAdd
		if err := json.Unmarshal(command.Data, &data); err == nil && data.YouTubeID != nil {
			socket.room.AddVideo(request, *data.YouTubeID)
		}

	case room.CommandQueueRemove:
		var data room.QueueRemove
		if err := json.Unmarshal(command.Data, &data); err != nil {
			return false
		}

		hasIndex := data.Index != nil && data.ExpectedVersion != nil
		if hasIndex {
			socket.room.RemoveVideo(request, *data.Index, *data.ExpectedVersion)
		}

	case room.CommandQueueMove:
		var data room.QueueMove
		if err := json.Unmarshal(command.Data, &data); err != nil {
			return false
		}

		hasMove := data.FromIndex != nil && data.ToIndex != nil && data.ExpectedVersion != nil
		if hasMove {
			socket.room.MoveVideo(request, *data.FromIndex, *data.ToIndex, *data.ExpectedVersion)
		}
	}

	return false
}

func (socket *roomSocket) stop() {
	socket.stopOnce.Do(func() {
		close(socket.done)
		socket.conn.Close()
	})
}

func (socket *roomSocket) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer ticker.Stop()
	defer socket.stop()

	for {
		select {
		case <-socket.done:
			return
		case <-ticker.C:
			if err := socket.sendPing(); err != nil {
				return
			}
		case message := <-socket.outbound:
			socket.conn.SetWriteDeadline(time.Now().Add(socketWriteWait))
			if err := socket.conn.WriteMessage(websocket.TextMessage, message.data); err != nil {
				return
			}

			if message.final {
				socket.awaitCloseReply()
				return
			}
		}
	}
}

func (socket *roomSocket) awaitCloseReply() {
	err := socket.conn.NetConn().SetReadDeadline(time.Time{})
	if err != nil {
		return
	}

	payload := websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")
	if err := socket.conn.WriteControl(websocket.CloseMessage, payload, time.Now().Add(socketWriteWait)); err != nil {
		return
	}

	timer := time.NewTimer(socketCloseWait)
	defer timer.Stop()
	select {
	case <-socket.done:
	case <-timer.C:
	}
}

func (socket *roomSocket) sendPing() error {
	socket.pingSentAt = time.Now()
	deadline := socket.pingSentAt.Add(pongWait)

	if socket.failedPingCount >= pingTotalFails-1 {
		log.Printf("(%s) Setup disconnect attempt", socket.privateID)
		if err := socket.conn.SetReadDeadline(deadline); err != nil {
			return err
		}
	}

	log.Printf("(%s) Sent ping", socket.privateID)
	err := socket.conn.WriteControl(websocket.PingMessage, nil, deadline)

	if err != nil {
		return err
	}

	pingDeadline := time.NewTimer(pongWait)
	go func() {
		select {
		case <-pingDeadline.C:
			socket.failedPingCount++
			log.Printf("(%s) Failed to receive ping on time (%d)", socket.privateID, socket.failedPingCount)
		case <-socket.pingDone:
			socket.failedPingCount = 0
			pingDeadline.Stop()
		}
	}()

	return nil
}

func (socket *roomSocket) handlePong(payload string) error {
	receivedAt := time.Now()

	log.Printf("(%s) Received pong", socket.privateID)
	socket.pingDone <- true

	if err := socket.conn.SetReadDeadline(time.Time{}); err != nil {
		return err
	}

	latency := receivedAt.Sub(socket.pingSentAt)
	socket.room.RecordLatency(socket.privateID, socket.id, int(latency.Milliseconds()))
	return nil
}

func (s *Server) closeRoomSocket(socket *roomSocket) {
	log.Printf("(%s) Closing connection", socket.privateID)
	socket.stop()
	s.mu.Lock()
	delete(s.sockets, socket.id)
	delete(s.privateIDInRoom, socket.privateID)
	s.mu.Unlock()
	socket.room.Disconnect(socket.privateID, socket.id)
}
