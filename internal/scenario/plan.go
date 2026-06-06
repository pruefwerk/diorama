package scenario

import "time"

type GatewayID string
type DeviceID string
type TargetID string
type GatewayAddress string
type RegisterAddress uint16
type Protocol string
type ClockMode string
type FaultKind string

const (
	ProtocolModbus Protocol = "modbus"

	DefaultMQTTGatewayTelemetryTopic = "diorama/{{ .ClientID }}/gateways/{{ .GatewayID }}/events"
	DefaultMQTTDeviceTelemetryTopic  = "diorama/{{ .ClientID }}/gateways/{{ .GatewayID }}/devices/{{ .DeviceID }}/events"

	ClockModeFixedTick ClockMode = "fixed-tick"
	ClockModeRealTime  ClockMode = "real-time"
	ClockModeFast      ClockMode = "fast"

	FaultKindWarning FaultKind = "warning"
	FaultKindOffline FaultKind = "offline"
	FaultKindRecover FaultKind = "recover"
)

type NormalizedScenario struct {
	Version    string
	Runtime    RuntimePlan
	MQTT       MQTTPlan
	Gateways   []GatewayPlan
	Devices    []DevicePlan
	Faults     []FaultPlan
	Assertions []AssertionPlan
}

type Plan struct {
	Version    string
	Runtime    RuntimePlan
	MQTT       MQTTPlan
	Gateways   map[GatewayID]GatewayPlan
	Devices    map[DeviceID]DevicePlan
	Faults     []FaultPlan
	Assertions []AssertionPlan
}

type RuntimePlan struct {
	Duration time.Duration
	Clock    ClockPlan
}

type ClockPlan struct {
	Mode ClockMode
	Tick time.Duration
}

type MQTTPlan struct {
	Enabled   bool
	Broker    string
	ClientID  string
	Telemetry MQTTTelemetryPlan
}

type MQTTTelemetryPlan struct {
	GatewayTopic string
	DeviceTopic  string
}

type GatewayPlan struct {
	ID      GatewayID
	Address GatewayAddress
	Online  bool
}

type DevicePlan struct {
	ID       DeviceID
	Gateway  GatewayID
	Protocol Protocol
	Modbus   *ModbusPlan
}

type ModbusPlan struct {
	UnitID           uint8
	HoldingRegisters map[RegisterAddress]RegisterValue
	Writable         map[RegisterAddress]struct{}
}

type RegisterValue struct {
	Type  string
	Value any
	Unit  string
}

type FaultPlan struct {
	At     time.Duration
	Target TargetID
	Kind   FaultKind
	Reason string
}

type AssertionPlan struct {
	Name   string
	Expect AssertionExpectPlan
}

type AssertionExpectPlan struct {
	Event  string
	Source string
	Target string
	At     *time.Duration
}

func Compile(ns *NormalizedScenario) (*Plan, Diagnostics) {
	if ns == nil {
		return nil, Diagnostics{diag("scenario", CodeRequiredField, "normalized scenario is required")}
	}
	plan := &Plan{
		Version:    ns.Version,
		Runtime:    ns.Runtime,
		MQTT:       ns.MQTT,
		Gateways:   map[GatewayID]GatewayPlan{},
		Devices:    map[DeviceID]DevicePlan{},
		Faults:     append([]FaultPlan(nil), ns.Faults...),
		Assertions: append([]AssertionPlan(nil), ns.Assertions...),
	}
	for _, gateway := range ns.Gateways {
		plan.Gateways[gateway.ID] = gateway
	}
	for _, device := range ns.Devices {
		plan.Devices[device.ID] = device
	}
	return plan, nil
}
