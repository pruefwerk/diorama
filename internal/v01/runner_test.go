package v01

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	transportmqtt "diorama/internal/transport/mqtt"
)

func TestLoadExampleConfig(t *testing.T) {
	cfg, err := LoadFile("../../examples/house-and-factory.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Version != Version || cfg.Simulation.Name != "house-and-factory" {
		t.Fatalf("unexpected config identity: %+v", cfg)
	}
	if len(cfg.Gateways) != 1 || len(cfg.Devices) != 3 || len(cfg.Faults) != 2 || len(cfg.Commands) != 1 {
		t.Fatalf("unexpected example shape: gateways=%d devices=%d faults=%d commands=%d", len(cfg.Gateways), len(cfg.Devices), len(cfg.Faults), len(cfg.Commands))
	}
}

func TestRunnerProducesPublicProofTranscriptAndMQTT(t *testing.T) {
	cfg, err := LoadFile("../../examples/house-and-factory.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Transcript.Path = filepath.Join(t.TempDir(), "transcript.jsonl")
	client := &fakeClient{}

	err = NewRunner(cfg, RunOptions{
		ClientFactory: func(_ string, _ string) transportmqtt.Client { return client },
		Stdout:        os.Stdout,
	}).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	publishes := client.published()
	assertPublishedTopic(t, publishes, "gateway/0200000140000119/wmbus")
	assertPublishedTopic(t, publishes, "gateway/0200000140000119/modbus")
	assertPublishedTopic(t, publishes, "gateway/0200000140000119/ssapi/wmbus/response/device-list")

	events := readTranscript(t, cfg.Transcript.Path)
	assertEventType(t, events, "gateway.online")
	assertEventType(t, events, "telemetry.published")
	assertEventType(t, events, "command.responded")
	assertEventType(t, events, "fault.applied")
	assertEventType(t, events, "fault.recovered")
}

func assertPublishedTopic(t *testing.T, publishes []transportmqtt.Message, topic string) {
	t.Helper()
	for _, publish := range publishes {
		if publish.Topic == topic {
			return
		}
	}
	t.Fatalf("missing publish topic %s in %+v", topic, publishes)
}

func assertEventType(t *testing.T, events []map[string]any, eventType string) {
	t.Helper()
	for _, event := range events {
		if event["type"] == eventType {
			return
		}
	}
	t.Fatalf("missing transcript event type %s in %+v", eventType, events)
}

func readTranscript(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]any
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("invalid transcript JSON %q: %v", line, err)
		}
		out = append(out, event)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

type fakeClient struct {
	mu        sync.Mutex
	messages  []transportmqtt.Message
	connected bool
}

func (f *fakeClient) Connect(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connected = true
	return nil
}

func (f *fakeClient) Disconnect(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connected = false
	return nil
}

func (f *fakeClient) Subscribe(context.Context, string, byte, func(transportmqtt.Message)) error {
	return nil
}

func (f *fakeClient) Publish(_ context.Context, msg transportmqtt.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, msg)
	return nil
}

func (f *fakeClient) published() []transportmqtt.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]transportmqtt.Message(nil), f.messages...)
}
