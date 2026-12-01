package room

import (
	"time"

	"github.com/cowatch/internal/model"
	"github.com/google/uuid"
)

type RoomID string

type Room struct {
	Name   string `json:"name"`
	RoomID RoomID `json:"id"`

	watchers         map[model.PrivateID]Connection
	playlist         []*VideoDetails
	latestReflection *VideoState
	owner            model.PrivateID

	commands     chan func()
	done         chan struct{}
	eventManager WSRoomMessageTriggerer
}

type Connection struct {
	ID        uuid.UUID
	PrivateID model.PrivateID
	PublicID  string
}

type VideoDetails struct {
	VideoID  string
	QueuedBy model.PrivateID
}

type VideoState struct {
	VideoId         string          `json:"videoId"`
	PlaybackState   int             `json:"playbackState"`
	PlaybackSeconds int             `json:"playbackSeconds"`
	From            model.PrivateID `json:"-"`
	At              time.Time       `json:"sentAt"`
}

func NewRoom(name string, owner model.PrivateID, eventManager WSRoomMessageTriggerer) (*Room, error) {
	if owner == "" {
		return nil, model.ErrNoRoomOwnerDefined
	}

	room := &Room{
		Name:   name,
		RoomID: RoomID(uuid.NewString()),

		watchers:         make(map[model.PrivateID]Connection),
		playlist:         make([]*VideoDetails, 0, 10),
		latestReflection: nil,
		owner:            owner,

		commands:     make(chan func()),
		done:         make(chan struct{}),
		eventManager: eventManager,
	}

	return room, nil
}

func (r *Room) AddUser(connection Connection) bool {
	return r.submit(func() {
		previous := r.watchers[connection.PrivateID]
		r.watchers[connection.PrivateID] = connection
		if previous.ID != uuid.Nil && previous.ID != connection.ID {
			r.eventManager.TriggerUserMessage([]uuid.UUID{previous.ID}, RoomResponse{Type: RoomResponseTypeDisconnect})
		}

		r.eventManager.TriggerUserMessage([]uuid.UUID{connection.ID}, RoomResponse{
			Type: RoomResponseTypeInitConnection,
			Details: RoomResponseDetailsInitConnection{
				IsOwner:    connection.PrivateID == r.owner,
				IsHost:     connection.PrivateID == r.owner,
				Reflection: r.latestReflection,
			},
		})
		r.updateWatchers()
	})
}

func (r *Room) RemoveUser(connection Connection) {
	r.submit(func() {
		if r.watchers[connection.PrivateID].ID != connection.ID {
			return
		}
		connection.ID = uuid.Nil
		r.watchers[connection.PrivateID] = connection
		if r.latestReflection != nil && connection.PrivateID == r.latestReflection.From {
			r.eventManager.TriggerUserMessage(r.activeConnections(), RoomResponse{
				Type: RoomResponseTypeGetNextAvailableHost,
			})
		}
		r.updateWatchers()
	})
}

func (r *Room) activeConnections() []uuid.UUID {
	connections := make([]uuid.UUID, 0, len(r.watchers))
	for _, watcher := range r.watchers {
		if watcher.ID != uuid.Nil {
			connections = append(connections, watcher.ID)
		}
	}
	return connections
}
