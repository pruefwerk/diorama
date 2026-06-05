package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestLoadMVPConfig(t *testing.T) {
	cfg, err := Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Version != SchemaVersion {
		t.Fatalf("version = %q, want %q", cfg.Version, SchemaVersion)
	}
	if err := Validate(&cfg); err != nil {
		t.Fatal(err)
	}
	if got := len(cfg.Gateways); got != 1 {
		t.Fatalf("gateways = %d, want 1", got)
	}
	if got := len(cfg.Devices); got != 1 {
		t.Fatalf("devices = %d, want 1", got)
	}
	link := cfg.Devices[0].Link
	if link.Duplex != "half" {
		t.Fatalf("device link duplex = %q, want half", link.Duplex)
	}
	if link.BusyBehavior != "traceAndDrop" {
		t.Fatalf("device link busyBehavior = %q, want traceAndDrop", link.BusyBehavior)
	}
	if cfg.Templates.DeviceListResponse.Encoding != "json" {
		t.Fatalf("device list response template encoding = %q, want json", cfg.Templates.DeviceListResponse.Encoding)
	}
	if cfg.Templates.DeviceListResponse.Content == "" {
		t.Fatal("expected device list response template content")
	}
}

func TestDeploymentMVPConfigsStayAlignedWithRootConfig(t *testing.T) {
	root, err := Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(&root); err != nil {
		t.Fatal(err)
	}

	compose, err := Load("../../deployments/docker-compose/config")
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(&compose); err != nil {
		t.Fatal(err)
	}
	assertEquivalentMVPConfig(t, root, compose, "docker-compose")

	helm := loadHelmMVPConfig(t, "../../deployments/helm/values.yaml")
	if err := Validate(&helm); err != nil {
		t.Fatal(err)
	}
	assertEquivalentMVPConfig(t, root, helm, "helm")
}

func loadHelmMVPConfig(t *testing.T, path string) Config {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Config map[string]string `yaml:"config"`
	}
	if err := yaml.Unmarshal(content, &values); err != nil {
		t.Fatal(err)
	}
	raw := values.Config["mvp.yaml"]
	if strings.TrimSpace(raw) == "" {
		t.Fatal("helm values missing config.mvp.yaml")
	}
	var cfg Config
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func assertEquivalentMVPConfig(t *testing.T, root Config, candidate Config, name string) {
	t.Helper()
	candidate.MQTT.BrokerURL = root.MQTT.BrokerURL
	if !reflect.DeepEqual(candidate, root) {
		t.Fatalf("%s MVP config drifted from root config\nroot=%+v\ncandidate=%+v", name, root, candidate)
	}
}

func TestLoadWithRootReturnsConfigDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mvp.yaml"), []byte(`version: gateway-sim.v0.7`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, root, err := LoadWithRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Version != SchemaVersion {
		t.Fatalf("version = %q, want %q", cfg.Version, SchemaVersion)
	}
	if root != dir {
		t.Fatalf("root = %q, want %q", root, dir)
	}
}

func TestLoadWithRootReturnsParentForConfigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(`version: gateway-sim.v0.7`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, root, err := LoadWithRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Version != SchemaVersion {
		t.Fatalf("version = %q, want %q", cfg.Version, SchemaVersion)
	}
	if root != dir {
		t.Fatalf("root = %q, want %q", root, dir)
	}
}

