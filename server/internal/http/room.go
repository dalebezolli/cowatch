package http

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/cowatch/internal/domain/room"
	"github.com/cowatch/internal/model"
)

func (s *Server) createRoom(w http.ResponseWriter, r *http.Request, user *model.User) {
	var request struct {
		Name string `json:"name"`
	}

	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		sendRoomError(w, http.StatusBadRequest, "invalid_request")
		return
	}

	name := strings.TrimSpace(request.Name)
	if name == "" {
		sendRoomError(w, http.StatusBadRequest, "invalid_request")
		return
	}

	if s.isInExistingRoom(user) {
		sendRoomError(w, http.StatusConflict, "already_connected")
		return
	}

	created, err := s.registerRoom(name, user)
	if err != nil {
		sendRoomError(w, http.StatusInternalServerError, "internal_error")
		return
	}

	sendRoomJSON(w, http.StatusCreated, struct {
		RoomID room.RoomID `json:"roomId"`
	}{created.RoomID})
}

func (s *Server) registerRoom(name string, user *model.User) (*room.Room, error) {
	newRoom, err := room.NewRoom(name, user, s)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.rooms[newRoom.RoomID] = newRoom
	s.mu.Unlock()
	go newRoom.RunEventLoop()

	return newRoom, nil
}

func (s *Server) findRoom(id room.RoomID) (*room.Room, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	requestedRoom, exists := s.rooms[id]
	return requestedRoom, exists
}

func (s *Server) isInExistingRoom(user *model.User) bool {
	if user == nil {
		return false
	}

	existingRoom, exists := s.privateIDInRoom[user.Id]
	if !exists {
		return false
	}

	return existingRoom.GetMemberPresence(user.Id) == "connected"
}
