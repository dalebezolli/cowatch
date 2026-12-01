package room

import (
	"encoding/json"
	"time"

	"github.com/cowatch/internal/model"
	"github.com/google/uuid"
)

const roomInactivityTime = 10 * time.Minute

func (r *Room) RunEventLoop() {
	defer func() {
		close(r.done)
		r.eventManager.CloseRoom(r.RoomID)
	}()

	timer := time.NewTimer(roomInactivityTime)
	defer timer.Stop()

	for {
		select {
		case apply := <-r.commands:
			apply()
			timer.Reset(roomInactivityTime)
		case <-timer.C:
			r.eventManager.TriggerUserMessage(r.activeConnections(), RoomResponse{Type: RoomResponseTypeDisconnect})
			return
		}
	}
}

func (r *Room) submit(apply func()) bool {
	select {
	case r.commands <- apply:
		return true
	case <-r.done:
		return false
	}
}

func (r *Room) SendRoomEvent(connection Connection, event RoomEvent) bool {
	return r.submit(func() {
		if r.watchers[connection.PrivateID].ID != connection.ID {
			return
		}
		switch event.Type {
		case RoomEventTypeReflect:
			var data ReflectEventData
			if json.Unmarshal([]byte(event.Details), &data) == nil {
				r.reflect(connection.PrivateID, data, event.RequestDate)
			}
		case RoomEventTypeDisconnect:
			r.eventManager.TriggerUserMessage([]uuid.UUID{connection.ID}, RoomResponse{Type: RoomResponseTypeDisconnect})
		}
	})
}

type WSRoomMessageTriggerer interface {
	TriggerUserMessage(to []uuid.UUID, response RoomResponse)
	CloseRoom(roomID RoomID)
}

type RoomEvent struct {
	RequestDate time.Time     `json:"requestDate"`
	Type        RoomEventType `json:"type"`
	Details     string        `json:"details"`
}

type RoomEventType string

const (
	RoomEventTypeReflect    RoomEventType = "reflect"
	RoomEventTypeDisconnect RoomEventType = "disconnect"
)

type ReflectEventData struct {
	VideoId         string `json:"videoId"`
	PlaybackState   int    `json:"playbackState"`
	PlaybackSeconds int    `json:"playbackSeconds"`
}

type RoomResponse struct {
	Type    RoomResponseType `json:"type"`
	Details any              `json:"details"`
}

type RoomResponseType string

const (
	// Internal requests that are managed from the server
	RoomResponseTypeInitConnection       RoomResponseType = "initConnection"
	RoomResponseTypeGetNextAvailableHost RoomResponseType = "getNextAvailableHost"
	RoomResponseTypeUpdateWatchers       RoomResponseType = "updateWatchers"

	// User sent events
	RoomResponseTypeReflect    RoomResponseType = "reflect"
	RoomResponseTypeDisconnect RoomResponseType = "disconnect"
)

type RoomResponseDetailsInitConnection struct {
	IsOwner    bool        `json:"isOwner"`
	IsHost     bool        `json:"isHost"`
	Reflection *VideoState `json:"reflection"`
}

type RoomResponseDetailsUpdateWatchers struct {
	Watchers []RawWatcher
}

type RawWatcher struct {
	PublicId string `json:"publicId"`
	IsHost   bool   `json:"isHost"`
	IsOwner  bool   `json:"isOwner"`
	IsActive bool   `json:"isActive"`
}

func (r *Room) reflect(from model.PrivateID, eventData ReflectEventData, requestDate time.Time) {
	if len(eventData.VideoId) == 0 || requestDate.IsZero() || len(from) == 0 {
		return
	}

	if from != r.owner {
		return
	}

	r.latestReflection = &VideoState{
		VideoId:         eventData.VideoId,
		PlaybackState:   eventData.PlaybackState,
		PlaybackSeconds: eventData.PlaybackSeconds,
		From:            from,
		At:              requestDate,
	}

	r.eventManager.TriggerUserMessage(r.activeConnections(), RoomResponse{
		Type:    RoomResponseTypeReflect,
		Details: r.latestReflection,
	})
}

func (r *Room) updateWatchers() {
	watcherList := make([]RawWatcher, 0, len(r.watchers))

	for id, watcher := range r.watchers {
		watcherList = append(watcherList, RawWatcher{
			PublicId: watcher.PublicID,
			IsActive: watcher.ID != uuid.Nil,
			IsHost:   r.owner == id,
			IsOwner:  r.owner == id,
		})
	}

	r.eventManager.TriggerUserMessage(r.activeConnections(), RoomResponse{
		Type: RoomResponseTypeUpdateWatchers,
		Details: RoomResponseDetailsUpdateWatchers{
			Watchers: watcherList,
		},
	})
}
