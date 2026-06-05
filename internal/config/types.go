package config

import (
	"encoding/json"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Version       string               `json:"version" yaml:"version"`
	Simulation    SimulationConfig     `json:"simulation" yaml:"simulation"`
	MQTT          MQTTConfig           `json:"mqtt" yaml:"mqtt"`
	Runtime       RuntimeConfig        `json:"runtime" yaml:"runtime"`
	Templates     TemplateConfig       `json:"templates,omitempty" yaml:"templates,omitempty"`
	Gateways      []GatewayConfig      `json:"gateways" yaml:"gateways"`
	Devices       []DeviceConfig       `json:"devices" yaml:"devices"`
	Bindings      []BindingConfig      `json:"bindings" yaml:"bindings"`
	FaultProfiles []FaultProfileConfig `json:"faultProfiles,omitempty" yaml:"faultProfiles,omitempty"`
	Scenarios     []ScenarioConfig     `json:"scenarios,omitempty" yaml:"scenarios,omitempty"`
}

type SimulationConfig struct {
	Seed     int64  `json:"seed" yaml:"seed"`
	TimeMode string `json:"timeMode" yaml:"timeMode"`
}

type MQTTConfig struct {
	BrokerURL      string         `json:"brokerUrl" yaml:"brokerUrl"`
	ClientIDPrefix string         `json:"clientIdPrefix" yaml:"clientIdPrefix"`
	SessionMode    string         `json:"sessionMode" yaml:"sessionMode"`
	Auth           MQTTAuthConfig `json:"auth,omitempty" yaml:"auth,omitempty"`
	TLS            MQTTTLSConfig  `json:"tls,omitempty" yaml:"tls,omitempty"`
}

type MQTTAuthConfig struct {
	Username string `json:"username,omitempty" yaml:"username,omitempty"`
	Password string `json:"password,omitempty" yaml:"password,omitempty"`
}

