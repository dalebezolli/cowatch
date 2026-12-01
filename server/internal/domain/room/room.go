package room

import (
	"errors"

	"github.com/cowatch/internal/model"
	"github.com/google/uuid"
)

type RoomID string

const MaxMembers = 100

var (
	ErrRoomFull   = errors.New("room is full")
	ErrRoomClosed = errors.New("room is closed")
)

type Room struct {
	Name   string `json:"name"`
	RoomID RoomID `json:"id"`

	members      map[model.PrivateID]Member
	pendingJoins map[model.PrivateID]int

	commands chan func()
	done     chan struct{}
	delivery EventDelivery
}

type Member struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	Icon            string    `json:"icon"`
	IsRoomOwner     bool      `json:"isRoomOwner"`
	IsAdministrator bool      `json:"isAdministrator"`
	Presence        string    `json:"presence"`
	LatencyMs       *int      `json:"latencyMs"`
	socketID        uuid.UUID
}

func NewRoom(name string, creator *model.User, delivery EventDelivery) (*Room, error) {
	if creator == nil || creator.Id == "" {
		return nil, model.ErrNoRoomOwnerDefined
	}

	room := &Room{
		Name:   name,
		RoomID: RoomID(uuid.NewString()),

		members:      map[model.PrivateID]Member{creator.Id: newMember(creator, true)},
		pendingJoins: make(map[model.PrivateID]int),

		commands: make(chan func()),
		done:     make(chan struct{}),
		delivery: delivery,
	}

	return room, nil
}

func newMember(user *model.User, isOwner bool) Member {
	return Member{
		ID: uuid.New(), Name: user.Name, Icon: user.Icon,
		IsRoomOwner: isOwner, Presence: "reserved",
	}
}

func (r *Room) ReserveJoin(privateID model.PrivateID) error {
	result := make(chan error, 1)
	if !r.submit(func() {
		if _, exists := r.members[privateID]; !exists && r.pendingJoins[privateID] == 0 {
			occupied := len(r.members)
			for id := range r.pendingJoins {
				if _, exists := r.members[id]; !exists {
					occupied++
				}
			}
			if occupied >= MaxMembers {
				result <- ErrRoomFull
				return
			}
		}
		r.pendingJoins[privateID]++
		result <- nil
	}) {
		return ErrRoomClosed
	}
	return <-result
}

func (r *Room) CancelJoin(privateID model.PrivateID) {
	r.submit(func() { r.releaseJoin(privateID) })
}

func (r *Room) releaseJoin(privateID model.PrivateID) {
	if r.pendingJoins[privateID] <= 1 {
		delete(r.pendingJoins, privateID)
		return
	}
	r.pendingJoins[privateID]--
}

func (r *Room) Join(user *model.User, socketID uuid.UUID) bool {
	return r.submit(func() {
		r.releaseJoin(user.Id)
		member, exists := r.members[user.Id]
		if !exists {
			member = newMember(user, false)
		}
		previous := member.socketID
		member.socketID = socketID
		member.Presence = "connected"
		r.members[user.Id] = member
		if previous != uuid.Nil && previous != socketID {
			r.delivery.CloseSockets([]uuid.UUID{previous})
		}

		members := r.memberList()
		r.delivery.Deliver([]uuid.UUID{socketID}, Event{
			Type: EventRoomJoined,
			Data: RoomJoined{
				RoomID: r.RoomID, Name: r.Name, MemberID: member.ID, Members: members,
				Policy: defaultPolicy(), Queue: QueueState{Queue: []QueueEntry{}},
			},
		})
		r.publishMembers(members, socketID)
	})
}

func (r *Room) Disconnect(privateID model.PrivateID, socketID uuid.UUID) {
	r.submit(func() {
		member := r.members[privateID]
		if member.socketID != socketID {
			return
		}
		member.socketID = uuid.Nil
		member.Presence = "reserved"
		member.IsAdministrator = false
		member.LatencyMs = nil
		r.members[privateID] = member
		r.publishMembers(r.memberList(), uuid.Nil)
	})
}

func (r *Room) memberList() []Member {
	members := make([]Member, 0, len(r.members))
	for _, member := range r.members {
		members = append(members, member)
	}
	return members
}

func (r *Room) activeSockets(exclude uuid.UUID) []uuid.UUID {
	sockets := make([]uuid.UUID, 0, len(r.members))
	for _, member := range r.members {
		if member.socketID != uuid.Nil && member.socketID != exclude {
			sockets = append(sockets, member.socketID)
		}
	}
	return sockets
}
