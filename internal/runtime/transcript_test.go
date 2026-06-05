package runtime

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"diorama/internal/config"
	"diorama/internal/core"
	transportmqtt "diorama/internal/transport/mqtt"
)

type transcriptDirection string

const (
	transcriptIn  transcriptDirection = "IN"
	transcriptOut transcriptDirection = "OUT"
)

type transcriptLine struct {
	Line      int
	Scenario  string
	Direction transcriptDirection
	Topic     string
	QoS       byte
	Retain    bool
	Encoding  string
	Payload   []byte
}

func TestGoldenMQTTTranscripts(t *testing.T) {
	files, err := filepath.Glob("../../test/golden/mqtt/*.mqttlog")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no golden MQTT transcripts found")
	}
	for _, file := range files {
		file := file
		t.Run(strings.TrimSuffix(filepath.Base(file), ".mqttlog"), func(t *testing.T) {
			lines := parseTranscriptFile(t, file)
			runTranscript(t, lines)
		})
	}
}

func runTranscript(t *testing.T, lines []transcriptLine) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	scenario := mustTranscriptScenario(t, cfg)
	clients := map[string]*transcriptClient{}

	app, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(gatewayID string, _ string, _ string) transportmqtt.Client {
		client := newTranscriptClient()
		clients[gatewayID] = client
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Stop)

	client := clients[scenario.GatewayID]
	if client == nil {
		t.Fatalf("missing transcript client for gateway %q", scenario.GatewayID)
	}

	rawEventsSeen := 0
	for _, line := range lines {
		switch line.Direction {
		case transcriptIn:
			client.deliver(transportmqtt.Message{Topic: line.Topic, Payload: line.Payload, QoS: line.QoS, Retain: line.Retain})
		case transcriptOut:
			if strings.Contains(line.Topic, "/events/meter-readings") {
				if rawEventsSeen > 0 && scenario.TurnaroundTime > 0 {
					time.Sleep(scenario.TurnaroundTime + 10*time.Millisecond)
				}
				rawEventsSeen++
				if err := app.TellGateway(ctx, scenario.GatewayID, core.Event{
					Kind:      core.EventDeviceEmissionDue,
					GatewayID: scenario.GatewayID,
					DeviceID:  scenario.DeviceID,
					Meta:      map[string]string{"emissionId": scenario.EmissionID},
				}); err != nil {
					t.Fatal(err)
				}
			}
			actual := client.receive(t, ctx)
			assertTranscriptMessage(t, line, actual)
			app.RecordAssertion(AssertionResult{
				AssertionID: fmt.Sprintf("%s:%d", line.Scenario, line.Line),
				ScenarioID:  line.Scenario,
				Status:      "passed",
				Expected: map[string]any{
					"direction": string(line.Direction),
					"topic":     line.Topic,
				},
				Actual: map[string]any{
					"topic": actual.Topic,
				},
				Message: "matched expected MQTT publish",
			})
		default:
			t.Fatalf("line %d: unsupported direction %q", line.Line, line.Direction)
		}
	}
	if len(app.AssertionResults()) == 0 {
		t.Fatal("expected transcript assertions to be recorded")
	}
}

type transcriptScenario struct {
	GatewayID      string
	DeviceID       string
	EmissionID     string
	TurnaroundTime time.Duration
}

func mustTranscriptScenario(t *testing.T, cfg config.Config) transcriptScenario {
	t.Helper()

	if len(cfg.Scenarios) != 1 || len(cfg.Scenarios[0].Gateways) != 1 {
		t.Fatalf("expected one scenario with one gateway, got %+v", cfg.Scenarios)
	}
	gatewayID := cfg.Scenarios[0].Gateways[0]
	for _, binding := range cfg.Bindings {
		if binding.Gateway != gatewayID || !binding.Active || binding.Protocol != "meter-radio" {
			continue
		}
		for _, device := range cfg.Devices {
			if device.ID != binding.Device {
				continue
			}
			if device.Behavior.RawReplay == nil || len(device.Behavior.RawReplay.Emissions) == 0 {
				t.Fatalf("device %q has no raw replay emissions", device.ID)
			}
			return transcriptScenario{
				GatewayID:      gatewayID,
				DeviceID:       device.ID,
				EmissionID:     device.Behavior.RawReplay.Emissions[0].ID,
				TurnaroundTime: device.Link.TurnaroundTime.Duration,
			}
		}
	}
	t.Fatalf("scenario gateway %q has no active meter-radio raw replay binding", gatewayID)
	return transcriptScenario{}
}

