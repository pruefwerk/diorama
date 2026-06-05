package transcript

import (
	"encoding/json"
	"io"
	"sync"
	"time"
)

type Event struct {
	SimulationTime time.Duration `json:"-"`
	WallTime       time.Time     `json:"wallTime"`
	Type           string        `json:"type"`
	Source         string        `json:"source,omitempty"`
	Target         string        `json:"target,omitempty"`
	Payload        any           `json:"payload,omitempty"`
}

type record struct {
	SimulationTime string    `json:"simTime"`
	WallTime       time.Time `json:"wallTime"`
	Type           string    `json:"type"`
	Source         string    `json:"source,omitempty"`
	Target         string    `json:"target,omitempty"`
	Payload        any       `json:"payload,omitempty"`
}

type Writer interface {
	Write(Event) error
}

type JSONLWriter struct {
	mu      sync.Mutex
	encoder *json.Encoder
}

func NewJSONLWriter(w io.Writer) *JSONLWriter {
	return &JSONLWriter{encoder: json.NewEncoder(w)}
}

func (w *JSONLWriter) Write(event Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.encoder.Encode(record{
		SimulationTime: event.SimulationTime.String(),
		WallTime:       event.WallTime,
		Type:           event.Type,
		Source:         event.Source,
		Target:         event.Target,
		Payload:        event.Payload,
	})
}

type MemoryWriter struct {
	mu     sync.Mutex
	Events []Event
}

func (w *MemoryWriter) Write(event Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.Events = append(w.Events, event)
	return nil
}

func (w *MemoryWriter) Snapshot() []Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Event(nil), w.Events...)
}