func TestValidateDefaultsDeviceLink(t *testing.T) {
	cfg := minimalConfig()
	if err := Validate(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Devices[0].Link.Duplex != "full" {
		t.Fatalf("device link duplex = %q, want full", cfg.Devices[0].Link.Duplex)
	}
	if cfg.Devices[0].Link.BusyBehavior != "traceAndDrop" {
		t.Fatalf("device link busyBehavior = %q, want traceAndDrop", cfg.Devices[0].Link.BusyBehavior)
	}
}

func TestValidateDefaultsMailboxConfig(t *testing.T) {
	cfg := minimalConfig()
	if err := Validate(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.Mailbox.GatewayCapacity.Value != 1024 {
		t.Fatalf("gateway capacity = %d, want 1024", cfg.Runtime.Mailbox.GatewayCapacity.Value)
	}
	if cfg.Runtime.Mailbox.TellTimeout.Duration.String() != "5s" {
		t.Fatalf("tell timeout = %s, want 5s", cfg.Runtime.Mailbox.TellTimeout.Duration)
	}
	if cfg.Runtime.Mailbox.OverflowPolicy != "traceAndDrop" {
		t.Fatalf("overflow policy = %q, want traceAndDrop", cfg.Runtime.Mailbox.OverflowPolicy)
	}
}

func TestValidatePreservesExplicitZeroMailboxTimeout(t *testing.T) {
	cfg := minimalConfig()
	cfg.Runtime.Mailbox.TellTimeout.Set = true
	cfg.Runtime.Mailbox.TellTimeout.Duration = 0

	if err := Validate(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.Mailbox.TellTimeout.Duration != 0 {
		t.Fatalf("tell timeout = %s, want explicit zero", cfg.Runtime.Mailbox.TellTimeout.Duration)
	}
}

func TestValidatePreservesExplicitZeroMailboxCapacity(t *testing.T) {
	cfg := minimalConfig()
	cfg.Runtime.Mailbox.GatewayCapacity.Set = true
	cfg.Runtime.Mailbox.GatewayCapacity.Value = 0

	if err := Validate(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.Mailbox.GatewayCapacity.Value != 0 {
		t.Fatalf("gateway capacity = %d, want explicit zero", cfg.Runtime.Mailbox.GatewayCapacity.Value)
	}
}

func TestValidateRejectsExplicitZeroLifecycleDuration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte(`
version: gateway-sim.v0.7
simulation:
  timeMode: realtime
runtime:
  lifecycle:
    rebootDisconnectDelay: 0s
`)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidLifecycleDuration) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidLifecycleDuration)
	}
}

func TestValidateRejectsEnabledSQLiteWithoutPath(t *testing.T) {
	cfg := minimalConfig()
	cfg.Runtime.SQLite.Enabled = true
	cfg.Runtime.SQLite.Path = " "

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidSQLiteConfig) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidSQLiteConfig)
	}
}

func TestLoadMissingDirectoryConfigReturnsNotFound(t *testing.T) {
	dir := t.TempDir()
	_, err := Load(dir)
	if !errors.Is(err, ErrConfigFileNotFound) {
		t.Fatalf("Load() error = %v, want %v", err, ErrConfigFileNotFound)
	}
}

func TestLoadRejectsUnsupportedConfigFileFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`version = "gateway-sim.v0.7"`), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if !errors.Is(err, ErrUnsupportedConfigFormat) {
		t.Fatalf("Load() error = %v, want %v", err, ErrUnsupportedConfigFormat)
	}
}

func TestLoadRejectsUnknownYAMLFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte(`
version: gateway-sim.v0.7
mqtt:
  brokerUrl: tcp://localhost:1883
  unsupportedNested: true
unsupportedTopLevel: true
`)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "unsupportedNested") {
		t.Fatalf("Load() error = %v, want unknown nested field error", err)
	}
}

func TestLoadRejectsUnknownJSONFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := []byte(`{"version":"gateway-sim.v0.7","unsupportedTopLevel":true}`)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "unsupportedTopLevel") {
		t.Fatalf("Load() error = %v, want unknown field error", err)
	}
}

func TestLoadRejectsMultipleYAMLDocuments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := []byte(`
version: gateway-sim.v0.7
---
version: gateway-sim.v0.7
`)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if !errors.Is(err, ErrMultipleConfigDocuments) {
		t.Fatalf("Load() error = %v, want %v", err, ErrMultipleConfigDocuments)
	}
}

func TestLoadRejectsMultipleJSONDocuments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := []byte(`{"version":"gateway-sim.v0.7"} {"version":"gateway-sim.v0.7"}`)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if !errors.Is(err, ErrMultipleConfigDocuments) {
		t.Fatalf("Load() error = %v, want %v", err, ErrMultipleConfigDocuments)
	}
}

