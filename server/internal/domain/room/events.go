package room

import "github.com/google/uuid"

type EventDelivery interface {
	Deliver(to []uuid.UUID, event Event)
	CloseSockets(ids []uuid.UUID)
	Finish(socketID uuid.UUID, event Event)
	CloseRoom(roomID RoomID)
}

type Event struct {
	Type      EventType `json:"type"`
	Data      any       `json:"data"`
	RequestID string    `json:"requestId,omitempty"`
}

type EventType string

const (
	EventResult      EventType = "result"
	EventRoomJoined  EventType = "room.joined"
	EventRoomMembers EventType = "room.members"
	EventRoomPolicy  EventType = "room.policy"
	EventQueueState  EventType = "queue.state"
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

type RoomPolicyUpdate struct {
	Policy RoomPolicy `json:"policy"`
}

type Assignment struct {
	MemberID *uuid.UUID `json:"memberId"`
	Term     int        `json:"term"`
}

type ErrorCode string

const (
	success            ErrorCode = ""
	ErrInvalidPayload  ErrorCode = "invalid_payload"
	ErrForbidden       ErrorCode = "forbidden"
	ErrMemberNotFound  ErrorCode = "member_not_found"
	ErrQueueFull       ErrorCode = "queue_full"
	ErrStaleQueue      ErrorCode = "stale_queue"
	ErrIndexOutOfRange ErrorCode = "index_out_of_range"
)

type Result struct {
	OK        bool      `json:"ok"`
	ErrorCode ErrorCode `json:"errorCode,omitempty"`
}

func (r *Room) sendResult(request Request, code ErrorCode) {
	r.delivery.Deliver([]uuid.UUID{request.SocketID}, Event{
		Type: EventResult, RequestID: request.ID,
		Data: Result{OK: code == success, ErrorCode: code},
	})
}

func (r *Room) publishMembers(members []Member, exclude uuid.UUID) {
	r.delivery.Deliver(r.activeSockets(exclude), Event{
		Type: EventRoomMembers, Data: RoomMembers{Members: members},
	})
}
