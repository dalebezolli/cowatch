package room

import (
	"slices"
	"strings"

	"github.com/google/uuid"
)

const MaxQueueEntries = 100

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

func (r *Room) AddVideo(request Request, youtubeID string) {
	r.editQueue(request, func(member Member) ErrorCode {
		if !member.can(r.policy.Queue.Add) {
			return ErrForbidden
		}

		isBlank := len(strings.TrimSpace(youtubeID)) == 0
		if isBlank {
			return ErrInvalidPayload
		}

		isFull := len(r.queue.Queue) >= MaxQueueEntries
		if isFull {
			return ErrQueueFull
		}

		entry := QueueEntry{QueuedBy: member.ID, Video: Video{YouTubeID: youtubeID}}
		r.queue.Queue = append(r.queue.Queue, entry)
		return success
	})
}

func (r *Room) RemoveVideo(request Request, index, expectedVersion int) {
	r.editQueue(request, func(member Member) ErrorCode {
		permission := r.policy.Queue.Remove
		ownOnly := permission == PermissionOwn && !member.isPrivileged()
		if !ownOnly && !member.can(permission) {
			return ErrForbidden
		}

		if code := r.queue.checkIndex(index, expectedVersion); code != success {
			return code
		}

		isAuthor := r.queue.Queue[index].QueuedBy == member.ID
		if ownOnly && !isAuthor {
			return ErrForbidden
		}

		r.queue.Queue = slices.Delete(r.queue.Queue, index, index+1)
		return success
	})
}

func (r *Room) MoveVideo(request Request, from, to, expectedVersion int) {
	r.editQueue(request, func(member Member) ErrorCode {
		if !member.can(r.policy.Queue.Reorder) {
			return ErrForbidden
		}

		if code := r.queue.checkIndex(from, expectedVersion); code != success {
			return code
		}

		invalidDestination := to < 0 || to >= len(r.queue.Queue)
		if invalidDestination {
			return ErrIndexOutOfRange
		}

		entries := r.queue.Queue
		entry := entries[from]
		entries = slices.Delete(entries, from, from+1)
		r.queue.Queue = slices.Insert(entries, to, entry)
		return success
	})
}

func (state QueueState) checkIndex(index, expectedVersion int) ErrorCode {
	isStale := expectedVersion != state.QueueVersion
	if isStale {
		return ErrStaleQueue
	}

	outOfRange := index < 0 || index >= len(state.Queue)
	if outOfRange {
		return ErrIndexOutOfRange
	}
	return success
}

func (r *Room) editQueue(request Request, edit func(Member) ErrorCode) {
	r.submitRequest(request, func(member Member) {
		code := edit(member)
		if code == success {
			r.queue.QueueVersion++
		}
		r.sendResult(request, code)

		switch code {
		case success:
			r.delivery.Deliver(r.activeSockets(uuid.Nil), Event{Type: EventQueueState, Data: r.queue})
		case ErrStaleQueue:
			r.delivery.Deliver([]uuid.UUID{request.SocketID}, Event{Type: EventQueueState, Data: r.queue})
		}
	})
}
