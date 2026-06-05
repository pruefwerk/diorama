package scenario

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadValidModbusFactory(t *testing.T) {
	cfg, err := Load("testdata/valid/modbus-factory.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Version != VersionV02 {
		t.Fatalf("version = %q, want %q", cfg.Version, VersionV02)
	}
	if diagnostics := Validate(cfg); diagnostics.HasErrors() {
		t.Fatalf("Validate() diagnostics = %+v, want none", diagnostics)
	}
}

func TestValidateRejectsMissingGateway(t *testing.T) {
	assertDiagnostic(t, "missing-gateway.yaml", "gateways", CodeRequiredField)
}

func TestValidateRejectsUnknownDeviceGateway(t *testing.T) {
	assertDiagnostic(t, "unknown-device-gateway.yaml", "devices[0].gateway", CodeUnknownReference)
}

func TestValidateRejectsInvalidDuration(t *testing.T) {
	assertDiagnostic(t, "invalid-duration.yaml", "runtime.duration", CodeInvalidDuration)
}

func TestValidateRejectsDuplicateGatewayID(t *testing.T) {
	assertDiagnostic(t, "duplicate-gateway-id.yaml", "gateways[1].id", CodeDuplicateID)
}

func TestValidateRejectsDuplicateDeviceID(t *testing.T) {
	assertDiagnostic(t, "duplicate-device-id.yaml", "devices[1].id", CodeDuplicateID)
}

func TestValidateRejectsUnsupportedProtocol(t *testing.T) {
	assertDiagnostic(t, "unsupported-protocol.yaml", "devices[0].protocol", CodeUnsupportedProtocol)
}

func TestLoadRejectsUnknownFields(t *testing.T) {
	_, err := Load(filepath.Join("testdata", "invalid", "unknown-field.yaml"))
	if err == nil {
		t.Fatal("Load() accepted unknown field")
	}
	if !strings.Contains(err.Error(), "field surprise not found") {
		t.Fatalf("Load() error = %v, want unknown field rejection", err)
	}
}

func TestLoadPlanReturnsDiagnosticsForInvalidConfig(t *testing.T) {
	plan, diagnostics := LoadPlan(filepath.Join("testdata", "invalid", "unsupported-protocol.yaml"))
	if plan != nil {
		t.Fatalf("LoadPlan() plan = %+v, want nil", plan)
	}
	if !diagnostics.HasErrors() {
		t.Fatal("LoadPlan() diagnostics empty, want unsupported protocol diagnostic")
	}
	if diagnostics[0].Path != "devices[0].protocol" || diagnostics[0].Code != CodeUnsupportedProtocol {
		t.Fatalf("LoadPlan() diagnostics = %+v, want unsupported protocol diagnostic", diagnostics)
	}
}

func TestCompilePlanModbusFactory(t *testing.T) {
	plan, diagnostics := LoadPlan("../../examples/modbus-factory.yaml")
	if diagnostics.HasErrors() {
		t.Fatalf("LoadPlan() diagnostics = %+v, want none", diagnostics)
	}
	if plan.Version != VersionV02 {
		t.Fatalf("plan version = %q, want %q", plan.Version, VersionV02)
	}
	if plan.Runtime.Duration != 2*time.Minute {
		t.Fatalf("duration = %s, want 2m", plan.Runtime.Duration)
	}
	if plan.Runtime.Clock.Mode != ClockModeFixedTick || plan.Runtime.Clock.Tick != time.Second {
		t.Fatalf("clock = %+v, want fixed-tick/1s", plan.Runtime.Clock)
	}
	if len(plan.Gateways) != 1 || len(plan.Devices) != 1 || len(plan.Faults) != 2 {
		t.Fatalf("plan shape gateways=%d devices=%d faults=%d, want 1/1/2", len(plan.Gateways), len(plan.Devices), len(plan.Faults))
	}
	gateway := plan.Gateways[GatewayID("gw-factory")]
	if gateway.Address != GatewayAddress("0200000140000119") || !gateway.Online {
		t.Fatalf("gateway plan = %+v, want resolved online gateway", gateway)
	}
	device := plan.Devices[DeviceID("factory-controller")]
	if device.Gateway != GatewayID("gw-factory") || device.Protocol != ProtocolModbus || device.Modbus == nil {
		t.Fatalf("device plan = %+v, want modbus device bound to gw-factory", device)
	}
	register := device.Modbus.HoldingRegisters[RegisterAddress(301)]
	if register.Type != "float64" || register.Value != 77.7 || register.Unit != "°C" {
		t.Fatalf("register 301 = %+v, want float64 77.7 °C", register)
	}
	if _, ok := device.Modbus.Writable[RegisterAddress(302)]; !ok {
		t.Fatalf("writable registers = %+v, want 302 writable", device.Modbus.Writable)
	}
	if plan.Faults[0].At != 30*time.Second || plan.Faults[0].Target != TargetID("factory-controller") || plan.Faults[0].Kind != FaultKindWarning {
		t.Fatalf("first fault = %+v, want warning at 30s", plan.Faults[0])
	}
	if plan.Faults[1].At != time.Minute || plan.Faults[1].Kind != FaultKindRecover {
		t.Fatalf("second fault = %+v, want recovery at 60s preserving source order", plan.Faults[1])
	}
}

func assertDiagnostic(t *testing.T, filename string, path string, code string) {
	t.Helper()
	cfg, err := Load(filepath.Join("testdata", "invalid", filename))
	if err != nil {
		t.Fatal(err)
	}
	diagnostics := Validate(cfg)
	for _, diagnostic := range diagnostics {
		if diagnostic.Path == path && diagnostic.Code == code {
			return
		}
	}
	t.Fatalf("diagnostics = %+v, want path %s code %s", diagnostics, path, code)
}
