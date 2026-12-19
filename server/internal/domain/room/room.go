package room

import (
	"errors"
	"math/rand/v2"
	"time"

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
	nextDeadline time.Time

	queue  QueueState
	policy RoomPolicy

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
	reservedUntil   time.Time
}

func NewRoom(name string, creator *model.User, delivery EventDelivery) (*Room, error) {
	if creator == nil || creator.Id == "" {
		return nil, model.ErrNoRoomOwnerDefined
	}

	owner := newMember(creator, true)
	room := &Room{
		Name:   name,
		RoomID: RoomID(uuid.NewString()),

		members:      map[model.PrivateID]Member{creator.Id: owner},
		pendingJoins: make(map[model.PrivateID]int),
		nextDeadline: owner.reservedUntil,

		queue:  QueueState{Queue: []QueueEntry{}},
		policy: defaultPolicy(),

		commands: make(chan func()),
		done:     make(chan struct{}),
		delivery: delivery,
	}

	return room, nil
}

func newMember(user *model.User, isOwner bool) Member {
	return Member{
		ID: uuid.New(), Name: user.Name, Icon: user.Icon,
		IsRoomOwner: isOwner, Presence: "reserved", reservedUntil: time.Now().Add(reservationTime),
	}
}

func (r *Room) ReserveJoin(privateID model.PrivateID) error {
	result := make(chan error, 1)

	if !r.submit(func() {
		// if the member doesn't exist && the memeber hasn't attempted ANY join
		if _, exists := r.members[privateID]; !exists && r.pendingJoins[privateID] == 0 {
			occupied := len(r.members)

			// if any other pending join isn't in the room yet account for them
			// NOTE: is this reallly needed?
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
		wasEmpty := len(r.members) == 0
		wasNextReservation := exists && !member.reservedUntil.IsZero() && member.reservedUntil.Equal(r.nextDeadline)
		if !exists {
			member = newMember(user, false)
		}
		member.reservedUntil = time.Time{}
		member.IsRoomOwner = true
		for id, other := range r.members {
			if id != user.Id && other.IsRoomOwner {
				member.IsRoomOwner = false
				break
			}
		}
		previous := member.socketID
		member.LatencyMs = nil
		member.socketID = socketID
		member.Presence = "connected"
		r.members[user.Id] = member
		if wasEmpty || wasNextReservation {
			r.refreshReservationDeadline()
		}
		if previous != uuid.Nil && previous != socketID {
			r.delivery.CloseSockets([]uuid.UUID{previous})
		}

		members := r.memberList()
		r.delivery.Deliver([]uuid.UUID{socketID}, Event{
			Type: EventRoomJoined,
			Data: RoomJoined{
				RoomID: r.RoomID, Name: r.Name, MemberID: member.ID, Members: members,
				Policy: r.policy, Queue: r.queue,
			},
		})
		r.publishMembers(members, socketID)
	})
}

func (r *Room) RecordLatency(privateID model.PrivateID, socketID uuid.UUID, latencyMs int) {
	r.submit(func() {
		member, exists := r.members[privateID]
		isCurrentSocket := exists && member.socketID == socketID
		if !isCurrentSocket {
			return
		}

		member.LatencyMs = &latencyMs
		// NOTE: Do we have to reasign?!?!?
		r.members[privateID] = member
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
		member.reservedUntil = time.Now().Add(reservationTime)
		// NOTE: Do we really want to remove administrative privileges from a reserved connection?
		member.IsAdministrator = false
		member.LatencyMs = nil
		r.members[privateID] = member
		r.scheduleReservation(member.reservedUntil)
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

func (r *Room) Leave(request Request) {
	r.submitRequest(request, func(Member) {
		r.exit(request.PrivateID)
		r.delivery.Finish(request.SocketID, Event{
			Type: EventResult, RequestID: request.ID, Data: Result{OK: true},
		})
		r.publishMembers(r.memberList(), uuid.Nil)
	})
}

func (r *Room) GetMemberPresence(id model.PrivateID) string {
	m, exists := r.members[id]
	if !exists {
		return "not_connected"
	}

	return m.Presence
}

func (r *Room) exit(id model.PrivateID) {
	owner := r.members[id].IsRoomOwner
	delete(r.members, id)
	if len(r.members) == 0 {
		r.nextDeadline = time.Now().Add(emptyRoomTime)
		return
	}
	if !owner {
		return
	}
	var candidates []model.PrivateID
	for id, member := range r.members {
		if member.socketID == uuid.Nil {
			continue
		}
		if member.IsAdministrator {
			member.IsRoomOwner = true
			r.members[id] = member
			return
		}
		candidates = append(candidates, id)
	}
	if len(candidates) > 0 {
		id := candidates[rand.IntN(len(candidates))]
		member := r.members[id]
		member.IsRoomOwner = true
		r.members[id] = member
	}
}
