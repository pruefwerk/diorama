package scenario

import (
	"bytes"
	"fmt"
	"strconv"
	"text/template"
	"time"
)

func Validate(cfg *Config) Diagnostics {
	if cfg == nil {
		return Diagnostics{diag("scenario", CodeRequiredField, "scenario config is required")}
	}
	var diagnostics Diagnostics
	if cfg.Version == "" {
		diagnostics = append(diagnostics, diag("version", CodeRequiredField, "version is required"))
	} else if cfg.Version != VersionV02 {
		diagnostics = append(diagnostics, diag("version", CodeInvalidValue, fmt.Sprintf("unsupported scenario version %q", cfg.Version)))
	}
	diagnostics = append(diagnostics, validateRuntime(cfg.Runtime)...)
	diagnostics = append(diagnostics, validateMQTT(cfg.MQTT)...)
	gateways, gatewayDiagnostics := validateGateways(cfg.Gateways)
	diagnostics = append(diagnostics, gatewayDiagnostics...)
	devices, deviceDiagnostics := validateDevices(cfg.Devices, gateways)
	diagnostics = append(diagnostics, deviceDiagnostics...)
	diagnostics = append(diagnostics, validateFaults(cfg.Faults, devices)...)
	diagnostics = append(diagnostics, validateAssertions(cfg.Assertions, gateways, devices)...)
	return diagnostics
}

func validateRuntime(runtime RuntimeConfig) Diagnostics {
	var diagnostics Diagnostics
	if runtime.Duration == "" {
		diagnostics = append(diagnostics, diag("runtime.duration", CodeRequiredField, "runtime duration is required"))
	} else if _, err := time.ParseDuration(runtime.Duration); err != nil {
		diagnostics = append(diagnostics, diag("runtime.duration", CodeInvalidDuration, fmt.Sprintf("invalid duration %q", runtime.Duration)))
	}
	switch ClockMode(runtime.Clock.Mode) {
	case ClockModeFixedTick:
		if runtime.Clock.Tick == "" {
			diagnostics = append(diagnostics, diag("runtime.clock.tick", CodeRequiredField, "fixed-tick clock requires tick"))
		} else if _, err := time.ParseDuration(runtime.Clock.Tick); err != nil {
			diagnostics = append(diagnostics, diag("runtime.clock.tick", CodeInvalidDuration, fmt.Sprintf("invalid duration %q", runtime.Clock.Tick)))
		}
	case ClockModeRealTime, ClockModeFast:
		if runtime.Clock.Tick != "" {
			if _, err := time.ParseDuration(runtime.Clock.Tick); err != nil {
				diagnostics = append(diagnostics, diag("runtime.clock.tick", CodeInvalidDuration, fmt.Sprintf("invalid duration %q", runtime.Clock.Tick)))
			}
		}
	case "":
		diagnostics = append(diagnostics, diag("runtime.clock.mode", CodeRequiredField, "clock mode is required"))
	default:
		diagnostics = append(diagnostics, diag("runtime.clock.mode", CodeInvalidValue, fmt.Sprintf("unsupported clock mode %q", runtime.Clock.Mode)))
	}
	return diagnostics
}

func validateMQTT(mqtt MQTTConfig) Diagnostics {
	if !mqtt.Enabled {
		return nil
	}
	var diagnostics Diagnostics
	if mqtt.Broker == "" {
		diagnostics = append(diagnostics, diag("mqtt.broker", CodeRequiredField, "mqtt broker is required when mqtt.enabled=true"))
	}
	if mqtt.ClientID == "" {
		diagnostics = append(diagnostics, diag("mqtt.clientId", CodeRequiredField, "mqtt clientId is required when mqtt.enabled=true"))
	}
	diagnostics = append(diagnostics, validateMQTTTelemetry(mqtt.Telemetry)...)
	return diagnostics
}

func validateMQTTTelemetry(telemetry MQTTTelemetryConfig) Diagnostics {
	var diagnostics Diagnostics
	for path, value := range map[string]string{
		"mqtt.telemetry.gatewayTopic": telemetry.GatewayTopic,
		"mqtt.telemetry.deviceTopic":  telemetry.DeviceTopic,
	} {
		if value == "" {
			continue
		}
		tmpl, err := template.New(path).Option("missingkey=error").Parse(value)
		if err != nil {
			diagnostics = append(diagnostics, diag(path, CodeInvalidValue, fmt.Sprintf("invalid topic template: %v", err)))
			continue
		}
		if err := tmpl.Execute(&bytes.Buffer{}, map[string]string{
			"ClientID":       "client",
			"GatewayID":      "gateway",
			"GatewayAddress": "address",
			"DeviceID":       "device",
			"EventType":      "event",
		}); err != nil {
			diagnostics = append(diagnostics, diag(path, CodeInvalidValue, fmt.Sprintf("invalid topic template: %v", err)))
		}
	}
	return diagnostics
}

