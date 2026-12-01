package http

import (
	"encoding/json"
	"log"

	"github.com/cowatch/internal/domain/room"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func (s *Server) TriggerUserMessage(to []uuid.UUID, response room.RoomResponse) {
	data, err := json.Marshal(response)
	if err != nil {
		log.Printf("Encode room response: %v", err)
		return
	}
	for _, id := range to {
		s.mu.RLock()
		watcher := s.watchers[id]
		s.mu.RUnlock()
		if watcher == nil {
			continue
		}
		if err := watcher.conn.WriteMessage(websocket.TextMessage, data); err != nil || response.Type == room.RoomResponseTypeDisconnect {
			watcher.conn.Close()
		}
	}
}

func (s *Server) CloseRoom(roomID room.RoomID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rooms, roomID)
}