func TestValidateRejectsInvalidSimulationTimeMode(t *testing.T) {
	cfg := minimalConfig()
	cfg.Simulation.TimeMode = "simulated"

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidSimulationTimeMode) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidSimulationTimeMode)
	}
}

func TestValidateRejectsInvalidDeviceLink(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Config)
		want error
	}{
		{
			name: "duplex",
			edit: func(cfg *Config) {
				cfg.Devices[0].Link.Duplex = "sideways"
			},
			want: ErrInvalidDeviceDuplex,
		},
		{
			name: "busy behavior",
			edit: func(cfg *Config) {
				cfg.Devices[0].Link.BusyBehavior = "deferUntilIdle"
			},
			want: ErrInvalidLinkBusyBehavior,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			tt.edit(&cfg)
			if err := Validate(&cfg); err != tt.want {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestValidateRejectsInvalidDeviceProtocol(t *testing.T) {
	cfg := minimalConfig()
	cfg.Devices[0].Protocol = "modbus"
	cfg.Bindings[0].Protocol = "modbus"

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidDeviceProtocol) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidDeviceProtocol)
	}
}

func TestValidateRejectsInvalidDeviceID(t *testing.T) {
	cfg := minimalConfig()
	cfg.Devices[0].ID = "dev/1"
	cfg.Bindings[0].Device = "dev/1"

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidDeviceID) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidDeviceID)
	}
}

func TestValidateRejectsInvalidDeviceIdentity(t *testing.T) {
	tests := []struct {
		name string
		edit func(*DeviceIdentity)
	}{
		{
			name: "manufacturer",
			edit: func(identity *DeviceIdentity) {
				identity.Manufacturer = " "
			},
		},
		{
			name: "serial number",
			edit: func(identity *DeviceIdentity) {
				identity.SerialNumber = " "
			},
		},
		{
			name: "device type",
			edit: func(identity *DeviceIdentity) {
				identity.DeviceType = " "
			},
		},
		{
			name: "version",
			edit: func(identity *DeviceIdentity) {
				identity.Version = 0
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			tt.edit(&cfg.Devices[0].Identity)
			if err := Validate(&cfg); !errors.Is(err, ErrInvalidDeviceIdentity) {
				t.Fatalf("Validate() = %v, want %v", err, ErrInvalidDeviceIdentity)
			}
		})
	}
}

func TestValidateRejectsInvalidMailboxConfig(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Config)
	}{
		{
			name: "negative capacity",
			edit: func(cfg *Config) {
				cfg.Runtime.Mailbox.GatewayCapacity.Set = true
				cfg.Runtime.Mailbox.GatewayCapacity.Value = -1
			},
		},
		{
			name: "negative timeout",
			edit: func(cfg *Config) {
				cfg.Runtime.Mailbox.TellTimeout.Duration = -1
			},
		},
		{
			name: "unsupported overflow policy",
			edit: func(cfg *Config) {
				cfg.Runtime.Mailbox.OverflowPolicy = "block"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			tt.edit(&cfg)
			if err := Validate(&cfg); err != ErrInvalidMailboxConfig {
				t.Fatalf("Validate() = %v, want %v", err, ErrInvalidMailboxConfig)
			}
		})
	}
}

func TestValidateRejectsInvalidMQTTSessionMode(t *testing.T) {
	cfg := minimalConfig()
	cfg.MQTT.SessionMode = "sharedClient"
	if err := Validate(&cfg); err != ErrInvalidMQTTSessionMode {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidMQTTSessionMode)
	}
}

