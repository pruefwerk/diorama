package trace

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"

	"diorama/internal/core"
)

type Journal struct {
	mu         sync.Mutex
	next       uint64
	entries    []Entry
	sinkErrors []SinkError
	sinks      []Sink
}

type Sink interface {
	RecordTraceEntry(entry Entry) error
}

type SinkError struct {
	Sequence uint64
	Message  string
}

func NewJournal() *Journal {
	return &Journal{}
}

func (j *Journal) AddSink(sink Sink) {
	if sink == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.sinks = append(j.sinks, sink)
}

func (j *Journal) RecordIgnored(event core.Event, reason string) {
	entry := eventEntry(event, reason)
	j.append(entry)
}

func (j *Journal) RecordMailboxFull(gatewayID string, event core.Event) {
	j.append(Entry{Time: time.Now(), GatewayID: gatewayID, EventID: event.ID, Reason: "mailbox_full"})
}

func (j *Journal) RecordActionError(gatewayID string, action core.Action, err error) {
	j.append(Entry{Time: time.Now(), GatewayID: gatewayID, Reason: "action_error", Message: err.Error()})
}

func (j *Journal) RecordLifecycleChanged(gatewayID string, state core.LifecycleState) {
	j.append(Entry{Time: time.Now(), GatewayID: gatewayID, Reason: "gateway_lifecycle_changed", Message: string(state)})
}

func (j *Journal) RecordMatchedMQTT(event core.Event) {
	entry := eventEntry(event, "mqtt_inbound_matched")
	j.append(entry)
}

func (j *Journal) RecordMQTTOutput(gatewayID string, publish core.MQTTPublish) {
	j.append(Entry{
		Time:          time.Now(),
		GatewayID:     gatewayID,
		Reason:        "mqtt_output",
		Direction:     "out",
		Transport:     "mqtt",
		Topic:         publish.Topic,
		PayloadDigest: payloadDigest(publish.Payload),
		PayloadBytes:  len(publish.Payload),
	})
}

func (j *Journal) RecordRuntime(reason string) {
	j.append(Entry{Time: time.Now(), Reason: reason})
}

func (j *Journal) Entries() []Entry {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]Entry(nil), j.entries...)
}

func (j *Journal) ActionErrors() []Entry {
	j.mu.Lock()
	defer j.mu.Unlock()
	lastReset := latestResetSequence(j.entries)
	var out []Entry
	for _, entry := range j.entries {
		if entry.Reason == "action_error" && entry.Sequence > lastReset {
			out = append(out, entry)
		}
	}
	return out
}

func (j *Journal) SinkErrors() []SinkError {
	j.mu.Lock()
	defer j.mu.Unlock()
	lastReset := latestResetSequence(j.entries)
	var out []SinkError
	for _, err := range j.sinkErrors {
		if err.Sequence > lastReset || err.Sequence == lastReset && lastReset != 0 {
			out = append(out, err)
		}
	}
	return out
}

func (j *Journal) append(entry Entry) {
	j.mu.Lock()
	j.next++
	entry.Sequence = j.next
	sinks := append([]Sink(nil), j.sinks...)
	j.mu.Unlock()
	for _, sink := range sinks {
		if err := sink.RecordTraceEntry(entry); err != nil {
			j.recordSinkError(entry.Sequence, err)
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = append(j.entries, entry)
}

func (j *Journal) recordSinkError(sequence uint64, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.sinkErrors = append(j.sinkErrors, SinkError{Sequence: sequence, Message: err.Error()})
}

func latestResetSequence(entries []Entry) uint64 {
	var lastReset uint64
	for _, entry := range entries {
		if entry.Reason == "runtime_state_reset_from_config" && entry.Sequence > lastReset {
			lastReset = entry.Sequence
		}
	}
	return lastReset
}

func eventEntry(event core.Event, reason string) Entry {
	entry := Entry{
		Time:      time.Now(),
		GatewayID: event.GatewayID,
		DeviceID:  event.DeviceID,
		EventID:   event.ID,
		Reason:    reason,
	}
	if event.MQTT != nil {
		entry.Direction = "in"
		entry.Transport = "mqtt"
		entry.Topic = event.MQTT.Topic
		entry.PayloadDigest = payloadDigest(event.Payload)
		entry.PayloadBytes = len(event.Payload)
	}
	return entry
}

func payloadDigest(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}
