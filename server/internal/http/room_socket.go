package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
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

	heartbeatMu  sync.Mutex
	pingSequence uint64
	pendingPings []roomPing
}

type roomPing struct {
	payload string
	sentAt  time.Time
}

var errPongTimeout = errors.New("room heartbeat timed out")

const (
	roomSubprotocol = "cowatch.v1.json"
	maxRoomMessage  = 512
	decimalBase     = 10
	pingPeriod      = 10 * time.Second
	pongWait        = 15 * time.Second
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
	}
	s.mu.Lock()
	s.sockets[socket.id] = socket
	s.mu.Unlock()
	if !requestedRoom.Join(user, socket.id) {
		s.closeRoomSocket(socket)
		return
	}

	go s.readPump(socket)
	go socket.writePump()
}

func (s *Server) readPump(socket *roomSocket) {
	defer s.closeRoomSocket(socket)

	socket.conn.SetReadLimit(maxRoomMessage)
	socket.conn.SetPongHandler(socket.handlePong)

	leaving := false

	for {
		kind, message, err := socket.conn.ReadMessage()
		if err != nil {
			return
		}

		if leaving {
			continue
		}

		var command room.RoomLeaveCommand

		if kind != websocket.TextMessage || json.Unmarshal(message, &command) != nil ||
			command.Data == nil || strings.TrimSpace(command.RequestID) == "" {
			continue
		}

		isLeave := command.Type == room.CommandRoomLeave
		if isLeave {
			leaving = true
			socket.room.Leave(socket.privateID, socket.id, command.RequestID)
		}
	}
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
	socket.heartbeatMu.Lock()
	socket.pendingPings = nil
	err := socket.conn.NetConn().SetReadDeadline(time.Time{})
	socket.heartbeatMu.Unlock()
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
	socket.heartbeatMu.Lock()

	now := time.Now()
	if socket.pongOverdue(now) {
		socket.heartbeatMu.Unlock()
		return errPongTimeout
	}

	socket.pingSequence++
	payload := strconv.FormatUint(socket.pingSequence, decimalBase)
	socket.pendingPings = append(socket.pendingPings, roomPing{payload: payload, sentAt: now})
	deadline := socket.pendingPings[0].sentAt.Add(pongWait)
	err := socket.conn.NetConn().SetReadDeadline(deadline)
	socket.heartbeatMu.Unlock()
	if err != nil {
		return err
	}

	return socket.conn.WriteControl(websocket.PingMessage, []byte(payload), deadline)
}

func (socket *roomSocket) handlePong(payload string) error {
	receivedAt := time.Now()
	socket.heartbeatMu.Lock()
	if socket.pongOverdue(receivedAt) {
		socket.heartbeatMu.Unlock()
		return errPongTimeout
	}

	index := slices.IndexFunc(socket.pendingPings, func(ping roomPing) bool {
		return ping.payload == payload
	})
	if index == -1 {
		socket.heartbeatMu.Unlock()
		return nil
	}

	latency := receivedAt.Sub(socket.pendingPings[index].sentAt)
	socket.pendingPings = slices.Delete(socket.pendingPings, 0, index+1)

	var deadline time.Time
	if len(socket.pendingPings) > 0 {
		deadline = socket.pendingPings[0].sentAt.Add(pongWait)
	}
	err := socket.conn.NetConn().SetReadDeadline(deadline)
	socket.heartbeatMu.Unlock()
	if err != nil {
		return err
	}

	socket.room.RecordLatency(socket.privateID, socket.id, int(latency.Milliseconds()))
	return nil
}

func (socket *roomSocket) pongOverdue(now time.Time) bool {
	return len(socket.pendingPings) > 0 && !now.Before(socket.pendingPings[0].sentAt.Add(pongWait))
}

func (s *Server) closeRoomSocket(socket *roomSocket) {
	socket.stop()
	s.mu.Lock()
	delete(s.sockets, socket.id)
	s.mu.Unlock()
	socket.room.Disconnect(socket.privateID, socket.id)
}
