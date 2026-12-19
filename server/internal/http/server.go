package http

import (
	"encoding/json"
	"net/http"
	"sync"

	"github.com/cowatch/internal/domain/room"
	"github.com/cowatch/internal/model"
	"github.com/cowatch/internal/service"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type Server struct {
	upgrader *websocket.Upgrader
	mux      *http.ServeMux
	address  string

	authService     *service.AuthService
	mu              sync.RWMutex
	sockets         map[uuid.UUID]*roomSocket
	rooms           map[room.RoomID]*room.Room
	privateIDInRoom map[model.PrivateID]*room.Room
}

func NewServer(authService *service.AuthService, address string) (*Server, error) {
	if authService == nil {
		return nil, model.ErrNoAuthService
	}

	mux := http.NewServeMux()
	s := Server{
		upgrader: &websocket.Upgrader{ReadBufferSize: 1024, WriteBufferSize: 1024},
		mux:      mux,
		address:  address,

		authService: authService,

		sockets:         make(map[uuid.UUID]*roomSocket),
		rooms:           make(map[room.RoomID]*room.Room),
		privateIDInRoom: make(map[model.PrivateID]*room.Room),
	}

	mux.HandleFunc("/api/rooms", s.roomHandler(http.MethodPost, s.createRoom))
	mux.HandleFunc("/api/rooms/{roomId}/connect", s.roomHandler(http.MethodGet, s.joinRoom))

	mux.HandleFunc("GET /api/auth", s.auth)
	mux.HandleFunc("GET /api/auth/redirect", s.authRedirectToProvider)
	mux.HandleFunc("GET /api/auth/callback", s.authManageResponse)
	mux.HandleFunc("/api/auth/init", s.authConfirmOverWebsocket)

	return &s, nil
}

func (s *Server) ListenAndServe() error {
	return http.ListenAndServe(s.address, s.mux)
}

type ServerMessage struct {
	Data  any                 `json:"data"`
	Error *model.CowatchError `json:"error"`
}

func (s *Server) Send(w http.ResponseWriter, data any, error *model.CowatchError) {
	w.Header().Add("Content-Type", "application/json")
	json.NewEncoder(w).Encode(ServerMessage{
		Data:  data,
		Error: error,
	})
}

func sendRoomJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func sendRoomError(w http.ResponseWriter, status int, code string) {
	sendRoomJSON(w, status, struct {
		ErrorCode string `json:"errorCode"`
	}{code})
}
