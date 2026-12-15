package room

import (
	"time"

	"github.com/google/uuid"
)

const (
	reservationTime = 5 * time.Minute
	emptyRoomTime   = 5 * time.Minute
)

func (r *Room) RunEventLoop() {
	defer func() {
		close(r.done)
		r.delivery.CloseRoom(r.RoomID)
	}()

	timer := time.NewTimer(reservationTime)
	timer.Stop()
	defer timer.Stop()

	var armedDeadline time.Time
	for {
		deadline := r.nextDeadline
		now := time.Now()
		isDue := !deadline.IsZero() && !now.Before(deadline)
		if isDue {
			if len(r.members) == 0 {
				return
			}

			r.expireReservations(now)
			continue
		}

		if !deadline.Equal(armedDeadline) {
			if deadline.IsZero() {
				timer.Stop()
			} else {
				timer.Reset(time.Until(deadline))
			}
			armedDeadline = deadline
		}

		select {
		case apply := <-r.commands:
			apply()
		case <-timer.C:
			armedDeadline = time.Time{}
		}
	}
}

func (r *Room) expireReservations(now time.Time) {
	for id, member := range r.members {
		hasExpired := !member.reservedUntil.IsZero() && !member.reservedUntil.After(now)
		if hasExpired {
			r.exit(id)
		}
	}

	if len(r.members) > 0 {
		r.refreshReservationDeadline()
	}
	r.publishMembers(r.memberList(), uuid.Nil)
}

func (r *Room) refreshReservationDeadline() {
	r.nextDeadline = time.Time{}
	for _, member := range r.members {
		r.scheduleReservation(member.reservedUntil)
	}
}

func (r *Room) scheduleReservation(deadline time.Time) {
	isEarlier := r.nextDeadline.IsZero() || deadline.Before(r.nextDeadline)
	if !deadline.IsZero() && isEarlier {
		r.nextDeadline = deadline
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
