package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cowatch/internal/domain/room"
	"github.com/cowatch/internal/model"
	"github.com/cowatch/internal/repository"
	"github.com/cowatch/internal/service"
	"github.com/gorilla/websocket"
	_ "github.com/mattn/go-sqlite3"
)

func createTestRoom(t *testing.T, identities ...model.PrivateID) (string, room.RoomID) {
	t.Helper()
	users, err := repository.NewUserRepo(filepath.Join(t.TempDir(), "users.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(users.Close)
	for _, id := range append(identities, "test-owner", "test-viewer") {
		if err := users.Insert(&model.User{
			Id: id, PublicId: string(id) + "-account", AuthId: string(id) + "-auth",
			Email: string(id) + "@example.test", Name: string(id),
		}); err != nil {
			t.Fatal(err)
		}
	}
	auth, err := service.NewAuthService(service.NewAuthRelay(), repository.NewAuthGoogle(repository.AuthConfig{}), users)
	if err != nil {
		t.Fatal(err)
	}
	api, err := NewServer(auth, "")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.mux)
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/rooms", strings.NewReader(`{"name":"Movie night"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer test-owner")
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var created struct {
		RoomID room.RoomID `json:"roomId"`
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil || created.RoomID == "" {
		t.Fatalf("create response = %+v, error = %v", created, err)
	}

	socketURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/rooms/" + string(created.RoomID) + "/connect"
	return socketURL, created.RoomID
}

func joinTestRoom(t *testing.T, socketURL, identity string) (*websocket.Conn, room.RoomJoined) {
	t.Helper()
	dialer := websocket.Dialer{Subprotocols: []string{"cowatch.v1.json"}, HandshakeTimeout: 3 * time.Second}
	socket, resp, err := dialer.Dial(socketURL, http.Header{"Authorization": {"Bearer " + identity}})
	if err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { socket.Close() })
	if socket.Subprotocol() != "cowatch.v1.json" {
		t.Fatalf("negotiated %q", socket.Subprotocol())
	}
	socket.SetReadDeadline(time.Now().Add(3 * time.Second))
	var event struct {
		Type string          `json:"type"`
		Data room.RoomJoined `json:"data"`
	}
	if err := socket.ReadJSON(&event); err != nil || event.Type != "room.joined" {
		t.Fatalf("first event = %+v, error = %v", event, err)
	}
	return socket, event.Data
}

func TestRoomLifecycle(t *testing.T) {
	socketURL, roomID := createTestRoom(t)
	viewerSocket, viewer := joinTestRoom(t, socketURL, "test-viewer")
	if viewer.RoomID != roomID || viewer.Name != "Movie night" || len(viewer.Members) != 2 {
		t.Fatalf("viewer joined = %+v", viewer)
	}
	var reservedOwner room.Member
	for _, member := range viewer.Members {
		if member.IsRoomOwner {
			reservedOwner = member
		}
	}
	if reservedOwner.Presence != "reserved" || viewer.MemberID == reservedOwner.ID {
		t.Fatalf("viewer joined before creator, reserved owner = %+v", reservedOwner)
	}
	ownerSocket, owner := joinTestRoom(t, socketURL, "test-owner")
	if owner.MemberID != reservedOwner.ID {
		t.Fatalf("creator member ID = %v, want %v", owner.MemberID, reservedOwner.ID)
	}
	checkOwner := func(presence string) {
		t.Helper()
		members := readRoster(t, viewerSocket)
		for _, member := range members {
			if member.ID == owner.MemberID && member.IsRoomOwner && member.Presence == presence {
				return
			}
		}
		t.Fatalf("expected %s owner in %+v", presence, members)
	}
	checkOwner("connected")
	ownerSocket.Close()
	checkOwner("reserved")
	resumed, restored := joinTestRoom(t, socketURL, "test-owner")
	if restored.MemberID != owner.MemberID {
		t.Fatal("reconnect changed member ID")
	}
	checkOwner("connected")
	replacement, joined := joinTestRoom(t, socketURL, "test-owner")
	if joined.MemberID != owner.MemberID {
		t.Fatal("replacement changed member ID")
	}
	checkOwner("connected")
	if _, _, err := resumed.ReadMessage(); err == nil {
		t.Fatal("replaced socket still open")
	}
	resumed.Close()
	if err := replacement.WriteMessage(websocket.TextMessage, []byte(`{"type":"room.leave","data":{}}`)); err != nil {
		t.Fatal(err)
	}
	leaveTestRoom(t, replacement)
	members := readRoster(t, viewerSocket)
	if len(members) != 1 || members[0].ID != viewer.MemberID || !members[0].IsRoomOwner {
		t.Fatalf("ownership did not transfer to viewer: %+v", members)
	}
	leaveTestRoom(t, viewerSocket)
	_, rejoined := joinTestRoom(t, socketURL, "test-viewer")
	if rejoined.MemberID == viewer.MemberID || len(rejoined.Members) != 1 || !rejoined.Members[0].IsRoomOwner {
		t.Fatalf("expected a new owner after leave: %+v", rejoined)
	}
}

func readRoster(t *testing.T, socket *websocket.Conn) []room.Member {
	t.Helper()
	var roster struct {
		Type string           `json:"type"`
		Data room.RoomMembers `json:"data"`
	}
	if err := socket.ReadJSON(&roster); err != nil || roster.Type != "room.members" {
		t.Fatalf("roster event = %+v, error = %v", roster, err)
	}
	return roster.Data.Members
}

func leaveTestRoom(t *testing.T, socket *websocket.Conn) {
	t.Helper()
	if err := socket.WriteMessage(websocket.TextMessage, []byte(`{"type":"room.leave","requestId":"leave-1","data":{}}`)); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Type      string
		RequestID string
		Data      struct{ OK bool }
	}
	if err := socket.ReadJSON(&result); err != nil || result.Type != "result" || !result.Data.OK || result.RequestID != "leave-1" {
		t.Fatalf("leave result = %+v, error = %v", result, err)
	}
	socket.SetCloseHandler(func(int, string) error { return nil })
	if _, _, err := socket.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("expected normal close after leave, got %v", err)
	}

	const closeReplyDelay = 50 * time.Millisecond
	const tcpCloseWait = time.Second

	conn := socket.NetConn()
	var buffer [1]byte
	conn.SetReadDeadline(time.Now().Add(closeReplyDelay))
	if _, err := conn.Read(buffer[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expected TCP to stay open until the Close reply, got %v", err)
	}

	reply := websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")
	if err := socket.WriteControl(websocket.CloseMessage, reply, time.Now().Add(tcpCloseWait)); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(tcpCloseWait))
	if _, err := conn.Read(buffer[:]); err != io.EOF {
		t.Fatalf("expected TCP EOF after the Close reply, got %v", err)
	}
}
