package scenario

const VersionV02 = "diorama.v0.2"

type Config struct {
	Version    string            `yaml:"version"`
	Runtime    RuntimeConfig     `yaml:"runtime"`
	MQTT       MQTTConfig        `yaml:"mqtt"`
	Gateways   []GatewayConfig   `yaml:"gateways"`
	Devices    []DeviceConfig    `yaml:"devices"`
	Faults     []FaultConfig     `yaml:"faults,omitempty"`
	Assertions []AssertionConfig `yaml:"assertions,omitempty"`
}

type RuntimeConfig struct {
	Duration string      `yaml:"duration"`
	Clock    ClockConfig `yaml:"clock"`
}

type ClockConfig struct {
	Mode string `yaml:"mode"`
	Tick string `yaml:"tick,omitempty"`
}

type MQTTConfig struct {
	Enabled   bool                `yaml:"enabled"`
	Broker    string              `yaml:"broker,omitempty"`
	ClientID  string              `yaml:"clientId,omitempty"`
	Telemetry MQTTTelemetryConfig `yaml:"telemetry,omitempty"`
}

type MQTTTelemetryConfig struct {
	GatewayTopic string `yaml:"gatewayTopic,omitempty"`
	DeviceTopic  string `yaml:"deviceTopic,omitempty"`
}

type GatewayConfig struct {
	ID      string `yaml:"id"`
	Address string `yaml:"address"`
	Online  *bool  `yaml:"online,omitempty"`
}

type DeviceConfig struct {
	ID       string        `yaml:"id"`
	Gateway  string        `yaml:"gateway"`
	Protocol string        `yaml:"protocol"`
	Modbus   *ModbusConfig `yaml:"modbus,omitempty"`
}

type ModbusConfig struct {
	UnitID           int                       `yaml:"unitId"`
	HoldingRegisters map[string]RegisterConfig `yaml:"holdingRegisters,omitempty"`
	Writable         []string                  `yaml:"writable,omitempty"`
}

type RegisterConfig struct {
	Type  string `yaml:"type"`
	Value any    `yaml:"value"`
	Unit  string `yaml:"unit,omitempty"`
}

type FaultConfig struct {
	At     string `yaml:"at"`
	Target string `yaml:"target"`
	Kind   string `yaml:"kind"`
	Reason string `yaml:"reason,omitempty"`
}

type AssertionConfig struct {
	Name   string                `yaml:"name"`
	Expect AssertionExpectConfig `yaml:"expect"`
}

type AssertionExpectConfig struct {
	Event  string `yaml:"event"`
	Source string `yaml:"source,omitempty"`
	Target string `yaml:"target,omitempty"`
	At     string `yaml:"at,omitempty"`
}