func validateGateways(gateways []GatewayConfig) (map[string]struct{}, Diagnostics) {
	seen := map[string]struct{}{}
	var diagnostics Diagnostics
	if len(gateways) == 0 {
		diagnostics = append(diagnostics, diag("gateways", CodeRequiredField, "at least one gateway is required"))
		return seen, diagnostics
	}
	for i, gateway := range gateways {
		if gateway.ID == "" {
			diagnostics = append(diagnostics, diag(fmt.Sprintf("gateways[%d].id", i), CodeRequiredField, "gateway id is required"))
		} else if _, ok := seen[gateway.ID]; ok {
			diagnostics = append(diagnostics, diag(fmt.Sprintf("gateways[%d].id", i), CodeDuplicateID, fmt.Sprintf("duplicate gateway id %q", gateway.ID)))
		} else {
			seen[gateway.ID] = struct{}{}
		}
		if gateway.Address == "" {
			diagnostics = append(diagnostics, diag(fmt.Sprintf("gateways[%d].address", i), CodeRequiredField, "gateway address is required"))
		}
	}
	return seen, diagnostics
}

func validateDevices(devices []DeviceConfig, gateways map[string]struct{}) (map[string]struct{}, Diagnostics) {
	seen := map[string]struct{}{}
	var diagnostics Diagnostics
	if len(devices) == 0 {
		diagnostics = append(diagnostics, diag("devices", CodeRequiredField, "at least one device is required"))
		return seen, diagnostics
	}
	for i, device := range devices {
		path := fmt.Sprintf("devices[%d]", i)
		if device.ID == "" {
			diagnostics = append(diagnostics, diag(path+".id", CodeRequiredField, "device id is required"))
		} else if _, ok := seen[device.ID]; ok {
			diagnostics = append(diagnostics, diag(path+".id", CodeDuplicateID, fmt.Sprintf("duplicate device id %q", device.ID)))
		} else {
			seen[device.ID] = struct{}{}
		}
		if device.Gateway == "" {
			diagnostics = append(diagnostics, diag(path+".gateway", CodeRequiredField, "device gateway is required"))
		} else if _, ok := gateways[device.Gateway]; !ok {
			diagnostics = append(diagnostics, diag(path+".gateway", CodeUnknownReference, fmt.Sprintf("unknown gateway %q", device.Gateway)))
		}
		switch Protocol(device.Protocol) {
		case ProtocolModbus:
			diagnostics = append(diagnostics, validateModbus(path+".modbus", device.Modbus)...)
		case "":
			diagnostics = append(diagnostics, diag(path+".protocol", CodeRequiredField, "device protocol is required"))
		default:
			diagnostics = append(diagnostics, diag(path+".protocol", CodeUnsupportedProtocol, fmt.Sprintf("unsupported protocol %q in diorama.v0.2", device.Protocol)))
		}
	}
	return seen, diagnostics
}

func validateModbus(path string, modbus *ModbusConfig) Diagnostics {
	if modbus == nil {
		return Diagnostics{diag(path, CodeRequiredField, "modbus config is required for protocol modbus")}
	}
	var diagnostics Diagnostics
	if modbus.UnitID < 1 || modbus.UnitID > 247 {
		diagnostics = append(diagnostics, diag(path+".unitId", CodeInvalidValue, "modbus unitId must be between 1 and 247"))
	}
	for rawAddress, register := range modbus.HoldingRegisters {
		registerPath := fmt.Sprintf("%s.holdingRegisters[%q]", path, rawAddress)
		if _, err := parseRegisterAddress(rawAddress); err != nil {
			diagnostics = append(diagnostics, diag(registerPath, CodeInvalidValue, err.Error()))
		}
		diagnostics = append(diagnostics, validateRegister(registerPath, register)...)
	}
	for i, rawAddress := range modbus.Writable {
		if _, err := parseRegisterAddress(rawAddress); err != nil {
			diagnostics = append(diagnostics, diag(fmt.Sprintf("%s.writable[%d]", path, i), CodeInvalidValue, err.Error()))
		}
	}
	return diagnostics
}

