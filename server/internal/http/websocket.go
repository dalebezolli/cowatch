package http

import (
	"encoding/json"
	"log"

	"github.com/cowatch/internal/domain/room"
	"github.com/google/uuid"
)

type outboundMessage struct {
	data  []byte
	final bool
}

func (s *Server) Deliver(to []uuid.UUID, event room.Event) {
	s.enqueue(to, event, false)
}

func (s *Server) Finish(id uuid.UUID, event room.Event) {
	s.enqueue([]uuid.UUID{id}, event, true)
}

func (s *Server) enqueue(to []uuid.UUID, event room.Event, final bool) {
	if len(to) == 0 {
		return
	}

	data, err := json.Marshal(event)
	if err != nil {
		log.Printf("Encode room event: %v", err)
		if final {
			s.CloseSockets(to)
		}
		return
	}

	for _, id := range to {
		if socket := s.findSocket(id); socket != nil {
			select {
			case socket.outbound <- outboundMessage{data, final}:
			default:
				socket.stop()
			}
		}
	}
}

func (s *Server) CloseSockets(ids []uuid.UUID) {
	for _, id := range ids {
		if socket := s.findSocket(id); socket != nil {
			socket.stop()
		}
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
