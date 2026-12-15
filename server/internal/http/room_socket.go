package http

import (
	"errors"
	"log"
	"net/http"
	"slices"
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
}

const (
	roomSubprotocol = "cowatch.v1.json"
	maxRoomMessage  = 512
	pingPeriod      = 10 * time.Second
	pongWait        = (pingPeriod * 3) / 2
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
		id: uuid.New(), privateID: user.Id, conn: conn, room: requestedRoom, done: make(chan struct{}),
	}
	s.mu.Lock()
	s.sockets[socket.id] = socket
	s.mu.Unlock()
	if !requestedRoom.Join(user, socket.id) {
		s.closeRoomSocket(socket)
		return
	}

	log.Printf("Setup pumps for %q", socket.privateID)
	go s.readPump(socket)
	go s.ping(socket)
}

func (s *Server) readPump(socket *roomSocket) {
	defer s.closeRoomSocket(socket)

	socket.conn.SetReadLimit(maxRoomMessage)
	// First call will be delayed by pingPeriod
	socket.conn.SetReadDeadline(time.Now().Add(pingPeriod + pongWait))
	socket.conn.SetPongHandler(func(string) error {
		return socket.conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	var message []byte
	var err error

	for {
		if _, message, err = socket.conn.ReadMessage(); err != nil {
			log.Println("Failed while reading: ", err)
			return
		}

		log.Println("Message: ", string(message))
	}
}

func (s *Server) ping(socket *roomSocket) {
	ticker := time.NewTicker(pingPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-socket.done:
			return
		case <-ticker.C:
			if err := socket.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(pongWait)); err != nil {
				socket.conn.Close()
				return
			}
		}
	}
}

func (s *Server) closeRoomSocket(socket *roomSocket) {
	log.Printf("Closing socket %q", socket.privateID)

	close(socket.done)
	socket.conn.Close()
	s.mu.Lock()
	delete(s.sockets, socket.id)
	s.mu.Unlock()
	socket.room.Disconnect(socket.privateID, socket.id)
}
