package http

import (
	"net/http"
	"time"

	"github.com/cowatch/internal/domain/room"
	"github.com/cowatch/internal/model"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type Watcher struct {
	conn       *websocket.Conn
	room       *room.Room
	connection room.Connection
	done       chan struct{}
}

const (
	watcherMaxMessageSize = 512
	pingPeriod            = 10 * time.Second
	pongWait              = (pingPeriod * 3) / 2
)

func (s *Server) connectToRoom(w http.ResponseWriter, r *http.Request) {
	roomID := room.RoomID(r.PathValue("roomId"))
	requestedRoom, exists := s.findRoom(roomID)

	if !exists {
		w.WriteHeader(http.StatusNotFound)
		s.Send(w, nil, &model.CErrRoomDoesNotExist)
		return
	}

	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		cErr := model.CErrAddDetails(model.CErrWebsocketUpgrade, err.Error())
		s.Send(w, nil, &cErr)
		return
	}

	user := (r.Context().Value(AuthContextKey{"user"})).(*model.User)
	watcher := &Watcher{
		conn: conn,
		room: requestedRoom,
		connection: room.Connection{
			ID:        uuid.New(),
			PrivateID: user.Id,
			PublicID:  user.PublicId,
		},
		done: make(chan struct{}),
	}
	s.mu.Lock()
	s.watchers[watcher.connection.ID] = watcher
	s.mu.Unlock()
	if !requestedRoom.AddUser(watcher.connection) {
		s.cleanReadPump(watcher)
		return
	}

	go s.readPump(watcher)
	go s.ping(watcher)
}

func (s *Server) readPump(w *Watcher) {
	defer s.cleanReadPump(w)

	w.conn.SetReadLimit(watcherMaxMessageSize)
	w.conn.SetReadDeadline(time.Now().Add(pongWait))
	w.conn.SetPongHandler(func(string) error {
		w.conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	for {
		var event room.RoomEvent
		if err := w.conn.ReadJSON(&event); err != nil {
			return
		}
		if !w.room.SendRoomEvent(w.connection, event) {
			return
		}
	}
}

func (s *Server) ping(w *Watcher) {
	ticker := time.NewTicker(pingPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-w.done:
			return
		case <-ticker.C:
			if err := w.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(pongWait)); err != nil {
				w.conn.Close()
				return
			}
		}
	}
}

func (s *Server) cleanReadPump(w *Watcher) {
	close(w.done)
	w.conn.Close()
	s.mu.Lock()
	delete(s.watchers, w.connection.ID)
	s.mu.Unlock()
	w.room.RemoveUser(w.connection)
}
