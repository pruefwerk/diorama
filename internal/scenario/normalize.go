package scenario

import (
	"strconv"
	"time"
)

func Normalize(cfg *Config) (*NormalizedScenario, Diagnostics) {
	if diagnostics := Validate(cfg); diagnostics.HasErrors() {
		return nil, diagnostics
	}
	duration, _ := time.ParseDuration(cfg.Runtime.Duration)
	var tick time.Duration
	if cfg.Runtime.Clock.Tick != "" {
		tick, _ = time.ParseDuration(cfg.Runtime.Clock.Tick)
	}
	normalized := &NormalizedScenario{
		Version: cfg.Version,
		Runtime: RuntimePlan{
			Duration: duration,
			Clock: ClockPlan{
				Mode: ClockMode(cfg.Runtime.Clock.Mode),
				Tick: tick,
			},
		},
		MQTT: MQTTPlan{
			Enabled:  cfg.MQTT.Enabled,
			Broker:   cfg.MQTT.Broker,
			ClientID: cfg.MQTT.ClientID,
			Telemetry: MQTTTelemetryPlan{
				GatewayTopic: defaultString(cfg.MQTT.Telemetry.GatewayTopic, DefaultMQTTGatewayTelemetryTopic),
				DeviceTopic:  defaultString(cfg.MQTT.Telemetry.DeviceTopic, DefaultMQTTDeviceTelemetryTopic),
			},
		},
		Gateways:   make([]GatewayPlan, 0, len(cfg.Gateways)),
		Devices:    make([]DevicePlan, 0, len(cfg.Devices)),
		Faults:     make([]FaultPlan, 0, len(cfg.Faults)),
		Assertions: make([]AssertionPlan, 0, len(cfg.Assertions)),
	}
	for _, gateway := range cfg.Gateways {
		online := true
		if gateway.Online != nil {
			online = *gateway.Online
		}
		normalized.Gateways = append(normalized.Gateways, GatewayPlan{
			ID:      GatewayID(gateway.ID),
			Address: GatewayAddress(gateway.Address),
			Online:  online,
		})
	}
	for _, device := range cfg.Devices {
		normalized.Devices = append(normalized.Devices, DevicePlan{
			ID:       DeviceID(device.ID),
			Gateway:  GatewayID(device.Gateway),
			Protocol: Protocol(device.Protocol),
			Modbus:   normalizeModbus(device.Modbus),
		})
	}
	for _, fault := range cfg.Faults {
		at, _ := time.ParseDuration(fault.At)
		normalized.Faults = append(normalized.Faults, FaultPlan{
			At:     at,
			Target: TargetID(fault.Target),
			Kind:   FaultKind(fault.Kind),
			Reason: fault.Reason,
		})
	}
	for _, assertion := range cfg.Assertions {
		var at *time.Duration
		if assertion.Expect.At != "" {
			parsed, _ := time.ParseDuration(assertion.Expect.At)
			at = &parsed
		}
		normalized.Assertions = append(normalized.Assertions, AssertionPlan{
			Name: assertion.Name,
			Expect: AssertionExpectPlan{
				Event:  assertion.Expect.Event,
				Source: assertion.Expect.Source,
				Target: assertion.Expect.Target,
				At:     at,
			},
		})
	}
	return normalized, nil
}

func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func normalizeModbus(modbus *ModbusConfig) *ModbusPlan {
	if modbus == nil {
		return nil
	}
	out := &ModbusPlan{
		UnitID:           uint8(modbus.UnitID),
		HoldingRegisters: map[RegisterAddress]RegisterValue{},
		Writable:         map[RegisterAddress]struct{}{},
	}
	for rawAddress, register := range modbus.HoldingRegisters {
		parsed, _ := strconv.ParseUint(rawAddress, 10, 16)
		out.HoldingRegisters[RegisterAddress(parsed)] = RegisterValue{Type: register.Type, Value: register.Value, Unit: register.Unit}
	}
	for _, rawAddress := range modbus.Writable {
		parsed, _ := strconv.ParseUint(rawAddress, 10, 16)
		out.Writable[RegisterAddress(parsed)] = struct{}{}
	}
	return out
}