type MQTTTLSConfig struct {
	Enabled            bool   `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	CAFile             string `json:"caFile,omitempty" yaml:"caFile,omitempty"`
	CertFile           string `json:"certFile,omitempty" yaml:"certFile,omitempty"`
	KeyFile            string `json:"keyFile,omitempty" yaml:"keyFile,omitempty"`
	ServerName         string `json:"serverName,omitempty" yaml:"serverName,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify,omitempty" yaml:"insecureSkipVerify,omitempty"`
}

type RuntimeConfig struct {
	SQLite    SQLiteConfig    `json:"sqlite" yaml:"sqlite"`
	Mailbox   MailboxConfig   `json:"mailbox" yaml:"mailbox"`
	Lifecycle LifecycleConfig `json:"lifecycle" yaml:"lifecycle"`
	Control   ControlConfig   `json:"control" yaml:"control"`
}

type SQLiteConfig struct {
	Enabled bool   `json:"enabled" yaml:"enabled"`
	Path    string `json:"path" yaml:"path"`
}

type MailboxConfig struct {
	GatewayCapacity OptionalInt `json:"gatewayCapacity" yaml:"gatewayCapacity"`
	TellTimeout     Duration    `json:"tellTimeout" yaml:"tellTimeout"`
	OverflowPolicy  string      `json:"overflowPolicy" yaml:"overflowPolicy"`
}

type LifecycleConfig struct {
	RebootDisconnectDelay Duration `json:"rebootDisconnectDelay" yaml:"rebootDisconnectDelay"`
	RebootDuration        Duration `json:"rebootDuration" yaml:"rebootDuration"`
}

type ControlConfig struct {
	AllowOfflineReboot bool `json:"allowOfflineReboot" yaml:"allowOfflineReboot"`
}

type TemplateConfig struct {
	DeviceListResponse PayloadTemplate `json:"deviceListResponse,omitempty" yaml:"deviceListResponse,omitempty"`
}

type PayloadTemplate struct {
	Encoding string `json:"encoding" yaml:"encoding"`
	Content  string `json:"content" yaml:"content"`
}

type GatewayConfig struct {
	ID        string                 `json:"id" yaml:"id"`
	Profile   string                 `json:"profile" yaml:"profile"`
	Lifecycle GatewayLifecycleConfig `json:"lifecycle" yaml:"lifecycle"`
	Topics    GatewayTopicsConfig    `json:"topics" yaml:"topics"`
}

type GatewayLifecycleConfig struct {
	InitialState string `json:"initialState" yaml:"initialState"`
}

type GatewayTopicsConfig struct {
	Modern bool `json:"modern" yaml:"modern"`
	Legacy bool `json:"legacy" yaml:"legacy"`
}

type DeviceConfig struct {
	ID       string         `json:"id" yaml:"id"`
	Protocol string         `json:"protocol" yaml:"protocol"`
	Link     DeviceLink     `json:"link,omitempty" yaml:"link,omitempty"`
	Identity DeviceIdentity `json:"identity" yaml:"identity"`
	Behavior DeviceBehavior `json:"behavior" yaml:"behavior"`
}

type DeviceLink struct {
	Duplex         string   `json:"duplex" yaml:"duplex"`
	TurnaroundTime Duration `json:"turnaroundTime" yaml:"turnaroundTime"`
	BusyBehavior   string   `json:"busyBehavior" yaml:"busyBehavior"`
}

type DeviceIdentity struct {
	Manufacturer string `json:"manufacturer" yaml:"manufacturer"`
	SerialNumber string `json:"serialNumber" yaml:"serialNumber"`
	DeviceType   string `json:"deviceType" yaml:"deviceType"`
	Version      int    `json:"version" yaml:"version"`
}

type DeviceBehavior struct {
	Mode      string           `json:"mode" yaml:"mode"`
	RawReplay *RawReplayConfig `json:"rawReplay,omitempty" yaml:"rawReplay,omitempty"`
	Stateful  any              `json:"stateful,omitempty" yaml:"stateful,omitempty"`
}

type RawReplayConfig struct {
	Emissions []RawReplayEmission `json:"emissions" yaml:"emissions"`
}

type RawReplayEmission struct {
	ID      string        `json:"id" yaml:"id"`
	Trigger TriggerConfig `json:"trigger" yaml:"trigger"`
	Output  OutputConfig  `json:"output" yaml:"output"`
	Stream  StreamSpec    `json:"stream" yaml:"stream"`
}

type TriggerConfig struct {
	Interval Duration `json:"interval" yaml:"interval"`
}

type OutputConfig struct {
	GatewayTopicRef string `json:"gatewayTopicRef" yaml:"gatewayTopicRef"`
	QoS             int    `json:"qos" yaml:"qos"`
	Retain          bool   `json:"retain" yaml:"retain"`
}

type StreamSpec struct {
	Encoding   string `json:"encoding" yaml:"encoding"`
	Mode       string `json:"mode" yaml:"mode"`
	Content    string `json:"content,omitempty" yaml:"content,omitempty"`
	ContentRef string `json:"contentRef,omitempty" yaml:"contentRef,omitempty"`
}

type BindingConfig struct {
	ID        string   `json:"id" yaml:"id"`
	Gateway   string   `json:"gateway" yaml:"gateway"`
	Device    string   `json:"device" yaml:"device"`
	Protocol  string   `json:"protocol" yaml:"protocol"`
	Active    bool     `json:"active" yaml:"active"`
	VisibleIn []string `json:"visibleIn" yaml:"visibleIn"`
}

type FaultProfileConfig struct {
	ID      string `json:"id" yaml:"id"`
	Enabled bool   `json:"enabled" yaml:"enabled"`
}

type ScenarioConfig struct {
	ID       string   `json:"id" yaml:"id"`
	Gateways []string `json:"gateways" yaml:"gateways"`
}

type Duration struct {
	time.Duration
	Set bool
}

type OptionalInt struct {
	Value int
	Set   bool
}

func (i *OptionalInt) UnmarshalJSON(b []byte) error {
	i.Set = true
	return json.Unmarshal(b, &i.Value)
}

func (i *OptionalInt) UnmarshalYAML(value *yaml.Node) error {
	i.Set = true
	return value.Decode(&i.Value)
}

func (d *Duration) UnmarshalJSON(b []byte) error {
	d.Set = true
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		parsed, err := time.ParseDuration(s)
		if err != nil {
			return err
		}
		d.Duration = parsed
		return nil
	}
	var n int64
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	d.Duration = time.Duration(n)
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
