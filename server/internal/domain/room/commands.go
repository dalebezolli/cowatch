package room

import (
	"encoding/json"

	"github.com/cowatch/internal/model"
	"github.com/google/uuid"
)

type CommandType string

const (
	CommandRoomLeave     CommandType = "room.leave"
	CommandRoomAdminSet  CommandType = "room.admin.set"
	CommandRoomPolicySet CommandType = "room.policy.set"
	CommandQueueAdd      CommandType = "queue.add"
	CommandQueueRemove   CommandType = "queue.remove"
	CommandQueueMove     CommandType = "queue.move"
	SignalPlaybackReport CommandType = "playback.report"
	SignalPlaybackEnded  CommandType = "playback.ended"
)

type Command struct {
	Type      CommandType     `json:"type"`
	RequestID string          `json:"requestId"`
	Data      json.RawMessage `json:"data"`
}

type RoomAdminSet struct {
	MemberID        *string `json:"memberId"`
	IsAdministrator *bool   `json:"isAdministrator"`
}

type RoomPolicySet struct {
	Policy struct {
		Queue struct {
			Add     *Permission `json:"add"`
			Remove  *Permission `json:"remove"`
			Reorder *Permission `json:"reorder"`
		} `json:"queue"`
		Playback struct {
			Control *Permission `json:"control"`
			Skip    *Permission `json:"skip"`
		} `json:"playback"`
	} `json:"policy"`
}

func (data RoomPolicySet) FullPolicy() (RoomPolicy, bool) {
	queue := data.Policy.Queue
	playback := data.Policy.Playback

	hasQueue := queue.Add != nil && queue.Remove != nil && queue.Reorder != nil
	hasPlayback := playback.Control != nil && playback.Skip != nil
	if !hasQueue || !hasPlayback {
		return RoomPolicy{}, false
	}

	return RoomPolicy{
		Queue:    QueuePolicy{Add: *queue.Add, Remove: *queue.Remove, Reorder: *queue.Reorder},
		Playback: PlaybackPolicy{Control: *playback.Control, Skip: *playback.Skip},
	}, true
}

type QueueAdd struct {
	YouTubeID *string `json:"youtubeId"`
}

type QueueRemove struct {
	Index           *int `json:"index"`
	ExpectedVersion *int `json:"expectedVersion"`
}

type QueueMove struct {
	FromIndex       *int `json:"fromIndex"`
	ToIndex         *int `json:"toIndex"`
	ExpectedVersion *int `json:"expectedVersion"`
}

type Request struct {
	ID        string
	PrivateID model.PrivateID
	SocketID  uuid.UUID
}

func (r *Room) submitRequest(request Request, apply func(Member)) {
	r.submit(func() {
		member, exists := r.members[request.PrivateID]
		isCurrentSocket := exists && member.socketID == request.SocketID
		if isCurrentSocket {
			apply(member)
		}
	})
}
