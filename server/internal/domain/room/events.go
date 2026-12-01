package room

import (
	"time"

	"github.com/google/uuid"
)

const roomInactivityTime = 10 * time.Minute

func (r *Room) RunEventLoop() {
	defer func() {
		close(r.done)
		r.delivery.CloseRoom(r.RoomID)
	}()

	timer := time.NewTimer(roomInactivityTime)
	defer timer.Stop()

	for {
		select {
		case apply := <-r.commands:
			apply()
			timer.Reset(roomInactivityTime)
		case <-timer.C:
			r.delivery.CloseSockets(r.activeSockets(uuid.Nil))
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

type EventDelivery interface {
	Deliver(to []uuid.UUID, event Event)
	CloseSockets(ids []uuid.UUID)
	CloseRoom(roomID RoomID)
}

type Event struct {
	Type EventType `json:"type"`
	Data any       `json:"data"`
}

type EventType string

const (
	EventRoomJoined  EventType = "room.joined"
	EventRoomMembers EventType = "room.members"
)

type RoomJoined struct {
	RoomID      RoomID     `json:"roomId"`
	Name        string     `json:"name"`
	MemberID    uuid.UUID  `json:"memberId"`
	Members     []Member   `json:"members"`
	Policy      RoomPolicy `json:"policy"`
	Queue       QueueState `json:"queue"`
	Broadcaster Assignment `json:"broadcaster"`
}

type RoomMembers struct {
	Members []Member `json:"members"`
}

type Assignment struct {
	MemberID *uuid.UUID `json:"memberId"`
	Term     int        `json:"term"`
}

type QueueState struct {
	Queue        []QueueEntry `json:"queue"`
	QueueVersion int          `json:"queueVersion"`
}

type QueueEntry struct {
	QueuedBy uuid.UUID `json:"queuedBy"`
	Video    Video     `json:"video"`
}

type Video struct {
	YouTubeID string `json:"youtubeId"`
}

type RoomPolicy struct {
	Queue    QueuePolicy    `json:"queue"`
	Playback PlaybackPolicy `json:"playback"`
}

type QueuePolicy struct {
	Add     string `json:"add"`
	Remove  string `json:"remove"`
	Reorder string `json:"reorder"`
}

type PlaybackPolicy struct {
	Control string `json:"control"`
	Skip    string `json:"skip"`
}

func defaultPolicy() RoomPolicy {
	return RoomPolicy{
		Queue:    QueuePolicy{Add: "none", Remove: "none", Reorder: "none"},
		Playback: PlaybackPolicy{Control: "none", Skip: "none"},
	}
}

func (r *Room) publishMembers(members []Member, exclude uuid.UUID) {
	r.delivery.Deliver(r.activeSockets(exclude), Event{
		Type: EventRoomMembers, Data: RoomMembers{Members: members},
	})
}