func TestValidateRejectsInvalidMQTTClientIDInputs(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Config)
		want error
	}{
		{
			name: "prefix",
			edit: func(cfg *Config) {
				cfg.MQTT.ClientIDPrefix = "gateway sim"
			},
			want: ErrInvalidClientIDPrefix,
		},
		{
			name: "combined length",
			edit: func(cfg *Config) {
				cfg.MQTT.ClientIDPrefix = strings.Repeat("a", 120)
				cfg.Gateways[0].ID = "gateway-001"
				cfg.Bindings[0].Gateway = "gateway-001"
			},
			want: ErrInvalidMQTTClientIDLength,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			tt.edit(&cfg)
			if err := Validate(&cfg); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestValidateRejectsInvalidMQTTBrokerURL(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{name: "blank", url: ""},
		{name: "missing host", url: "tcp://"},
		{name: "unsupported scheme", url: "mqtt://localhost:1883"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			cfg.MQTT.BrokerURL = tt.url
			if err := Validate(&cfg); !errors.Is(err, ErrInvalidMQTTBrokerURL) {
				t.Fatalf("Validate() = %v, want %v", err, ErrInvalidMQTTBrokerURL)
			}
		})
	}
}

func TestValidateAcceptsSecureMQTTBrokerURLSchemes(t *testing.T) {
	for _, brokerURL := range []string{"ssl://localhost:8883", "tls://localhost:8883", "tcps://localhost:8883"} {
		t.Run(brokerURL, func(t *testing.T) {
			cfg := minimalConfig()
			cfg.MQTT.BrokerURL = brokerURL
			if err := Validate(&cfg); err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestValidateRejectsInvalidMQTTAuthConfig(t *testing.T) {
	cfg := minimalConfig()
	cfg.MQTT.Auth.Password = "secret"
	if err := Validate(&cfg); !errors.Is(err, ErrInvalidMQTTAuthConfig) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidMQTTAuthConfig)
	}
}

func TestValidateRejectsInvalidMQTTTLSConfig(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Config)
	}{
		{
			name: "cert without key",
			edit: func(cfg *Config) {
				cfg.MQTT.BrokerURL = "ssl://localhost:8883"
				cfg.MQTT.TLS.CertFile = "client.crt"
			},
		},
		{
			name: "key without cert",
			edit: func(cfg *Config) {
				cfg.MQTT.BrokerURL = "ssl://localhost:8883"
				cfg.MQTT.TLS.KeyFile = "client.key"
			},
		},
		{
			name: "tls enabled on plaintext scheme",
			edit: func(cfg *Config) {
				cfg.MQTT.BrokerURL = "tcp://localhost:1883"
				cfg.MQTT.TLS.Enabled = true
			},
		},
		{
			name: "tls options on plaintext scheme",
			edit: func(cfg *Config) {
				cfg.MQTT.BrokerURL = "tcp://localhost:1883"
				cfg.MQTT.TLS.ServerName = "broker.example"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			tt.edit(&cfg)
			if err := Validate(&cfg); !errors.Is(err, ErrInvalidMQTTTLSConfig) {
				t.Fatalf("Validate() = %v, want %v", err, ErrInvalidMQTTTLSConfig)
			}
		})
	}
}

func TestValidateWithRootRejectsMissingMQTTTLSFile(t *testing.T) {
	cfg := minimalConfig()
	cfg.MQTT.BrokerURL = "ssl://localhost:8883"
	cfg.MQTT.TLS.Enabled = true
	cfg.MQTT.TLS.CAFile = "missing-ca.pem"

	if err := ValidateWithRoot(&cfg, t.TempDir()); !errors.Is(err, ErrInvalidMQTTTLSConfig) {
		t.Fatalf("ValidateWithRoot() = %v, want %v", err, ErrInvalidMQTTTLSConfig)
	}
}

func TestValidateRejectsEmptyTopologyCollections(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Config)
		want error
	}{
		{
			name: "gateways",
			edit: func(cfg *Config) {
				cfg.Gateways = nil
			},
			want: ErrGatewayRequired,
		},
		{
			name: "devices",
			edit: func(cfg *Config) {
				cfg.Devices = nil
			},
			want: ErrDeviceRequired,
		},
		{
			name: "bindings",
			edit: func(cfg *Config) {
				cfg.Bindings = nil
			},
			want: ErrBindingRequired,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			tt.edit(&cfg)
			if err := Validate(&cfg); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestValidateRejectsInvalidGatewayLifecycleState(t *testing.T) {
	cfg := minimalConfig()
	cfg.Gateways[0].Lifecycle.InitialState = "sleeping"
	if err := Validate(&cfg); !errors.Is(err, ErrInvalidGatewayLifecycle) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidGatewayLifecycle)
	}
}

