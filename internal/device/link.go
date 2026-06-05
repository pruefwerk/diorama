package device

import (
	"errors"
	"sync"
	"time"

	"diorama/internal/config"
)

var ErrHalfDuplexBusy = errors.New("half_duplex_busy")

type Link struct {
	mu             sync.Mutex
	duplex         string
	turnaroundTime time.Duration
	busyUntil      time.Time
}

func NewLink(cfg config.DeviceLink) *Link {
	duplex := cfg.Duplex
	if duplex == "" {
		duplex = "full"
	}
	return &Link{duplex: duplex, turnaroundTime: cfg.TurnaroundTime.Duration}
}

func (l *Link) BeginDeviceToGateway(now time.Time) bool {
	if l == nil || l.duplex != "half" {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Before(l.busyUntil) {
		return false
	}
	l.busyUntil = now.Add(l.turnaroundTime)
	return true
}

func (l *Link) CancelDeviceToGateway() {
	if l == nil || l.duplex != "half" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.busyUntil = time.Time{}
}

func (l *Link) Reset() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.busyUntil = time.Time{}
}
