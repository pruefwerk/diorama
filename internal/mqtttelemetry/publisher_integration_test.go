//go:build integration

package mqtttelemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/docker/go-connections/nat"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"diorama/internal/scenario"
	"diorama/internal/simruntime"
	"diorama/internal/transport/mqtt"
)

func TestPublisherPublishesTelemetryToMosquitto(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	brokerURL := startMosquitto(t, ctx)
	plan := testPlan()
	plan.MQTT.Broker = brokerURL
	plan.MQTT.Telemetry = scenario.MQTTTelemetryPlan{
		DeviceTopic: "tenant/{{ .ClientID }}/gateway/{{ .GatewayAddress }}/device/{{ .DeviceID }}/{{ .EventType }}",
	}

	sub := mqtt.NewPahoClient(brokerURL, "diorama-telemetry-smoke-sub")
	if err := sub.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sub.Disconnect(context.Background()) })

	messages := make(chan mqtt.Message, 1)
	if err := sub.Subscribe(ctx, "tenant/+/gateway/+/device/+/fault.applied", 0, func(msg mqtt.Message) {
		messages <- msg
	}); err != nil {
		t.Fatal(err)
	}

	pub := NewPublisher(plan, mqtt.NewPahoClient(brokerURL, "diorama-telemetry-smoke-pub"))
	if err := pub.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Disconnect(context.Background()) })

	if err := pub.Observe(ctx, simruntime.Event{
		SimulationTime: 30 * time.Second,
		Type:           simruntime.EventFaultApplied,
		Source:         "fault",
		Target:         "factory-controller",
		Payload:        map[string]any{"kind": "warning"},
	}); err != nil {
		t.Fatal(err)
	}

	msg := receiveTelemetry(t, ctx, messages)
	wantTopic := "tenant/diorama-modbus-factory/gateway/0200000140000119/device/factory-controller/fault.applied"
	if msg.Topic != wantTopic {
		t.Fatalf("topic = %q, want %q", msg.Topic, wantTopic)
	}
	var record map[string]any
	if err := json.Unmarshal(msg.Payload, &record); err != nil {
		t.Fatal(err)
	}
	if record["simTime"] != "30s" || record["type"] != simruntime.EventFaultApplied || record["target"] != "factory-controller" {
		t.Fatalf("record = %+v", record)
	}
}

func startMosquitto(t *testing.T, ctx context.Context) string {
	t.Helper()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "eclipse-mosquitto:2.0",
			ExposedPorts: []string{"1883/tcp"},
			Files: []testcontainers.ContainerFile{
				{
					Reader:            strings.NewReader("listener 1883\nallow_anonymous true\n"),
					ContainerFilePath: "/mosquitto/config/mosquitto.conf",
					FileMode:          0o644,
				},
			},
			WaitingFor: wait.ForListeningPort(nat.Port("1883/tcp")).WithStartupTimeout(time.Minute),
		},
		Started: true,
	})
	if err != nil {
		t.Skipf("skipping Mosquitto integration test because Docker/Testcontainers is unavailable: %v", err)
	}
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := container.MappedPort(ctx, nat.Port("1883/tcp"))
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("tcp://%s:%s", host, port.Port())
}

func receiveTelemetry(t *testing.T, ctx context.Context, messages <-chan mqtt.Message) mqtt.Message {
	t.Helper()
	select {
	case msg := <-messages:
		return msg
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return mqtt.Message{}
}