func TestValidateRejectsBlankGatewayProfile(t *testing.T) {
	cfg := minimalConfig()
	cfg.Gateways[0].Profile = " "

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidGatewayProfile) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidGatewayProfile)
	}
}

func TestValidateAllowsOmittedGatewayLifecycleState(t *testing.T) {
	cfg := minimalConfig()
	cfg.Gateways[0].Lifecycle.InitialState = ""
	if err := Validate(&cfg); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	if cfg.Gateways[0].Lifecycle.InitialState != "online" {
		t.Fatalf("initial state = %q, want online", cfg.Gateways[0].Lifecycle.InitialState)
	}
}

func TestValidateRejectsInvalidGatewayTopics(t *testing.T) {
	tests := []struct {
		name string
		edit func(*GatewayTopicsConfig)
	}{
		{
			name: "modern disabled",
			edit: func(topics *GatewayTopicsConfig) {
				topics.Modern = false
			},
		},
		{
			name: "legacy enabled",
			edit: func(topics *GatewayTopicsConfig) {
				topics.Legacy = true
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			tt.edit(&cfg.Gateways[0].Topics)
			if err := Validate(&cfg); !errors.Is(err, ErrInvalidGatewayTopics) {
				t.Fatalf("Validate() = %v, want %v", err, ErrInvalidGatewayTopics)
			}
		})
	}
}

func TestValidateRejectsInvalidInlineStreamContent(t *testing.T) {
	tests := []struct {
		name string
		edit func(*StreamSpec)
		want error
	}{
		{
			name: "empty",
			edit: func(s *StreamSpec) {
				s.Content = "\n  \n"
			},
			want: ErrEmptyStream,
		},
		{
			name: "hex",
			edit: func(s *StreamSpec) {
				s.Encoding = "hex"
				s.Content = "not-hex"
			},
			want: ErrInvalidStreamContent,
		},
		{
			name: "jsonl",
			edit: func(s *StreamSpec) {
				s.Encoding = "jsonl"
				s.Content = `{"ok":`
			},
			want: ErrInvalidStreamContent,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			stream := &cfg.Devices[0].Behavior.RawReplay.Emissions[0].Stream
			tt.edit(stream)
			err := Validate(&cfg)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestValidateRejectsInvalidStreamSource(t *testing.T) {
	tests := []struct {
		name string
		edit func(*StreamSpec)
	}{
		{
			name: "content and contentRef",
			edit: func(s *StreamSpec) {
				s.Content = "00"
				s.ContentRef = "payloads.hex"
			},
		},
		{
			name: "no content source",
			edit: func(s *StreamSpec) {
				s.Content = ""
				s.ContentRef = ""
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			stream := &cfg.Devices[0].Behavior.RawReplay.Emissions[0].Stream
			tt.edit(stream)
			if err := Validate(&cfg); !errors.Is(err, ErrInvalidStreamSource) {
				t.Fatalf("Validate() = %v, want %v", err, ErrInvalidStreamSource)
			}
		})
	}
}

func TestValidateRejectsUnsafeStreamContentRef(t *testing.T) {
	tests := []struct {
		name string
		ref  string
	}{
		{name: "absolute", ref: "/tmp/payloads.hex"},
		{name: "parent", ref: "../payloads.hex"},
		{name: "escaped parent", ref: "payloads/../../outside.hex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			stream := &cfg.Devices[0].Behavior.RawReplay.Emissions[0].Stream
			stream.Content = ""
			stream.ContentRef = tt.ref
			if err := Validate(&cfg); !errors.Is(err, ErrInvalidStreamContentRef) {
				t.Fatalf("Validate() = %v, want %v", err, ErrInvalidStreamContentRef)
			}
		})
	}
}

func TestValidateAllowsNoopFaultProfile(t *testing.T) {
	cfg := minimalConfig()
	cfg.FaultProfiles = []FaultProfileConfig{
		{ID: "none", Enabled: false},
	}

	if err := Validate(&cfg); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func TestValidateRejectsNonNoopFaultProfiles(t *testing.T) {
	tests := []struct {
		name    string
		profile FaultProfileConfig
	}{
		{name: "enabled none", profile: FaultProfileConfig{ID: "none", Enabled: true}},
		{name: "future profile", profile: FaultProfileConfig{ID: "latency", Enabled: false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			cfg.FaultProfiles = []FaultProfileConfig{tt.profile}
			if err := Validate(&cfg); !errors.Is(err, ErrFaultsDeferredInMVP) {
				t.Fatalf("Validate() = %v, want %v", err, ErrFaultsDeferredInMVP)
			}
		})
	}
}

func TestValidateRejectsInvalidTemplate(t *testing.T) {
	cfg := minimalConfig()
	cfg.Templates.DeviceListResponse.Encoding = "json"
	cfg.Templates.DeviceListResponse.Content = "{{"
	if err := Validate(&cfg); !errors.Is(err, ErrInvalidTemplateContent) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidTemplateContent)
	}
}

func TestValidateRejectsJSONTemplateRenderingInvalidJSON(t *testing.T) {
	cfg := minimalConfig()
	cfg.Templates.DeviceListResponse.Encoding = "json"
	cfg.Templates.DeviceListResponse.Content = "not-json"
	if err := Validate(&cfg); !errors.Is(err, ErrInvalidTemplateContent) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidTemplateContent)
	}
}

