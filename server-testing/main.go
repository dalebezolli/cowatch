package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const (
	pongWriteDeadline = 10 * time.Second
)

var isDone = false

var hostAddress = flag.String("addr", "localhost:9090", "Address of the server")
var authHeader = flag.String("auth", "local-dev-token", "Authorization Header of user")
var clientConn *websocket.Conn
const percentage = 100
const pingFailRate = 0

type action struct {
	name        string
	description string
	run         func(args ...string)
}

func main() {
	flag.Parse()
	defer func() {
		if clientConn == nil {
			return
		}

		fmt.Println("Closing socket")

		clientConn.Close()
	}()

	sc := bufio.NewScanner(os.Stdin)
	readString := func(prompt string) string {
		fmt.Print(prompt)
		if !sc.Scan() {
			return ""
		}

		return strings.TrimSpace(sc.Text())
	}

	var availableActions []action
	availableActions = []action{
		{"room-create", "Create a room", func(args ...string) {
			var roomName string
			if args != nil && len(args) > 0 {
				roomName = args[0]
			} else {
				roomName = readString("Room name: ")
			}

			createRoom(*hostAddress, *authHeader, roomName)
		}},
		{"room-join", "Join a room", func(args ...string) {
			var roomId string
			if args != nil && len(args) > 0 {
				roomId = args[0]
			} else {
				roomId = readString("Room ID: ")
			}

			joinRoom(*hostAddress, *authHeader, roomId)
		}},
		{"room-leave", "Leave currently connected room", func(args ...string) {
			if clientConn == nil {
				fmt.Println("Client not connected to any room")
			}

			sendRaw(clientConn, `{"type":"room.leave", "requestId":"0", "data":null}`)
		}},
		{"send-raw", "Sends a raw message", func(args ...string) {
			var msg string
			if args != nil && len(args) > 0 {
				msg = args[0]
			} else {
				msg = readString("Message: ")
			}

			sendRaw(clientConn, msg)
		}},
		{"help", "List available actions", func(args ...string) { printHelp(availableActions) }},
		{"exit", "Exit the client", func(args ...string) { isDone = true }},
	}

	for !isDone {
		fmt.Print("(cowatch) ")
		if !sc.Scan() {
			break
		}

		input := strings.TrimSpace(sc.Text())
		actionName := strings.Split(input, " ")
		for _, action := range availableActions {
			if action.name == actionName[0] {
				action.run(actionName[1:]...)
				break
			}
		}
	}

	fmt.Println("Exiting client")
}

func createRoom(hostAddress, authHeader, name string) {
	createRoomUrl := url.URL{Scheme: "http", Host: hostAddress, Path: "api/rooms"}

	fmt.Println("Creating a new room...")

	body, _ := json.Marshal(map[string]string{"name": name})
	req, err := http.NewRequest(http.MethodPost, createRoomUrl.String(), bytes.NewReader(body))
	if err != nil {
		fmt.Println(err.Error())
		return
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Add(http.CanonicalHeaderKey("authorization"), fmt.Sprintf("Bearer %s", authHeader))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Println("Failed to create room:", err)
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		fmt.Println("Failed to create room:", formatServerErrorToString(res))
		return
	}

	var response struct {
		RoomId string `json:"roomId"`
	}

	err = json.NewDecoder(res.Body).Decode(&response)
	if err != nil {
		fmt.Println("Failed to parse json", err)

		resBody, _ := io.ReadAll(res.Body)
		fmt.Print("Room created:", string(resBody))
		return
	}

	fmt.Println("Room ID:", response.RoomId)
}

func joinRoom(hostAddress, authHeader, roomId string) {
	joinRoomUrl := url.URL{Scheme: "ws", Host: hostAddress, Path: fmt.Sprintf("api/rooms/%s/connect", roomId)}
	requestHeader := http.Header{}
	requestHeader.Add(http.CanonicalHeaderKey("authorization"), fmt.Sprintf("Bearer %s", authHeader))

	dialer := *websocket.DefaultDialer
	dialer.Subprotocols = []string{"cowatch.v1.json"}
	conn, res, err := dialer.Dial(joinRoomUrl.String(), requestHeader)

	if err != nil {
		if res != nil {
			defer res.Body.Close()
			fmt.Println("Failed to join room:", formatServerErrorToString(res))
		} else {
			fmt.Println("Failed to join room:", err)
		}
		return
	}

	clientConn = conn
	clientConn.SetPingHandler(func(appData string) error {
		if rand.IntN(100) < pingFailRate {
			return nil
		}

		return clientConn.WriteControl(websocket.PongMessage, []byte{}, time.Now().Add(pongWriteDeadline))
	})

	go func() {
		for {
			_, msg, err := clientConn.ReadMessage()
			if err != nil {
				fmt.Print("Error while reading next message:", err, "\n(cowatch) ")
				break
			}

			fmt.Print(string(msg), "\n(cowatch) ")
		}
	}()

	fmt.Println("Joined room with id: ", roomId)
}

func sendRaw(conn *websocket.Conn, msg string) {
	err := conn.WriteMessage(websocket.TextMessage, []byte(msg))
	if err != nil {
		fmt.Println("Failed to send: ", err)
	}
}

var errorMessages = map[string]string{
	"invalid_request":      "The room name, room ID, or request body is missing or invalid",
	"invalid_upgrade":      "A valid WebSocket upgrade is required",
	"unsupported_protocol": "The server does not support the offered Cowatch WebSocket protocol",
	"unauthenticated":      "The credential is missing, invalid, expired, or revoked",
	"room_not_found":       "The room does not exist or has expired",
	"method_not_allowed":   "This HTTP method is not allowed for the room endpoint",
	"room_full":            "The room is full",
	"rate_limited":         "Too many requests",
	"internal_error":       "An unexpected server error occurred",
	"unavailable":          "The server is temporarily unavailable",
}

func formatServerErrorToString(res *http.Response) string {
	var body struct {
		ErrorCode string `json:"errorCode"`
	}

	status := fmt.Sprintf("HTTP %d", res.StatusCode)
	if reason := http.StatusText(res.StatusCode); reason != "" {
		status += " " + reason
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return status
	}

	if message, ok := errorMessages[body.ErrorCode]; ok {
		return status + ": " + message
	}
	if body.ErrorCode != "" {
		return fmt.Sprintf("%s (error code %q)", status, body.ErrorCode)
	}
	return status
}

func printHelp(availableActions []action) {
	fmt.Println("Available actions:")
	for _, action := range availableActions {
		fmt.Printf("  %-12s %s\n", action.name, action.description)
	}
}
