package room

import "github.com/google/uuid"

type Permission string

const (
	PermissionNone     Permission = "none"
	PermissionEveryone Permission = "everyone"
	PermissionOwn      Permission = "own"
)

type RoomPolicy struct {
	Queue    QueuePolicy    `json:"queue"`
	Playback PlaybackPolicy `json:"playback"`
}

type QueuePolicy struct {
	Add     Permission `json:"add"`
	Remove  Permission `json:"remove"`
	Reorder Permission `json:"reorder"`
}

type PlaybackPolicy struct {
	Control Permission `json:"control"`
	Skip    Permission `json:"skip"`
}

func defaultPolicy() RoomPolicy {
	return RoomPolicy{
		Queue:    QueuePolicy{Add: PermissionNone, Remove: PermissionNone, Reorder: PermissionNone},
		Playback: PlaybackPolicy{Control: PermissionNone, Skip: PermissionNone},
	}
}

func (member Member) isPrivileged() bool {
	return member.IsRoomOwner || member.IsAdministrator
}

func (member Member) can(permission Permission) bool {
	return member.isPrivileged() || permission == PermissionEveryone
}

func (p Permission) valid() bool {
	return p == PermissionNone || p == PermissionEveryone
}

func (p Permission) validWithOwnership() bool {
	return p.valid() || p == PermissionOwn
}

func (policy RoomPolicy) valid() bool {
	queue := policy.Queue
	playback := policy.Playback

	return queue.Add.valid() && queue.Remove.validWithOwnership() && queue.Reorder.valid() &&
		playback.Control.validWithOwnership() && playback.Skip.valid()
}

func (r *Room) SetPolicy(request Request, policy RoomPolicy) {
	r.submitRequest(request, func(sender Member) {
		if !sender.IsRoomOwner {
			r.sendResult(request, ErrForbidden)
			return
		}

		if !policy.valid() {
			r.sendResult(request, ErrInvalidPayload)
			return
		}

		r.policy = policy
		r.sendResult(request, success)
		r.delivery.Deliver(r.activeSockets(uuid.Nil), Event{
			Type: EventRoomPolicy,
			Data: RoomPolicyUpdate{Policy: policy},
		})
	})
}

func (r *Room) SetAdministrator(request Request, memberID string, grant bool) {
	r.submitRequest(request, func(sender Member) {
		if !sender.IsRoomOwner {
			r.sendResult(request, ErrForbidden)
			return
		}

		targetID, err := uuid.Parse(memberID)
		if err != nil {
			r.sendResult(request, ErrInvalidPayload)
			return
		}

		for id, member := range r.members {
			if member.ID != targetID {
				continue
			}

			canChangeRole := !member.IsRoomOwner && member.socketID != uuid.Nil
			if !canChangeRole {
				r.sendResult(request, ErrInvalidPayload)
				return
			}

			member.IsAdministrator = grant
			r.members[id] = member
			r.sendResult(request, success)
			r.publishMembers(r.memberList(), uuid.Nil)
			return
		}

		r.sendResult(request, ErrMemberNotFound)
	})
}
