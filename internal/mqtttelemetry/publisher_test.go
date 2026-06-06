package mqtttelemetry

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"diorama/internal/scenario"
	"diorama/internal/simruntime"
	"diorama/internal/transport/mqtt"
)

func TestPublisherPublishesGatewayAndDeviceEvents(t *testing.T) {
	client := &fakeClient{}
	publisher := NewPublisher(testPlan(), client)
	ctx := context.Background()
	if err := publisher.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if !client.connected {
		t.Fatal("publisher did not connect mqtt client")
	}

	if err := publisher.Observe(ctx, simruntime.Event{
		SimulationTime: 0,
		Type:           simruntime.EventGatewayOnline,
		Source:         "gateway",
		Target:         "gw-factory",
	}); err != nil {
		t.Fatal(err)
	}
	if err := publisher.Observe(ctx, simruntime.Event{
		SimulationTime: 30 * time.Second,
		Type:           simruntime.EventFaultApplied,
		Source:         "fault",
		Target:         "factory-controller",
		Payload:        map[string]any{"kind": "warning"},
	}); err != nil {
		t.Fatal(err)
	}

	if len(client.published) != 2 {
		t.Fatalf("published = %d, want 2", len(client.published))
	}
	if client.published[0].Topic != "diorama/diorama-modbus-factory/gateways/gw-factory/events" {
		t.Fatalf("gateway topic = %q", client.published[0].Topic)
	}
	if client.published[1].Topic != "diorama/diorama-modbus-factory/gateways/gw-factory/devices/factory-controller/events" {
		t.Fatalf("device topic = %q", client.published[1].Topic)
	}
	var record map[string]any
	if err := json.Unmarshal(client.published[1].Payload, &record); err != nil {
		t.Fatal(err)
	}
	if record["simTime"] != "30s" || record["type"] != simruntime.EventFaultApplied || record["target"] != "factory-controller" {
		t.Fatalf("record = %+v", record)
	}
}

func TestPublisherIgnoresRuntimeAndAssertionEvents(t *testing.T) {
	client := &fakeClient{}
	publisher := NewPublisher(testPlan(), client)
	if err := publisher.Observe(context.Background(), simruntime.Event{Type: simruntime.EventTick}); err != nil {
		t.Fatal(err)
	}
	if err := publisher.Observe(context.Background(), simruntime.Event{Type: simruntime.EventAssertionPassed}); err != nil {
		t.Fatal(err)
	}
	if len(client.published) != 0 {
		t.Fatalf("published = %+v, want none", client.published)
	}
}

func TestPublisherUsesConfiguredTopicTemplates(t *testing.T) {
	plan := testPlan()
	plan.MQTT.Telemetry = scenario.MQTTTelemetryPlan{
		GatewayTopic: "tenant/{{ .ClientID }}/gateway/{{ .GatewayAddress }}/{{ .EventType }}",
		DeviceTopic:  "tenant/{{ .ClientID }}/gateway/{{ .GatewayAddress }}/device/{{ .DeviceID }}/{{ .EventType }}",
	}
	client := &fakeClient{}
	publisher := NewPublisher(plan, client)
	if err := publisher.Observe(context.Background(), simruntime.Event{
		Type:   simruntime.EventFaultApplied,
		Source: "fault",
		Target: "factory-controller",
	}); err != nil {
		t.Fatal(err)
	}
	if len(client.published) != 1 {
		t.Fatalf("published = %d, want 1", len(client.published))
	}
	want := "tenant/diorama-modbus-factory/gateway/0200000140000119/device/factory-controller/fault.applied"
	if client.published[0].Topic != want {
		t.Fatalf("topic = %q, want %q", client.published[0].Topic, want)
	}
}

func TestPublisherReturnsTemplateExecutionErrors(t *testing.T) {
	plan := testPlan()
	plan.MQTT.Telemetry.DeviceTopic = "tenant/{{ .MissingVariable }}"
	publisher := NewPublisher(plan, &fakeClient{})
	err := publisher.Observe(context.Background(), simruntime.Event{
		Type:   simruntime.EventFaultApplied,
		Target: "factory-controller",
	})
	if err == nil {
		t.Fatal("Observe succeeded with invalid topic template variable")
	}
}

func testPlan() *scenario.Plan {
	return &scenario.Plan{
		MQTT: scenario.MQTTPlan{
			Enabled:  true,
			ClientID: "diorama-modbus-factory",
		},
		Gateways: map[scenario.GatewayID]scenario.GatewayPlan{
			"gw-factory": {ID: "gw-factory", Address: "0200000140000119"},
		},
		Devices: map[scenario.DeviceID]scenario.DevicePlan{
			"factory-controller": {ID: "factory-controller", Gateway: "gw-factory"},
		},
	}
}

type fakeClient struct {
	connected bool
	published []mqtt.Message
}

func (c *fakeClient) Connect(context.Context) error {
	c.connected = true
	return nil
}

func (c *fakeClient) Disconnect(context.Context) error {
	c.connected = false
	return nil
}

func (c *fakeClient) Subscribe(context.Context, string, byte, func(mqtt.Message)) error {
	return nil
}

func (c *fakeClient) Publish(_ context.Context, msg mqtt.Message) error {
	c.published = append(c.published, msg)
	return nil
}
