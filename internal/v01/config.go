package v01

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

const Version = "diorama.v0.1"

var (
	ErrUnsupportedVersion = errors.New("unsupported v0.1 config version")
	ErrNoGateways         = errors.New("at least one gateway is required")
	ErrNoDevices          = errors.New("at least one device is required")
)

type Config struct {
	Version    string           `json:"version" yaml:"version"`
	Simulation SimulationConfig `json:"simulation" yaml:"simulation"`
	MQTT       MQTTConfig       `json:"mqtt" yaml:"mqtt"`
	Gateways   []GatewayConfig  `json:"gateways" yaml:"gateways"`
	Devices    []DeviceConfig   `json:"devices" yaml:"devices"`
	Faults     []FaultConfig    `json:"faults,omitempty" yaml:"faults,omitempty"`
	Commands   []CommandConfig  `json:"commands,omitempty" yaml:"commands,omitempty"`
	Transcript TranscriptConfig `json:"transcript" yaml:"transcript"`
}

type SimulationConfig struct {
	Name     string   `json:"name" yaml:"name"`
	Duration Duration `json:"duration" yaml:"duration"`
	Tick     Duration `json:"tick" yaml:"tick"`
}

type MQTTConfig struct {
	Broker   string `json:"broker" yaml:"broker"`
	ClientID string `json:"clientId" yaml:"clientId"`
}

type GatewayConfig struct {
	ID      string `json:"id" yaml:"id"`
	Address string `json:"address" yaml:"address"`
	Online  bool   `json:"online" yaml:"online"`
}

type DeviceConfig struct {
	ID        string                        `json:"id" yaml:"id"`
	Gateway   string                        `json:"gateway" yaml:"gateway"`
	Protocol  string                        `json:"protocol" yaml:"protocol"`
	Mode      string                        `json:"mode" yaml:"mode"`
	Metrics   []MetricConfig                `json:"metrics,omitempty" yaml:"metrics,omitempty"`
	Registers map[string]map[string]float64 `json:"registers,omitempty" yaml:"registers,omitempty"`
}

type MetricConfig struct {
	Name  string      `json:"name" yaml:"name"`
	Unit  string      `json:"unit,omitempty" yaml:"unit,omitempty"`
	Value ValueConfig `json:"value" yaml:"value"`
}

type ValueConfig struct {
	Type  string  `json:"type" yaml:"type"`
	Start float64 `json:"start" yaml:"start"`
	Step  float64 `json:"step" yaml:"step"`
}

type FaultConfig struct {
	At     Duration `json:"at" yaml:"at"`
	Target string   `json:"target" yaml:"target"`
	Kind   string   `json:"kind" yaml:"kind"`
	Reason string   `json:"reason,omitempty" yaml:"reason,omitempty"`
}

type CommandConfig struct {
	At         Duration `json:"at" yaml:"at"`
	Gateway    string   `json:"gateway" yaml:"gateway"`
	Protocol   string   `json:"protocol" yaml:"protocol"`
	CustomName string   `json:"customName" yaml:"customName"`
	Payload    any      `json:"payload" yaml:"payload"`
}

type TranscriptConfig struct {
	Path string `json:"path" yaml:"path"`
}

type Duration struct {
	time.Duration
	Set bool
}

func LoadFile(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	decoder := yaml.NewDecoder(bytes.NewReader(b))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, err
	} else if err == nil {
		return Config{}, errors.New("multiple config documents are not supported")
	}
	if err := Validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func Validate(cfg Config) error {
	if cfg.Version != Version {
		return fmt.Errorf("%w: %s", ErrUnsupportedVersion, cfg.Version)
	}
	if cfg.Simulation.Name == "" {
		return errors.New("simulation.name is required")
	}
	if cfg.Simulation.Duration.Duration <= 0 {
		return errors.New("simulation.duration must be greater than zero")
	}
	if cfg.Simulation.Tick.Duration <= 0 {
		return errors.New("simulation.tick must be greater than zero")
	}
	if cfg.MQTT.Broker == "" {
		return errors.New("mqtt.broker is required")
	}
	if cfg.MQTT.ClientID == "" {
		return errors.New("mqtt.clientId is required")
	}
	if len(cfg.Gateways) == 0 {
		return ErrNoGateways
	}
	if len(cfg.Devices) == 0 {
		return ErrNoDevices
	}
	gateways := map[string]GatewayConfig{}
	for _, gateway := range cfg.Gateways {
		if gateway.ID == "" || gateway.Address == "" {
			return errors.New("gateways require id and address")
		}
		gateways[gateway.ID] = gateway
	}
	devices := map[string]DeviceConfig{}
	for _, device := range cfg.Devices {
		if device.ID == "" || device.Gateway == "" || device.Protocol == "" || device.Mode == "" {
			return errors.New("devices require id, gateway, protocol, and mode")
		}
		if _, ok := gateways[device.Gateway]; !ok {
			return fmt.Errorf("device %s references unknown gateway %s", device.ID, device.Gateway)
		}
		devices[device.ID] = device
	}
	for _, fault := range cfg.Faults {
		if fault.Target == "" || fault.Kind == "" {
			return errors.New("faults require target and kind")
		}
		if _, ok := devices[fault.Target]; !ok {
			return fmt.Errorf("fault references unknown device %s", fault.Target)
		}
	}
	for _, command := range cfg.Commands {
		if command.Gateway == "" || command.Protocol == "" || command.CustomName == "" {
			return errors.New("commands require gateway, protocol, and customName")
		}
		if _, ok := gateways[command.Gateway]; !ok {
			return fmt.Errorf("command references unknown gateway %s", command.Gateway)
		}
	}
	if cfg.Transcript.Path == "" {
		return errors.New("transcript.path is required")
	}
	return nil
}

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	d.Set = true
	var s string
	if err := value.Decode(&s); err == nil {
		parsed, err := time.ParseDuration(s)
		if err != nil {
			return err
		}
		d.Duration = parsed
		return nil
	}
	var n int64
	if err := value.Decode(&n); err != nil {
		return err
	}
	d.Duration = time.Duration(n)
	return nil
}