func TestValidateRejectsJSONTemplateThatBreaksWithNoVisibleDevices(t *testing.T) {
	cfg := minimalConfig()
	cfg.Templates.DeviceListResponse.Encoding = "json"
	cfg.Templates.DeviceListResponse.Content = `{"items":[{{ range .Devices }}{"serialNumber":{{ json .SerialNumber }}}{{ end }},]}`

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidTemplateContent) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidTemplateContent)
	}
}

func TestValidateRejectsUnknownBindingVisibility(t *testing.T) {
	cfg := minimalConfig()
	cfg.Bindings[0].VisibleIn = []string{"device-list", "unknown-surface"}

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidBindingVisibility) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidBindingVisibility)
	}
}

func TestValidateRejectsDuplicateBindingTarget(t *testing.T) {
	cfg := minimalConfig()
	cfg.Bindings = append(cfg.Bindings, BindingConfig{
		ID:        "binding2",
		Gateway:   cfg.Bindings[0].Gateway,
		Device:    cfg.Bindings[0].Device,
		Protocol:  cfg.Bindings[0].Protocol,
		Active:    true,
		VisibleIn: []string{"device-list"},
	})

	if err := Validate(&cfg); !errors.Is(err, ErrDuplicateBindingTarget) {
		t.Fatalf("Validate() = %v, want %v", err, ErrDuplicateBindingTarget)
	}
}

func TestValidateRejectsDuplicateBindingID(t *testing.T) {
	cfg := minimalConfig()
	binding := cfg.Bindings[0]
	binding.Device = "dev2"
	cfg.Devices = append(cfg.Devices, DeviceConfig{
		ID:       "dev2",
		Protocol: cfg.Devices[0].Protocol,
		Link:     cfg.Devices[0].Link,
		Identity: cfg.Devices[0].Identity,
		Behavior: cfg.Devices[0].Behavior,
	})
	cfg.Bindings = append(cfg.Bindings, binding)

	if err := Validate(&cfg); !errors.Is(err, ErrDuplicateBindingID) {
		t.Fatalf("Validate() = %v, want %v", err, ErrDuplicateBindingID)
	}
}