func validateRegister(path string, register RegisterConfig) Diagnostics {
	var diagnostics Diagnostics
	switch register.Type {
	case "bool":
		if _, ok := register.Value.(bool); !ok {
			diagnostics = append(diagnostics, diag(path+".value", CodeInvalidValue, "bool register value must be boolean"))
		}
	case "int64":
		if _, ok := registerNumber(register.Value); !ok {
			diagnostics = append(diagnostics, diag(path+".value", CodeInvalidValue, "int64 register value must be numeric"))
		}
	case "float64":
		if _, ok := registerNumber(register.Value); !ok {
			diagnostics = append(diagnostics, diag(path+".value", CodeInvalidValue, "float64 register value must be numeric"))
		}
	case "string":
		if _, ok := register.Value.(string); !ok {
			diagnostics = append(diagnostics, diag(path+".value", CodeInvalidValue, "string register value must be string"))
		}
	case "":
		diagnostics = append(diagnostics, diag(path+".type", CodeRequiredField, "register type is required"))
	default:
		diagnostics = append(diagnostics, diag(path+".type", CodeInvalidValue, fmt.Sprintf("unsupported register type %q", register.Type)))
	}
	return diagnostics
}

func validateFaults(faults []FaultConfig, devices map[string]struct{}) Diagnostics {
	var diagnostics Diagnostics
	for i, fault := range faults {
		path := fmt.Sprintf("faults[%d]", i)
		if fault.At == "" {
			diagnostics = append(diagnostics, diag(path+".at", CodeRequiredField, "fault time is required"))
		} else if _, err := time.ParseDuration(fault.At); err != nil {
			diagnostics = append(diagnostics, diag(path+".at", CodeInvalidDuration, fmt.Sprintf("invalid duration %q", fault.At)))
		}
		if fault.Target == "" {
			diagnostics = append(diagnostics, diag(path+".target", CodeRequiredField, "fault target is required"))
		} else if _, ok := devices[fault.Target]; !ok {
			diagnostics = append(diagnostics, diag(path+".target", CodeUnknownReference, fmt.Sprintf("unknown device %q", fault.Target)))
		}
		switch FaultKind(fault.Kind) {
		case FaultKindWarning, FaultKindOffline, FaultKindRecover:
		case "":
			diagnostics = append(diagnostics, diag(path+".kind", CodeRequiredField, "fault kind is required"))
		default:
			diagnostics = append(diagnostics, diag(path+".kind", CodeInvalidValue, fmt.Sprintf("unsupported fault kind %q", fault.Kind)))
		}
	}
	return diagnostics
}

func validateAssertions(assertions []AssertionConfig, gateways map[string]struct{}, devices map[string]struct{}) Diagnostics {
	var diagnostics Diagnostics
	seen := map[string]struct{}{}
	for i, assertion := range assertions {
		path := fmt.Sprintf("assertions[%d]", i)
		if assertion.Name == "" {
			diagnostics = append(diagnostics, diag(path+".name", CodeRequiredField, "assertion name is required"))
		} else if _, ok := seen[assertion.Name]; ok {
			diagnostics = append(diagnostics, diag(path+".name", CodeDuplicateID, fmt.Sprintf("duplicate assertion name %q", assertion.Name)))
		} else {
			seen[assertion.Name] = struct{}{}
		}
		expectPath := path + ".expect"
		switch assertion.Expect.Event {
		case "gateway.online":
			if assertion.Expect.Target == "" {
				diagnostics = append(diagnostics, diag(expectPath+".target", CodeRequiredField, "gateway.online assertion target is required"))
			} else if _, ok := gateways[assertion.Expect.Target]; !ok {
				diagnostics = append(diagnostics, diag(expectPath+".target", CodeUnknownReference, fmt.Sprintf("unknown gateway %q", assertion.Expect.Target)))
			}
		case "fault.applied", "fault.recovered":
			if assertion.Expect.Target == "" {
				diagnostics = append(diagnostics, diag(expectPath+".target", CodeRequiredField, fmt.Sprintf("%s assertion target is required", assertion.Expect.Event)))
			} else if _, ok := devices[assertion.Expect.Target]; !ok {
				diagnostics = append(diagnostics, diag(expectPath+".target", CodeUnknownReference, fmt.Sprintf("unknown device %q", assertion.Expect.Target)))
			}
		case "runtime.completed", "runtime.tick":
		case "":
			diagnostics = append(diagnostics, diag(expectPath+".event", CodeRequiredField, "assertion event is required"))
		default:
			diagnostics = append(diagnostics, diag(expectPath+".event", CodeInvalidValue, fmt.Sprintf("unsupported assertion event %q", assertion.Expect.Event)))
		}
		if assertion.Expect.At != "" {
			if _, err := time.ParseDuration(assertion.Expect.At); err != nil {
				diagnostics = append(diagnostics, diag(expectPath+".at", CodeInvalidDuration, fmt.Sprintf("invalid duration %q", assertion.Expect.At)))
			}
		}
	}
	return diagnostics
}

func parseRegisterAddress(raw string) (RegisterAddress, error) {
	parsed, err := strconv.ParseUint(raw, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid register address %q", raw)
	}
	return RegisterAddress(parsed), nil
}

func registerNumber(value any) (float64, bool) {
	switch v := value.(type) {
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case float64:
		return v, true
	default:
		return 0, false
	}
}
