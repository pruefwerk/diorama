package trace

import (
	"time"

	"diorama/internal/core"
)

type Entry struct {
	Sequence      uint64
	Time          time.Time
	GatewayID     string
	DeviceID      string
	EventID       string
	Reason        string
	Message       string
	Direction     string
	Transport     string
	Topic         string
	PayloadDigest string
	PayloadBytes  int
}

type ActionError struct {
	GatewayID string
	Action    core.Action
	Err       error
}