func TestValidateRejectsInvalidBindingID(t *testing.T) {
	cfg := minimalConfig()
	cfg.Bindings[0].ID = "binding/1"

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidBindingID) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidBindingID)
	}
}

func TestValidateAllowsHiddenBinding(t *testing.T) {
	cfg := minimalConfig()
	cfg.Bindings[0].VisibleIn = nil

	if err := Validate(&cfg); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func TestValidateRejectsInvalidEmissionID(t *testing.T) {
	cfg := minimalConfig()
	cfg.Devices[0].Behavior.RawReplay.Emissions[0].ID = " "

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidEmissionID) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidEmissionID)
	}
}

func TestValidateRejectsRawReplayWithoutEmissions(t *testing.T) {
	cfg := minimalConfig()
	cfg.Devices[0].Behavior.RawReplay.Emissions = nil

	if err := Validate(&cfg); !errors.Is(err, ErrRawReplayEmissionRequired) {
		t.Fatalf("Validate() = %v, want %v", err, ErrRawReplayEmissionRequired)
	}
}

func TestValidateRejectsDuplicateEmissionID(t *testing.T) {
	cfg := minimalConfig()
	emission := cfg.Devices[0].Behavior.RawReplay.Emissions[0]
	cfg.Devices[0].Behavior.RawReplay.Emissions = append(cfg.Devices[0].Behavior.RawReplay.Emissions, emission)

	if err := Validate(&cfg); !errors.Is(err, ErrDuplicateEmissionID) {
		t.Fatalf("Validate() = %v, want %v", err, ErrDuplicateEmissionID)
	}
}

func TestValidateRejectsDuplicateScenarioGateway(t *testing.T) {
	cfg := minimalConfig()
	cfg.Scenarios = []ScenarioConfig{
		{
			ID:       "mvp",
			Gateways: []string{"gw1", "gw1"},
		},
	}

	if err := Validate(&cfg); !errors.Is(err, ErrDuplicateScenarioGateway) {
		t.Fatalf("Validate() = %v, want %v", err, ErrDuplicateScenarioGateway)
	}
}

func TestValidateRejectsInvalidMVPScenarioDescriptors(t *testing.T) {
	tests := []struct {
		name      string
		scenarios []ScenarioConfig
		want      error
	}{
		{
			name: "wrong scenario id",
			scenarios: []ScenarioConfig{
				{ID: "future", Gateways: []string{"gw1"}},
			},
			want: ErrOnlyMVPScenarioAccepted,
		},
		{
			name: "multiple scenarios",
			scenarios: []ScenarioConfig{
				{ID: "mvp", Gateways: []string{"gw1"}},
				{ID: "future", Gateways: []string{"gw1"}},
			},
			want: ErrOnlyMVPScenarioAccepted,
		},
		{
			name: "unknown scenario gateway",
			scenarios: []ScenarioConfig{
				{ID: "mvp", Gateways: []string{"missing"}},
			},
			want: ErrUnknownGateway,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			cfg.Scenarios = tt.scenarios
			if err := Validate(&cfg); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestValidateRejectsInvalidEmissionInterval(t *testing.T) {
	cfg := minimalConfig()
	cfg.Devices[0].Behavior.RawReplay.Emissions[0].Trigger.Interval.Duration = 0

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidEmissionInterval) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidEmissionInterval)
	}
}

func TestValidateRejectsInvalidOutputTopicRef(t *testing.T) {
	cfg := minimalConfig()
	cfg.Devices[0].Behavior.RawReplay.Emissions[0].Output.GatewayTopicRef = "unknown"

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidOutputTopicRef) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidOutputTopicRef)
	}
}

func TestValidateRejectsInvalidOutputQoS(t *testing.T) {
	tests := []struct {
		name string
		qos  int
	}{
		{name: "negative", qos: -1},
		{name: "too high", qos: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := minimalConfig()
			cfg.Devices[0].Behavior.RawReplay.Emissions[0].Output.QoS = tt.qos

			if err := Validate(&cfg); !errors.Is(err, ErrInvalidOutputQoS) {
				t.Fatalf("Validate() = %v, want %v", err, ErrInvalidOutputQoS)
			}
		})
	}
}