func parseTranscriptFile(t *testing.T, file string) []transcriptLine {
	t.Helper()

	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	scenario := strings.TrimSuffix(filepath.Base(file), ".mqttlog")
	lines := []transcriptLine{}
	for i, raw := range strings.Split(string(content), "\n") {
		lineNumber := i + 1
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		parts := strings.Fields(raw)
		if len(parts) < 5 {
			t.Fatalf("%s:%d: transcript line must have at least 5 fields", file, lineNumber)
		}
		if parts[4] != "empty" && len(parts) < 6 {
			t.Fatalf("%s:%d: non-empty transcript line must include payload", file, lineNumber)
		}
		qos, err := strconv.ParseUint(parts[2], 10, 8)
		if err != nil {
			t.Fatalf("%s:%d: invalid qos: %v", file, lineNumber, err)
		}
		retain, err := strconv.ParseBool(parts[3])
		if err != nil {
			t.Fatalf("%s:%d: invalid retain flag: %v", file, lineNumber, err)
		}
		payloadText := ""
		if len(parts) >= 6 {
			payloadText = strings.Join(parts[5:], " ")
		}
		payload, err := parseTranscriptPayload(parts[4], payloadText)
		if err != nil {
			t.Fatalf("%s:%d: %v", file, lineNumber, err)
		}
		lines = append(lines, transcriptLine{
			Line:      lineNumber,
			Scenario:  scenario,
			Direction: transcriptDirection(parts[0]),
			Topic:     parts[1],
			QoS:       byte(qos),
			Retain:    retain,
			Encoding:  parts[4],
			Payload:   payload,
		})
	}
	return lines
}

func parseTranscriptPayload(encoding string, raw string) ([]byte, error) {
	switch encoding {
	case "empty":
		if raw != "" {
			return nil, fmt.Errorf("empty payload encoding must not include payload text")
		}
		return []byte{}, nil
	case "hex":
		return hex.DecodeString(strings.Join(strings.Fields(raw), ""))
	case "json":
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(raw)); err != nil {
			return nil, fmt.Errorf("invalid JSON payload: %w", err)
		}
		return compact.Bytes(), nil
	case "text":
		return []byte(raw), nil
	default:
		return nil, fmt.Errorf("unsupported payload encoding %q", encoding)
	}
}

func assertTranscriptMessage(t *testing.T, want transcriptLine, got transportmqtt.Message) {
	t.Helper()

	gotPayload := got.Payload
	if want.Encoding == "json" {
		var compact bytes.Buffer
		if err := json.Compact(&compact, got.Payload); err != nil {
			t.Fatalf("%s:%d: actual JSON payload is invalid: %v", want.Scenario, want.Line, err)
		}
		gotPayload = compact.Bytes()
	}
	if got.Topic != want.Topic || got.QoS != want.QoS || got.Retain != want.Retain || !bytes.Equal(gotPayload, want.Payload) {
		t.Fatalf("%s:%d: MQTT mismatch\nwant topic=%s qos=%d retain=%v payload=%x\n got topic=%s qos=%d retain=%v payload=%x",
			want.Scenario, want.Line, want.Topic, want.QoS, want.Retain, want.Payload, got.Topic, got.QoS, got.Retain, gotPayload)
	}
}

type transcriptClient struct {
	mu      sync.RWMutex
	handler func(transportmqtt.Message)
	out     chan transportmqtt.Message
}

func newTranscriptClient() *transcriptClient {
	return &transcriptClient{out: make(chan transportmqtt.Message, 16)}
}

func (c *transcriptClient) Connect(context.Context) error {
	return nil
}

func (c *transcriptClient) Disconnect(context.Context) error {
	return nil
}

func (c *transcriptClient) Subscribe(_ context.Context, _ string, _ byte, handler func(transportmqtt.Message)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handler = handler
	return nil
}

func (c *transcriptClient) Publish(_ context.Context, msg transportmqtt.Message) error {
	c.out <- msg
	return nil
}

func (c *transcriptClient) deliver(msg transportmqtt.Message) {
	c.mu.RLock()
	handler := c.handler
	c.mu.RUnlock()
	if handler != nil {
		handler(msg)
	}
}

func (c *transcriptClient) receive(t *testing.T, ctx context.Context) transportmqtt.Message {
	t.Helper()

	select {
	case msg := <-c.out:
		return msg
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return transportmqtt.Message{}
}
