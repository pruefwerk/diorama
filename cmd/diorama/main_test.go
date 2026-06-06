package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"diorama/internal/config"
	"diorama/internal/runtime"
)

func TestApplyEnvOverridesSetsBrokerAndSQLitePath(t *testing.T) {
	t.Setenv("DIORAMA_MQTT_BROKER_URL", "tcp://broker:1883")
	t.Setenv("DIORAMA_SQLITE_PATH", "/tmp/diorama/state.db")

	cfg := config.Config{}
	applyEnvOverrides(&cfg)

	if cfg.MQTT.BrokerURL != "tcp://broker:1883" {
		t.Fatalf("broker URL = %q, want override", cfg.MQTT.BrokerURL)
	}
	if !cfg.Runtime.SQLite.Enabled || cfg.Runtime.SQLite.Path != "/tmp/diorama/state.db" {
		t.Fatalf("sqlite config = %+v, want enabled override path", cfg.Runtime.SQLite)
	}
}

func TestApplyEnvOverridesSetsMQTTAuthAndTLS(t *testing.T) {
	t.Setenv("DIORAMA_MQTT_USERNAME", "gateway-user")
	t.Setenv("DIORAMA_MQTT_PASSWORD", "gateway-secret")
	t.Setenv("DIORAMA_MQTT_TLS_ENABLED", "true")
	t.Setenv("DIORAMA_MQTT_TLS_CA_FILE", "ca.pem")
	t.Setenv("DIORAMA_MQTT_TLS_CERT_FILE", "client.pem")
	t.Setenv("DIORAMA_MQTT_TLS_KEY_FILE", "client.key")
	t.Setenv("DIORAMA_MQTT_TLS_SERVER_NAME", "broker.example")
	t.Setenv("DIORAMA_MQTT_TLS_INSECURE_SKIP_VERIFY", "true")

	cfg := config.Config{}
	applyEnvOverrides(&cfg)

	if cfg.MQTT.Auth.Username != "gateway-user" || cfg.MQTT.Auth.Password != "gateway-secret" {
		t.Fatalf("mqtt auth = %+v, want env override", cfg.MQTT.Auth)
	}
	if !cfg.MQTT.TLS.Enabled ||
		cfg.MQTT.TLS.CAFile != "ca.pem" ||
		cfg.MQTT.TLS.CertFile != "client.pem" ||
		cfg.MQTT.TLS.KeyFile != "client.key" ||
		cfg.MQTT.TLS.ServerName != "broker.example" ||
		!cfg.MQTT.TLS.InsecureSkipVerify {
		t.Fatalf("mqtt tls = %+v, want env override", cfg.MQTT.TLS)
	}
}

func TestMQTTClientOptionsFromConfigResolvesTLSFiles(t *testing.T) {
	root := t.TempDir()
	caFile := filepath.Join(root, "ca.pem")
	if err := os.WriteFile(caFile, testCAPEM(t), 0o600); err != nil {
		t.Fatal(err)
	}

	options, err := mqttClientOptionsFromConfig(config.MQTTConfig{
		Auth: config.MQTTAuthConfig{Username: "user", Password: "password"},
		TLS: config.MQTTTLSConfig{
			Enabled:    true,
			CAFile:     "ca.pem",
			ServerName: "broker.example",
		},
	}, root)
	if err != nil {
		t.Fatalf("mqttClientOptionsFromConfig() = %v, want nil", err)
	}
	if options.Username != "user" || options.Password != "password" {
		t.Fatalf("auth options = %q/%q, want configured credentials", options.Username, options.Password)
	}
	if options.TLSConfig == nil || options.TLSConfig.RootCAs == nil || options.TLSConfig.ServerName != "broker.example" {
		t.Fatalf("tls options = %+v, want loaded CA and server name", options.TLSConfig)
	}
}

func TestFormatDeviceGroupsIncludesDuplex(t *testing.T) {
	got := formatDeviceGroups([]runtime.InventoryDeviceGroup{
		{Protocol: "meter-radio", Mode: "raw-replay", Duplex: "half", Count: 2},
	})
	if got != "meter-radio/raw-replay/half=2" {
		t.Fatalf("formatDeviceGroups() = %q, want duplex in summary", got)
	}
}

func TestFormatStartupInventoryLine(t *testing.T) {
	got := formatStartupInventoryLine(runtime.InventoryGateway{
		GatewayID:        "gw-alpha-001",
		Identifier:       "virtual-gateway@mvp",
		Lifecycle:        "online",
		ConnectedDevices: 2,
		DeviceGroups: []runtime.InventoryDeviceGroup{
			{Protocol: "meter-radio", Mode: "raw-replay", Duplex: "half", Count: 2},
		},
	})
	want := "virtual gateway gatewayId=gw-alpha-001 identifier=virtual-gateway@mvp connectedDevices=2 deviceGroups=meter-radio/raw-replay/half=2 lifecycle=online"
	if got != want {
		t.Fatalf("formatStartupInventoryLine() = %q, want %q", got, want)
	}
}