func TestValidateRejectsRetainedRawReplayOutput(t *testing.T) {
	cfg := minimalConfig()
	cfg.Devices[0].Behavior.RawReplay.Emissions[0].Output.Retain = true

	if err := Validate(&cfg); !errors.Is(err, ErrInvalidOutputRetain) {
		t.Fatalf("Validate() = %v, want %v", err, ErrInvalidOutputRetain)
	}
}

func TestValidateWithRootRejectsInvalidContentRefPayload(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "payloads.hex"), []byte("not-hex\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := minimalConfig()
	stream := &cfg.Devices[0].Behavior.RawReplay.Emissions[0].Stream
	stream.Content = ""
	stream.ContentRef = "payloads.hex"

	if err := ValidateWithRoot(&cfg, dir); !errors.Is(err, ErrInvalidStreamContent) {
		t.Fatalf("ValidateWithRoot() = %v, want %v", err, ErrInvalidStreamContent)
	}
}

func TestValidateWithRootAcceptsValidContentRefPayload(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "payloads.hex"), []byte("00\n01\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := minimalConfig()
	stream := &cfg.Devices[0].Behavior.RawReplay.Emissions[0].Stream
	stream.Content = ""
	stream.ContentRef = "payloads.hex"

	if err := ValidateWithRoot(&cfg, dir); err != nil {
		t.Fatalf("ValidateWithRoot() = %v, want nil", err)
	}
}

func TestValidateWithRootRejectsContentRefSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink behavior requires platform-specific privileges on Windows")
	}
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "payloads.hex")
	if err := os.WriteFile(outsideFile, []byte("00\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "payloads.hex")); err != nil {
		t.Fatal(err)
	}
	cfg := minimalConfig()
	stream := &cfg.Devices[0].Behavior.RawReplay.Emissions[0].Stream
	stream.Content = ""
	stream.ContentRef = "payloads.hex"

	if err := ValidateWithRoot(&cfg, root); !errors.Is(err, ErrInvalidStreamContentRef) {
		t.Fatalf("ValidateWithRoot() = %v, want %v", err, ErrInvalidStreamContentRef)
	}
}

func minimalConfig() Config {
	return Config{
		Version: SchemaVersion,
		Simulation: SimulationConfig{
			Seed:     42,
			TimeMode: "realtime",
		},
		MQTT: MQTTConfig{
			BrokerURL:      "tcp://localhost:1883",
			ClientIDPrefix: "diorama",
			SessionMode:    "perGatewayClient",
		},
		Gateways: []GatewayConfig{
			{
				ID:      "gw1",
				Profile: "test",
				Lifecycle: GatewayLifecycleConfig{
					InitialState: "online",
				},
				Topics: GatewayTopicsConfig{
					Modern: true,
					Legacy: false,
				},
			},
		},
		Devices: []DeviceConfig{
			{
				ID:       "dev1",
				Protocol: "meter-radio",
				Identity: DeviceIdentity{
					Manufacturer: "SIM",
					SerialNumber: "10000001",
					DeviceType:   "ReadingDevice",
					Version:      22,
				},
				Behavior: DeviceBehavior{
					Mode: "raw-replay",
					RawReplay: &RawReplayConfig{
						Emissions: []RawReplayEmission{
							{
								ID: "readings",
								Trigger: TriggerConfig{
									Interval: Duration{Duration: time.Second},
								},
								Output: OutputConfig{
									GatewayTopicRef: "meterReadingEvent",
									QoS:             0,
									Retain:          false,
								},
								Stream: StreamSpec{
									Encoding: "hex",
									Mode:     "loop",
									Content:  "00",
								},
							},
						},
					},
				},
			},
		},
		Bindings: []BindingConfig{
			{
				ID:       "binding1",
				Gateway:  "gw1",
				Device:   "dev1",
				Protocol: "meter-radio",
				Active:   true,
			},
		},
	}
}
