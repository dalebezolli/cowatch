package http

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/cowatch/internal/domain/room"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const (
	testOwner                  = "test-owner"
	testViewer                 = "test-viewer"
	firstVideo                 = "abcdefghijk"
	secondVideo                = "lmnopqrstuv"
	accepted    room.ErrorCode = ""
)

type roomMessage struct {
	Type      room.EventType  `json:"type"`
	RequestID string          `json:"requestId"`
	Data      json.RawMessage `json:"data"`
}

func sendCommand(t *testing.T, socket *websocket.Conn, command room.CommandType, data any) {
	t.Helper()
	err := socket.WriteJSON(map[string]any{
		"type": command, "requestId": "request-" + string(command), "data": data,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func readMessage(t *testing.T, socket *websocket.Conn) roomMessage {
	t.Helper()
	var message roomMessage
	if err := socket.ReadJSON(&message); err != nil {
		t.Fatal(err)
	}
	return message
}

func (message roomMessage) decode(t *testing.T, event room.EventType, target any) {
	t.Helper()
	if message.Type != event {
		t.Fatalf("got %s, expected %s: %s", message.Type, event, message.Data)
	}
	if err := json.Unmarshal(message.Data, target); err != nil {
		t.Fatal(err)
	}
}

func (message roomMessage) checkResult(t *testing.T, command room.CommandType, code room.ErrorCode) {
	t.Helper()
	var result room.Result
	message.decode(t, room.EventResult, &result)
	wantID := "request-" + string(command)
	wantOK := code == accepted
	if message.RequestID != wantID || result.OK != wantOK || result.ErrorCode != code {
		t.Fatalf("got %q %s, expected %q with error %q", message.RequestID, message.Data, wantID, code)
	}
}

func checkQueue(t *testing.T, socket *websocket.Conn, version int, entries ...room.QueueEntry) {
	t.Helper()
	var state room.QueueState
	readMessage(t, socket).decode(t, room.EventQueueState, &state)
	if state.QueueVersion != version || state.Queue == nil || !slices.Equal(state.Queue, entries) {
		t.Fatalf("got queue %+v, expected version %d with %+v", state, version, entries)
	}
}

func TestQueueCapacity(t *testing.T) {
	url, _ := createTestRoom(t)
	owner, joined := joinTestRoom(t, url, testOwner)
	entry := room.QueueEntry{QueuedBy: joined.MemberID, Video: room.Video{YouTubeID: firstVideo}}
	var entries []room.QueueEntry

	for len(entries) < room.MaxQueueEntries {
		sendCommand(t, owner, room.CommandQueueAdd, entry.Video)
		readMessage(t, owner).checkResult(t, room.CommandQueueAdd, accepted)
		entries = append(entries, entry)
		checkQueue(t, owner, len(entries), entries...)
	}

	sendCommand(t, owner, room.CommandQueueAdd, entry.Video)
	readMessage(t, owner).checkResult(t, room.CommandQueueAdd, room.ErrQueueFull)

	_, viewer := joinTestRoom(t, url, testViewer)
	if viewer.Queue.QueueVersion != room.MaxQueueEntries || !slices.Equal(viewer.Queue.Queue, entries) {
		t.Fatal("joining viewer received an incorrect full queue")
	}
}

func TestQueuePermissions(t *testing.T) {
	url, _ := createTestRoom(t)
	owner, creator := joinTestRoom(t, url, testOwner)
	viewer, joined := joinTestRoom(t, url, testViewer)
	readRoster(t, owner)

	first := room.QueueEntry{QueuedBy: creator.MemberID, Video: room.Video{YouTubeID: firstVideo}}
	second := room.QueueEntry{QueuedBy: joined.MemberID, Video: room.Video{YouTubeID: secondVideo}}
	sendCommand(t, viewer, room.CommandQueueAdd, second.Video)
	readMessage(t, viewer).checkResult(t, room.CommandQueueAdd, room.ErrForbidden)

	policy := creator.Policy
	policy.Queue.Add = room.PermissionEveryone
	policy.Queue.Remove = room.PermissionOwn
	policy.Playback.Control = room.PermissionOwn
	update := room.RoomPolicyUpdate{Policy: policy}
	sendCommand(t, viewer, room.CommandRoomPolicySet, update)
	readMessage(t, viewer).checkResult(t, room.CommandRoomPolicySet, room.ErrForbidden)
	sendCommand(t, owner, room.CommandRoomPolicySet, update)
	readMessage(t, owner).checkResult(t, room.CommandRoomPolicySet, accepted)
	for _, socket := range []*websocket.Conn{owner, viewer} {
		var got room.RoomPolicyUpdate
		readMessage(t, socket).decode(t, room.EventRoomPolicy, &got)
		if got != update {
			t.Fatalf("unexpected policy: %+v", got)
		}
	}

	invalid := update
	invalid.Policy.Queue.Add = room.PermissionOwn
	sendCommand(t, owner, room.CommandRoomPolicySet, invalid)
	readMessage(t, owner).checkResult(t, room.CommandRoomPolicySet, room.ErrInvalidPayload)

	sendCommand(t, owner, room.CommandQueueAdd, first.Video)
	readMessage(t, owner).checkResult(t, room.CommandQueueAdd, accepted)
	checkQueue(t, owner, 1, first)
	checkQueue(t, viewer, 1, first)

	sendCommand(t, viewer, room.CommandQueueAdd, second.Video)
	readMessage(t, viewer).checkResult(t, room.CommandQueueAdd, accepted)
	const bothAdded = 2
	checkQueue(t, owner, bothAdded, first, second)
	checkQueue(t, viewer, bothAdded, first, second)

	move := map[string]int{"fromIndex": 0, "toIndex": 1, "expectedVersion": bothAdded}
	sendCommand(t, viewer, room.CommandQueueMove, move)
	readMessage(t, viewer).checkResult(t, room.CommandQueueMove, room.ErrForbidden)

	remove := map[string]int{"index": 0, "expectedVersion": bothAdded}
	sendCommand(t, viewer, room.CommandQueueRemove, remove)
	readMessage(t, viewer).checkResult(t, room.CommandQueueRemove, room.ErrForbidden)

	move["toIndex"] = bothAdded
	sendCommand(t, owner, room.CommandQueueMove, move)
	readMessage(t, owner).checkResult(t, room.CommandQueueMove, room.ErrIndexOutOfRange)

	move["toIndex"] = 1
	sendCommand(t, owner, room.CommandQueueMove, move)
	readMessage(t, owner).checkResult(t, room.CommandQueueMove, accepted)
	const moved = bothAdded + 1
	checkQueue(t, owner, moved, second, first)
	checkQueue(t, viewer, moved, second, first)

	remove["expectedVersion"] = moved
	sendCommand(t, viewer, room.CommandQueueRemove, remove)
	readMessage(t, viewer).checkResult(t, room.CommandQueueRemove, accepted)
	checkQueue(t, owner, moved+1, first)
	checkQueue(t, viewer, moved+1, first)

	leaveTestRoom(t, owner)
	readRoster(t, viewer)
	returnedSocket, returned := joinTestRoom(t, url, testOwner)
	if returned.MemberID == first.QueuedBy || returned.Policy != policy || !slices.Equal(returned.Queue.Queue, []room.QueueEntry{first}) {
		t.Fatalf("incorrect state after author exit: %+v", returned)
	}

	remove["expectedVersion"] = returned.Queue.QueueVersion
	sendCommand(t, returnedSocket, room.CommandQueueRemove, remove)
	readMessage(t, returnedSocket).checkResult(t, room.CommandQueueRemove, room.ErrForbidden)
}

func TestAdministratorChanges(t *testing.T) {
	url, _ := createTestRoom(t)
	owner, creator := joinTestRoom(t, url, testOwner)
	viewer, joined := joinTestRoom(t, url, testViewer)
	readRoster(t, owner)

	changeRole := func(sender *websocket.Conn, target uuid.UUID, grant bool, code room.ErrorCode) {
		t.Helper()
		sendCommand(t, sender, room.CommandRoomAdminSet, map[string]any{"memberId": target, "isAdministrator": grant})
		readMessage(t, sender).checkResult(t, room.CommandRoomAdminSet, code)
		if code != accepted {
			return
		}
		for _, socket := range []*websocket.Conn{owner, viewer} {
			members := readRoster(t, socket)
			matches := slices.ContainsFunc(members, func(member room.Member) bool {
				return member.ID == target && member.IsAdministrator == grant
			})
			if !matches {
				t.Fatalf("unexpected roster: %+v", members)
			}
		}
	}
	changeRole(owner, creator.MemberID, true, room.ErrInvalidPayload)
	changeRole(owner, uuid.New(), true, room.ErrMemberNotFound)
	changeRole(owner, joined.MemberID, true, accepted)
	changeRole(viewer, joined.MemberID, false, room.ErrForbidden)
	changeRole(owner, joined.MemberID, false, accepted)
	changeRole(owner, joined.MemberID, true, accepted)

	entry := room.QueueEntry{QueuedBy: joined.MemberID, Video: room.Video{YouTubeID: firstVideo}}
	sendCommand(t, viewer, room.CommandQueueAdd, entry.Video)
	readMessage(t, viewer).checkResult(t, room.CommandQueueAdd, accepted)
	checkQueue(t, viewer, 1, entry)
	checkQueue(t, owner, 1, entry)

	viewer.Close()
	for _, member := range readRoster(t, owner) {
		if member.IsAdministrator {
			t.Fatal("administrator survived disconnect")
		}
	}
	changeRole(owner, joined.MemberID, true, room.ErrInvalidPayload)
	resumed, _ := joinTestRoom(t, url, testViewer)
	readRoster(t, owner)
	sendCommand(t, resumed, room.CommandQueueAdd, entry.Video)
	readMessage(t, resumed).checkResult(t, room.CommandQueueAdd, room.ErrForbidden)
}

func TestConcurrentQueueEdits(t *testing.T) {
	url, _ := createTestRoom(t)
	owner, _ := joinTestRoom(t, url, testOwner)
	viewer, joined := joinTestRoom(t, url, testViewer)
	readRoster(t, owner)

	sendCommand(t, owner, room.CommandRoomAdminSet, map[string]any{"memberId": joined.MemberID, "isAdministrator": true})
	readMessage(t, owner).checkResult(t, room.CommandRoomAdminSet, accepted)
	readRoster(t, owner)
	readRoster(t, viewer)

	entry := room.QueueEntry{QueuedBy: joined.MemberID, Video: room.Video{YouTubeID: firstVideo}}
	sendCommand(t, viewer, room.CommandQueueAdd, entry.Video)
	readMessage(t, viewer).checkResult(t, room.CommandQueueAdd, accepted)
	checkQueue(t, viewer, 1, entry)
	checkQueue(t, owner, 1, entry)

	remove := map[string]int{"index": 0, "expectedVersion": 1}
	sendCommand(t, owner, room.CommandQueueRemove, remove)
	sendCommand(t, viewer, room.CommandQueueRemove, remove)

	const removed = 2
	winners := 0
	for _, socket := range []*websocket.Conn{owner, viewer} {
		first := readMessage(t, socket)
		if first.Type == room.EventResult {
			first.checkResult(t, room.CommandQueueRemove, accepted)
			winners++
		} else {
			var state room.QueueState
			first.decode(t, room.EventQueueState, &state)
			if state.QueueVersion != removed || len(state.Queue) != 0 {
				t.Fatal("unexpected winning edit")
			}
			readMessage(t, socket).checkResult(t, room.CommandQueueRemove, room.ErrStaleQueue)
		}
		checkQueue(t, socket, removed)
	}
	if winners != 1 {
		t.Fatalf("expected one successful edit, got %d", winners)
	}

	for _, socket := range []*websocket.Conn{owner, viewer} {
		sendCommand(t, socket, room.CommandQueueRemove, map[string]int{"index": 0, "expectedVersion": removed})
		readMessage(t, socket).checkResult(t, room.CommandQueueRemove, room.ErrIndexOutOfRange)
	}
}

func TestInvalidQueueCommands(t *testing.T) {
	url, _ := createTestRoom(t)
	owner, _ := joinTestRoom(t, url, testOwner)
	const invalidCommand room.CommandType = "queue.shuffle"
	sendCommand(t, owner, invalidCommand, struct{}{})
	sendCommand(t, owner, room.CommandQueueRemove, map[string]int{"expectedVersion": 0})
	sendCommand(t, owner, room.CommandQueueMove, map[string]string{"fromIndex": "invalid"})
	sendCommand(t, owner, room.CommandRoomPolicySet, map[string]any{"policy": map[string]any{}})
	sendCommand(t, owner, room.CommandQueueAdd, room.Video{YouTubeID: " "})
	readMessage(t, owner).checkResult(t, room.CommandQueueAdd, room.ErrInvalidPayload)
	sendCommand(t, owner, room.CommandQueueRemove, map[string]int{"index": -1, "expectedVersion": 0})
	readMessage(t, owner).checkResult(t, room.CommandQueueRemove, room.ErrIndexOutOfRange)
	sendCommand(t, owner, room.CommandQueueMove, map[string]int{"fromIndex": 0, "toIndex": 0, "expectedVersion": 1})
	readMessage(t, owner).checkResult(t, room.CommandQueueMove, room.ErrStaleQueue)
	checkQueue(t, owner, 0)
}
