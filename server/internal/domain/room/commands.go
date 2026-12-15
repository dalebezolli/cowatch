package room

type CommandType string

const CommandRoomLeave CommandType = "room.leave"

type RoomLeaveCommand struct {
	Type      CommandType `json:"type"`
	RequestID string      `json:"requestId"`
	Data      *struct{}   `json:"data"`
}
