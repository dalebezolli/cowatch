package http

import (
	"encoding/json"
	"log"
	"time"

	"github.com/cowatch/internal/domain/room"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func (s *Server) Deliver(to []uuid.UUID, event room.Event) {
	if len(to) == 0 {
		return
	}
	data, err := json.Marshal(event)
	if err != nil {
		log.Printf("Encode room event: %v", err)
		return
	}

	for _, id := range to {
		socket := s.findSocket(id)
		if socket == nil {
			continue
		}
		if err := socket.conn.WriteMessage(websocket.TextMessage, data); err != nil {
			socket.conn.Close()
		}
	}
}

func (s *Server) CloseSockets(ids []uuid.UUID) {
	for _, id := range ids {
		socket := s.findSocket(id)
		if socket == nil {
			continue
		}
		socket.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(pongWait))
		socket.conn.Close()
	}
}

func (s *Server) findSocket(id uuid.UUID) *roomSocket {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sockets[id]
}

func (s *Server) CloseRoom(roomID room.RoomID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rooms, roomID)
}
