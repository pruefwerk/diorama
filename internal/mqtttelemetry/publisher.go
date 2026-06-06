package mqtttelemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"text/template"

	"diorama/internal/scenario"
	"diorama/internal/simruntime"
	"diorama/internal/transport/mqtt"
)

type Publisher struct {
	plan   *scenario.Plan
	client mqtt.Client
}

type eventRecord struct {
	SimulationTime string `json:"simTime"`
	Type           string `json:"type"`
	Source         string `json:"source,omitempty"`
	Target         string `json:"target,omitempty"`
	Payload        any    `json:"payload,omitempty"`
}

type topicData struct {
	ClientID       string
	GatewayID      string
	GatewayAddress string
	DeviceID       string
	EventType      string
}

func NewPublisher(plan *scenario.Plan, client mqtt.Client) *Publisher {
	return &Publisher{plan: plan, client: client}
}

func (p *Publisher) Connect(ctx context.Context) error {
	if p == nil || p.client == nil || p.plan == nil || !p.plan.MQTT.Enabled {
		return nil
	}
	return p.client.Connect(ctx)
}

func (p *Publisher) Disconnect(ctx context.Context) error {
	if p == nil || p.client == nil || p.plan == nil || !p.plan.MQTT.Enabled {
		return nil
	}
	return p.client.Disconnect(ctx)
}

func (p *Publisher) Observe(ctx context.Context, event simruntime.Event) error {
	if p == nil || p.client == nil || p.plan == nil || !p.plan.MQTT.Enabled {
		return nil
	}
	topic, ok, err := p.topic(event)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	payload, err := json.Marshal(eventRecord{
		SimulationTime: event.SimulationTime.String(),
		Type:           event.Type,
		Source:         event.Source,
		Target:         event.Target,
		Payload:        event.Payload,
	})
	if err != nil {
		return err
	}
	return p.client.Publish(ctx, mqtt.Message{Topic: topic, Payload: payload})
}

func (p *Publisher) topic(event simruntime.Event) (string, bool, error) {
	switch event.Type {
	case simruntime.EventGatewayOnline:
		gateway, ok := p.plan.Gateways[scenario.GatewayID(event.Target)]
		if !ok {
			return "", false, nil
		}
		topic, err := renderTopic(defaultTopic(p.plan.MQTT.Telemetry.GatewayTopic, scenario.DefaultMQTTGatewayTelemetryTopic), topicData{
			ClientID:       p.planID(),
			GatewayID:      string(gateway.ID),
			GatewayAddress: string(gateway.Address),
			EventType:      event.Type,
		})
		return topic, err == nil, err
	case simruntime.EventFaultApplied, simruntime.EventFaultRecovered:
		device, ok := p.plan.Devices[scenario.DeviceID(event.Target)]
		if !ok {
			return "", false, nil
		}
		gateway := p.plan.Gateways[device.Gateway]
		topic, err := renderTopic(defaultTopic(p.plan.MQTT.Telemetry.DeviceTopic, scenario.DefaultMQTTDeviceTelemetryTopic), topicData{
			ClientID:       p.planID(),
			GatewayID:      string(device.Gateway),
			GatewayAddress: string(gateway.Address),
			DeviceID:       string(device.ID),
			EventType:      event.Type,
		})
		return topic, err == nil, err
	default:
		return "", false, nil
	}
}

func defaultTopic(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func renderTopic(topicTemplate string, data topicData) (string, error) {
	tmpl, err := template.New("topic").Option("missingkey=error").Parse(topicTemplate)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func (p *Publisher) planID() string {
	clientID := strings.TrimSpace(p.plan.MQTT.ClientID)
	if clientID == "" {
		return "scenario"
	}
	return clientID
}
