package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func TestCreateRoomReservesCreatorSlot(t *testing.T) {
	users, err := repository.NewUserRepo(filepath.Join(t.TempDir(), "users.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(users.Close)
	for _, id := range []model.PrivateID{"test-owner", "test-viewer"} {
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
	join := func(identity string) (*websocket.Conn, room.RoomJoined) {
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

	viewerSocket, viewer := join("test-viewer")
	if viewer.RoomID != created.RoomID || viewer.Name != "Movie night" || len(viewer.Members) != 2 {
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
	_, owner := join("test-owner")
	if owner.MemberID != reservedOwner.ID {
		t.Fatalf("creator member ID = %v, want %v", owner.MemberID, reservedOwner.ID)
	}
	var roster struct {
		Type string           `json:"type"`
		Data room.RoomMembers `json:"data"`
	}
	if err := viewerSocket.ReadJSON(&roster); err != nil || roster.Type != "room.members" {
		t.Fatalf("viewer roster event = %+v, error = %v", roster, err)
	}
	for _, member := range roster.Data.Members {
		if member.ID == reservedOwner.ID && member.IsRoomOwner && member.Presence == "connected" {
			return
		}
	}
	t.Fatalf("creator did not reclaim the reserved owner slot: %+v", roster.Data.Members)
}