func TestParseRunConfigAppliesOverrides(t *testing.T) {
	cfg, err := parseRunConfig([]string{
		"../../examples/house-and-factory.yaml",
		"--mqtt", "tcp://broker.example:1883",
		"--transcript", filepath.Join(t.TempDir(), "demo.jsonl"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MQTT.Broker != "tcp://broker.example:1883" {
		t.Fatalf("mqtt broker = %q, want override", cfg.MQTT.Broker)
	}
	if filepath.Base(cfg.Transcript.Path) != "demo.jsonl" {
		t.Fatalf("transcript path = %q, want override", cfg.Transcript.Path)
	}
}

func TestValidateScenarioAcceptsV02Plan(t *testing.T) {
	if err := validateScenario("../../examples/modbus-factory.yaml"); err != nil {
		t.Fatal(err)
	}
}

func TestValidateScenarioReturnsV02Diagnostics(t *testing.T) {
	err := validateScenario("../../internal/scenario/testdata/invalid/unknown-device-gateway.yaml")
	if err == nil {
		t.Fatal("validateScenario accepted invalid v0.2 scenario")
	}
	if !strings.Contains(err.Error(), "devices[0].gateway") || !strings.Contains(err.Error(), `unknown gateway "gw-missing"`) {
		t.Fatalf("validation error = %q, want field-path diagnostic", err)
	}
}

func TestRunV02PlanWritesTranscript(t *testing.T) {
	transcriptPath := filepath.Join(t.TempDir(), "modbus-factory.jsonl")
	scenarioPath := writeV02CLITestScenario(t, t.TempDir(), true)
	err := runScenario(context.Background(), []string{
		scenarioPath,
		"--clock", "fast",
		"--duration", "61s",
		"--transcript", transcriptPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(transcriptPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
	if len(lines) == 0 {
		t.Fatal("transcript is empty")
	}
	var foundFault bool
	for _, line := range lines {
		var event map[string]any
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatal(err)
		}
		if event["type"] == "fault.applied" && event["simTime"] == "30s" {
			foundFault = true
		}
	}
	if !foundFault {
		t.Fatalf("transcript did not contain 30s fault event:\n%s", string(b))
	}
}

func TestRunV02PlanReturnsAssertionFailure(t *testing.T) {
	scenarioPath := writeV02CLITestScenario(t, t.TempDir(), false)
	err := runScenario(context.Background(), []string{
		scenarioPath,
		"--clock", "fast",
		"--transcript", filepath.Join(t.TempDir(), "missing-assertion.jsonl"),
	})
	if err == nil {
		t.Fatal("runScenario succeeded with missing assertion")
	}
	if !strings.Contains(err.Error(), "missing-fault") {
		t.Fatalf("run error = %q, want assertion failure", err)
	}
}

func writeV02CLITestScenario(t *testing.T, dir string, passingAssertion bool) string {
	t.Helper()
	assertionAt := "30s"
	assertionName := "fault-is-applied"
	if !passingAssertion {
		assertionAt = "1s"
		assertionName = "missing-fault"
	}
	scenarioPath := filepath.Join(dir, "scenario.yaml")
	if err := os.WriteFile(scenarioPath, []byte(fmt.Sprintf(`version: diorama.v0.2

runtime:
  duration: 2m
  clock:
    mode: fixed-tick
    tick: 1s

mqtt:
  enabled: false

gateways:
  - id: gw-factory
    address: "0200000140000119"

devices:
  - id: factory-controller
    gateway: gw-factory
    protocol: modbus
    modbus:
      unitId: 1
      holdingRegisters:
        "301":
          type: float64
          value: 77.7

faults:
  - at: 30s
    target: factory-controller
    kind: warning
    reason: simulated-device-timeout

assertions:
  - name: %s
    expect:
      event: fault.applied
      target: factory-controller
      at: %s
`, assertionName, assertionAt)), 0o600); err != nil {
		t.Fatal(err)
	}
	return scenarioPath
}

func TestParseRunConfigRequiresOneConfigPath(t *testing.T) {
	if _, err := parseRunConfig([]string{"--mqtt", "tcp://broker.example:1883"}); err == nil {
		t.Fatal("parseRunConfig without config path succeeded")
	}
	if _, err := parseRunConfig([]string{"../../examples/house-and-factory.yaml", "../../examples/house-and-factory.yaml"}); err == nil {
		t.Fatal("parseRunConfig with two config paths succeeded")
	}
}

func testCAPEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{Organization: []string{"Diorama Test CA"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
