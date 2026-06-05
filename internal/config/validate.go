package config

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"

	"diorama/internal/configpath"
	"diorama/internal/templatefuncs"
)

const SchemaVersion = "gateway-sim.v0.7"

var (
	ErrInvalidVersion            = errors.New("invalid config version")
	ErrInvalidSimulationTimeMode = errors.New("invalid simulation time mode")
	ErrInvalidLifecycleDuration  = errors.New("invalid lifecycle duration")
	ErrInvalidSQLiteConfig       = errors.New("invalid sqlite config")
	ErrInvalidMQTTBrokerURL      = errors.New("invalid MQTT broker URL")
	ErrInvalidMQTTSessionMode    = errors.New("invalid MQTT session mode")
	ErrInvalidMQTTAuthConfig     = errors.New("invalid MQTT auth config")
	ErrInvalidMQTTTLSConfig      = errors.New("invalid MQTT TLS config")
	ErrInvalidClientIDPrefix     = errors.New("invalid MQTT client id prefix")
	ErrInvalidGatewayID          = errors.New("invalid gateway id")
	ErrInvalidGatewayProfile     = errors.New("invalid gateway profile")
	ErrInvalidGatewayLifecycle   = errors.New("invalid gateway lifecycle state")
	ErrInvalidGatewayTopics      = errors.New("invalid gateway topics")
	ErrInvalidMQTTClientIDLength = errors.New("invalid MQTT client id length")
	ErrInvalidMailboxConfig      = errors.New("invalid mailbox config")
	ErrGatewayRequired           = errors.New("at least one gateway is required")
	ErrDuplicateGatewayID        = errors.New("duplicate gateway id")
	ErrDeviceRequired            = errors.New("at least one device is required")
	ErrInvalidDeviceID           = errors.New("invalid device id")
	ErrDuplicateDeviceID         = errors.New("duplicate device id")
	ErrBindingRequired           = errors.New("at least one binding is required")
	ErrInvalidBindingID          = errors.New("invalid binding id")
	ErrDuplicateBindingID        = errors.New("duplicate binding id")
	ErrDuplicateBindingTarget    = errors.New("duplicate binding target")
	ErrUnknownGateway            = errors.New("unknown gateway")
	ErrUnknownDevice             = errors.New("unknown device")
	ErrInvalidDeviceProtocol     = errors.New("invalid device protocol")
	ErrInvalidDeviceIdentity     = errors.New("invalid device identity")
	ErrProtocolMismatch          = errors.New("binding protocol does not match device protocol")
	ErrInvalidBindingVisibility  = errors.New("invalid binding visibility")
	ErrInvalidDeviceMode         = errors.New("invalid device behavior mode")
	ErrInvalidDeviceDuplex       = errors.New("invalid device link duplex")
	ErrInvalidLinkBusyBehavior   = errors.New("invalid device link busy behavior")
	ErrInvalidLinkTurnaroundTime = errors.New("invalid device link turnaround time")
	ErrStatefulDeferredInMVP     = errors.New("stateful devices are deferred in MVP")
	ErrRawReplayRequired         = errors.New("raw-replay mode requires rawReplay")
	ErrMixedDeviceModes          = errors.New("device mixes raw-replay and stateful behavior")
	ErrRawReplayEmissionRequired = errors.New("raw-replay mode requires at least one emission")
	ErrInvalidEmissionID         = errors.New("invalid raw-replay emission id")
	ErrDuplicateEmissionID       = errors.New("duplicate raw-replay emission id")
	ErrInvalidEmissionInterval   = errors.New("invalid raw-replay emission interval")
	ErrInvalidOutputTopicRef     = errors.New("invalid output topic ref")
	ErrInvalidOutputQoS          = errors.New("invalid output qos")
	ErrInvalidOutputRetain       = errors.New("invalid output retain")
	ErrFaultsDeferredInMVP       = errors.New("non-noop fault profiles are deferred in MVP")
	ErrOnlyMVPScenarioAccepted   = errors.New("only the MVP scenario is accepted")
	ErrDuplicateScenarioGateway  = errors.New("duplicate scenario gateway")
	ErrInvalidStreamSource       = errors.New("stream must define exactly one of content or contentRef")
	ErrInvalidStreamContentRef   = errors.New("invalid stream contentRef")
	ErrEmptyStream               = errors.New("stream contains no payload entries")
	ErrInvalidStreamContent      = errors.New("invalid stream content")
	ErrInvalidStreamEncoding     = errors.New("invalid stream encoding")
	ErrInvalidStreamMode         = errors.New("invalid stream mode")
	ErrInvalidTemplateEncoding   = errors.New("invalid template encoding")
	ErrInvalidTemplateContent    = errors.New("invalid template content")
)

var clientIDPartPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func Validate(cfg *Config) error {
	if cfg.Version != SchemaVersion {
		return ErrInvalidVersion
	}
	if cfg.Simulation.TimeMode != "realtime" {
		return ErrInvalidSimulationTimeMode
	}
	if err := validateRuntimeDefaultsAndDurations(&cfg.Runtime); err != nil {
		return err
	}
	if err := validateMQTTClientIDInputs(cfg.MQTT, cfg.Gateways); err != nil {
		return err
	}
	if err := validateMVPFaultProfiles(cfg.FaultProfiles); err != nil {
		return err
	}
	if err := validateMVPScenarios(cfg.Scenarios, cfg.Gateways); err != nil {
		return err
	}
	if err := validateTemplateDefaults(&cfg.Templates); err != nil {
		return err
	}

	gateways, err := indexGateways(cfg.Gateways)
	if err != nil {
		return err
	}
	devices, err := indexDevices(cfg.Devices)
	if err != nil {
		return err
	}
	if err := validateBindingUniqueness(cfg.Bindings); err != nil {
		return err
	}

	for i := range cfg.Devices {
		d := &cfg.Devices[i]
		if d.Protocol != "meter-radio" {
			return fmt.Errorf("%w: %s", ErrInvalidDeviceProtocol, d.Protocol)
		}
		if err := validateDeviceIdentity(d.Identity); err != nil {
			return err
		}
		if err := validateDeviceLink(&d.Link); err != nil {
			return err
		}
		switch d.Behavior.Mode {
		case "raw-replay":
			if d.Behavior.RawReplay == nil {
				return ErrRawReplayRequired
			}
			if d.Behavior.Stateful != nil {
				return ErrMixedDeviceModes
			}
			if err := validateRawReplay(*d.Behavior.RawReplay); err != nil {
				return err
			}
		case "stateful":
			return ErrStatefulDeferredInMVP
		default:
			return ErrInvalidDeviceMode
		}
	}

	for _, b := range cfg.Bindings {
		if _, ok := gateways[b.Gateway]; !ok {
			return fmt.Errorf("%w: %s", ErrUnknownGateway, b.Gateway)
		}
		d, ok := devices[b.Device]
		if !ok {
			return fmt.Errorf("%w: %s", ErrUnknownDevice, b.Device)
		}
		if b.Protocol != d.Protocol {
			return ErrProtocolMismatch
		}
		if err := validateBindingVisibility(b.VisibleIn); err != nil {
			return err
		}
	}
	return nil
}

func ValidateWithRoot(cfg *Config, configRoot string) error {
	if err := Validate(cfg); err != nil {
		return err
	}
	if err := validateStreamContentRefs(*cfg, configRoot); err != nil {
		return err
	}
	return validateMQTTTLSFiles(cfg.MQTT.TLS, configRoot)
}

func validateStreamContentRefs(cfg Config, configRoot string) error {
	for _, d := range cfg.Devices {
		if d.Behavior.RawReplay == nil {
			continue
		}
		for _, emission := range d.Behavior.RawReplay.Emissions {
			stream := emission.Stream
			if strings.TrimSpace(stream.ContentRef) == "" {
				continue
			}
			path, err := configpath.ResolveContentRef(configRoot, stream.ContentRef)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidStreamContentRef, err)
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidStreamContentRef, err)
			}
			if err := validateInlineStreamContent(stream.Encoding, string(content)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateDeviceIdentity(identity DeviceIdentity) error {
	if strings.TrimSpace(identity.Manufacturer) == "" {
		return fmt.Errorf("%w: manufacturer", ErrInvalidDeviceIdentity)
	}
	if strings.TrimSpace(identity.SerialNumber) == "" {
		return fmt.Errorf("%w: serialNumber", ErrInvalidDeviceIdentity)
	}
	if strings.TrimSpace(identity.DeviceType) == "" {
		return fmt.Errorf("%w: deviceType", ErrInvalidDeviceIdentity)
	}
	if identity.Version <= 0 {
		return fmt.Errorf("%w: version", ErrInvalidDeviceIdentity)
	}
	return nil
}

func validateBindingVisibility(values []string) error {
	for _, v := range values {
		if v != "device-list" && v != "backup/devices" {
			return fmt.Errorf("%w: %s", ErrInvalidBindingVisibility, v)
		}
	}
	return nil
}

func validateTemplateDefaults(templates *TemplateConfig) error {
	if templates.DeviceListResponse.Encoding == "" {
		templates.DeviceListResponse.Encoding = "json"
	}
	if strings.TrimSpace(templates.DeviceListResponse.Content) == "" {
		templates.DeviceListResponse.Content = `{"operation":"list","resource":"devices","status":"ok","items":[{{- range $i, $d := .Devices -}}{{- if $i }},{{ end -}}{"manufacturer":{{ json $d.Manufacturer }},"serialNumber":{{ json $d.SerialNumber }},"deviceType":{{ json $d.DeviceType }},"version":{{ $d.Version }}}{{- end -}}]}`
	}
	if templates.DeviceListResponse.Encoding != "json" && templates.DeviceListResponse.Encoding != "text" {
		return ErrInvalidTemplateEncoding
	}
	if strings.TrimSpace(templates.DeviceListResponse.Content) == "" {
		return ErrInvalidTemplateContent
	}
	tpl, err := template.New("deviceListResponse").Funcs(templatefuncs.FuncMap()).Parse(templates.DeviceListResponse.Content)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidTemplateContent, err)
	}
	if templates.DeviceListResponse.Encoding == "json" {
		return validateJSONTemplateRender(tpl)
	}
	return nil
}

func validateJSONTemplateRender(tpl *template.Template) error {
	for _, data := range []map[string]any{
		{
			"GatewayID": "gateway",
			"RequestID": "request",
			"Devices":   []map[string]any{},
		},
		{
			"GatewayID": "gateway",
			"RequestID": "request",
			"Devices": []map[string]any{
				{
					"Manufacturer": `SI"M`,
					"SerialNumber": `1000\0001`,
					"DeviceType":   `Reading"Device`,
					"Version":      1,
				},
			},
		},
	} {
		var rendered bytes.Buffer
		if err := tpl.Execute(&rendered, data); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidTemplateContent, err)
		}
		if !json.Valid(rendered.Bytes()) {
			return ErrInvalidTemplateContent
		}
	}
	return nil
}

func validateRuntimeDefaultsAndDurations(runtime *RuntimeConfig) error {
	if runtime.SQLite.Enabled && strings.TrimSpace(runtime.SQLite.Path) == "" {
		return ErrInvalidSQLiteConfig
	}
	if durationOmitted(runtime.Lifecycle.RebootDisconnectDelay) {
		runtime.Lifecycle.RebootDisconnectDelay.Duration = time.Second
	}
	if durationOmitted(runtime.Lifecycle.RebootDuration) {
		runtime.Lifecycle.RebootDuration.Duration = 10 * time.Second
	}
	if runtime.Lifecycle.RebootDisconnectDelay.Duration <= 0 || runtime.Lifecycle.RebootDuration.Duration <= 0 {
		return ErrInvalidLifecycleDuration
	}
	if intOmitted(runtime.Mailbox.GatewayCapacity) {
		runtime.Mailbox.GatewayCapacity.Value = 1024
	}
	if durationOmitted(runtime.Mailbox.TellTimeout) {
		runtime.Mailbox.TellTimeout.Duration = 5 * time.Second
	}
	if runtime.Mailbox.OverflowPolicy == "" {
		runtime.Mailbox.OverflowPolicy = "traceAndDrop"
	}
	if runtime.Mailbox.GatewayCapacity.Value < 0 || runtime.Mailbox.TellTimeout.Duration < 0 || runtime.Mailbox.OverflowPolicy != "traceAndDrop" {
		return ErrInvalidMailboxConfig
	}
	return nil
}

func intOmitted(value OptionalInt) bool {
	return !value.Set && value.Value == 0
}

func durationOmitted(value Duration) bool {
	return !value.Set && value.Duration == 0
}

func validateMQTTClientIDInputs(mqtt MQTTConfig, gateways []GatewayConfig) error {
	if err := validateMQTTBrokerURL(mqtt.BrokerURL); err != nil {
		return err
	}
	if err := validateMQTTAuth(mqtt.Auth); err != nil {
		return err
	}
	if err := validateMQTTTLS(mqtt); err != nil {
		return err
	}
	if mqtt.SessionMode != "perGatewayClient" {
		return ErrInvalidMQTTSessionMode
	}
	if !validMQTTClientIDPart(mqtt.ClientIDPrefix) {
		return ErrInvalidClientIDPrefix
	}
	defaultGatewayLifecycle(gateways)
	for _, gw := range gateways {
		if !validMQTTClientIDPart(gw.ID) {
			return ErrInvalidGatewayID
		}
		if strings.TrimSpace(gw.Profile) == "" {
			return fmt.Errorf("%w: %s", ErrInvalidGatewayProfile, gw.ID)
		}
		if !validGatewayLifecycleState(gw.Lifecycle.InitialState) {
			return fmt.Errorf("%w: %s", ErrInvalidGatewayLifecycle, gw.Lifecycle.InitialState)
		}
		if !gw.Topics.Modern || gw.Topics.Legacy {
			return fmt.Errorf("%w: gateway %s requires modern=true and legacy=false", ErrInvalidGatewayTopics, gw.ID)
		}
		clientID := mqtt.ClientIDPrefix + "-" + gw.ID
		if len([]byte(clientID)) == 0 || len([]byte(clientID)) > 128 {
			return ErrInvalidMQTTClientIDLength
		}
	}
	return nil
}

func defaultGatewayLifecycle(gateways []GatewayConfig) {
	for i := range gateways {
		if gateways[i].Lifecycle.InitialState == "" {
			gateways[i].Lifecycle.InitialState = "online"
		}
	}
}

func validateMQTTBrokerURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMQTTBrokerURL, err)
	}
	if !isSupportedMQTTBrokerScheme(parsed.Scheme) || parsed.Host == "" {
		return fmt.Errorf("%w: %s", ErrInvalidMQTTBrokerURL, raw)
	}
	return nil
}

func isSupportedMQTTBrokerScheme(scheme string) bool {
	switch scheme {
	case "tcp", "ssl", "tls", "tcps":
		return true
	default:
		return false
	}
}

func isTLSMQTTBrokerScheme(scheme string) bool {
	return scheme == "ssl" || scheme == "tls" || scheme == "tcps"
}

func validateMQTTAuth(auth MQTTAuthConfig) error {
	if strings.TrimSpace(auth.Username) == "" && auth.Password != "" {
		return ErrInvalidMQTTAuthConfig
	}
	return nil
}

func validateMQTTTLS(mqtt MQTTConfig) error {
	if (mqtt.TLS.CertFile == "") != (mqtt.TLS.KeyFile == "") {
		return ErrInvalidMQTTTLSConfig
	}
	parsed, err := url.Parse(mqtt.BrokerURL)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMQTTBrokerURL, err)
	}
	hasTLSConfig := mqtt.TLS.CAFile != "" ||
		mqtt.TLS.CertFile != "" ||
		mqtt.TLS.KeyFile != "" ||
		mqtt.TLS.ServerName != "" ||
		mqtt.TLS.InsecureSkipVerify
	if (mqtt.TLS.Enabled || hasTLSConfig) && !isTLSMQTTBrokerScheme(parsed.Scheme) {
		return ErrInvalidMQTTTLSConfig
	}
	return nil
}

func validateMQTTTLSFiles(tls MQTTTLSConfig, configRoot string) error {
	for _, path := range []string{tls.CAFile, tls.CertFile, tls.KeyFile} {
		if strings.TrimSpace(path) == "" {
			continue
		}
		if _, err := os.Stat(ResolveMQTTTLSFile(configRoot, path)); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidMQTTTLSConfig, err)
		}
	}
	return nil
}

func ResolveMQTTTLSFile(configRoot string, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(configRoot, path)
}

func validMQTTClientIDPart(v string) bool {
	return clientIDPartPattern.MatchString(v)
}

func validGatewayLifecycleState(v string) bool {
	switch v {
	case "", "online", "offline", "rebooting", "removed":
		return true
	default:
		return false
	}
}

func validateMVPFaultProfiles(profiles []FaultProfileConfig) error {
	for _, p := range profiles {
		if p.ID != "none" || p.Enabled {
			return ErrFaultsDeferredInMVP
		}
	}
	return nil
}

func validateMVPScenarios(scenarios []ScenarioConfig, gateways []GatewayConfig) error {
	if len(scenarios) == 0 {
		return nil
	}
	if len(scenarios) != 1 || scenarios[0].ID != "mvp" {
		return ErrOnlyMVPScenarioAccepted
	}
	known := map[string]struct{}{}
	for _, gw := range gateways {
		known[gw.ID] = struct{}{}
	}
	seenScenarioGateway := map[string]struct{}{}
	for _, id := range scenarios[0].Gateways {
		if _, ok := known[id]; !ok {
			return fmt.Errorf("%w: %s", ErrUnknownGateway, id)
		}
		if _, ok := seenScenarioGateway[id]; ok {
			return fmt.Errorf("%w: %s", ErrDuplicateScenarioGateway, id)
		}
		seenScenarioGateway[id] = struct{}{}
	}
	return nil
}

func validateRawReplay(rr RawReplayConfig) error {
	if len(rr.Emissions) == 0 {
		return ErrRawReplayEmissionRequired
	}
	seen := map[string]struct{}{}
	for _, e := range rr.Emissions {
		if strings.TrimSpace(e.ID) == "" {
			return ErrInvalidEmissionID
		}
		if _, ok := seen[e.ID]; ok {
			return fmt.Errorf("%w: %s", ErrDuplicateEmissionID, e.ID)
		}
		seen[e.ID] = struct{}{}
		if e.Trigger.Interval.Duration <= 0 {
			return fmt.Errorf("%w: %s", ErrInvalidEmissionInterval, e.ID)
		}
		if err := validateOutput(e.Output); err != nil {
			return err
		}
		if err := validateStream(e.Stream); err != nil {
			return err
		}
	}
	return nil
}

func validateOutput(output OutputConfig) error {
	if output.GatewayTopicRef != "meterReadingEvent" {
		return fmt.Errorf("%w: %s", ErrInvalidOutputTopicRef, output.GatewayTopicRef)
	}
	if output.QoS < 0 || output.QoS > 2 {
		return fmt.Errorf("%w: %d", ErrInvalidOutputQoS, output.QoS)
	}
	if output.Retain {
		return ErrInvalidOutputRetain
	}
	return nil
}

func validateDeviceLink(link *DeviceLink) error {
	if link.Duplex == "" {
		link.Duplex = "full"
	}
	if link.BusyBehavior == "" {
		link.BusyBehavior = "traceAndDrop"
	}
	if link.Duplex != "full" && link.Duplex != "half" {
		return ErrInvalidDeviceDuplex
	}
	if link.BusyBehavior != "traceAndDrop" {
		return ErrInvalidLinkBusyBehavior
	}
	if link.TurnaroundTime.Duration < 0 {
		return ErrInvalidLinkTurnaroundTime
	}
	return nil
}

func validateStream(s StreamSpec) error {
	hasContent := s.Content != ""
	hasRef := strings.TrimSpace(s.ContentRef) != ""
	if hasContent == hasRef {
		return ErrInvalidStreamSource
	}
	if !isSupportedEncoding(s.Encoding) {
		return ErrInvalidStreamEncoding
	}
	if !isSupportedModeMVP(s.Mode) {
		return ErrInvalidStreamMode
	}
	if hasContent {
		return validateInlineStreamContent(s.Encoding, s.Content)
	}
	if _, ok := configpath.CleanRelativeContentRef(s.ContentRef); !ok {
		return ErrInvalidStreamContentRef
	}
	return nil
}

func validateInlineStreamContent(encoding string, content string) error {
	lines := strings.Split(content, "\n")
	entries := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		entries++
		switch encoding {
		case "hex":
			if _, err := hex.DecodeString(strings.Join(strings.Fields(line), "")); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalidStreamContent, err)
			}
		case "jsonl":
			if !json.Valid([]byte(line)) {
				return ErrInvalidStreamContent
			}
		case "text":
		default:
			return ErrInvalidStreamEncoding
		}
	}
	if entries == 0 {
		return ErrEmptyStream
	}
	return nil
}

func isSupportedEncoding(enc string) bool {
	return enc == "hex" || enc == "jsonl" || enc == "text"
}

func isSupportedModeMVP(mode string) bool {
	return mode == "loop" || mode == "once" || mode == "last"
}

func indexGateways(gateways []GatewayConfig) (map[string]GatewayConfig, error) {
	if len(gateways) == 0 {
		return nil, ErrGatewayRequired
	}
	out := map[string]GatewayConfig{}
	for _, gw := range gateways {
		if _, ok := out[gw.ID]; ok {
			return nil, ErrDuplicateGatewayID
		}
		out[gw.ID] = gw
	}
	return out, nil
}

func indexDevices(devices []DeviceConfig) (map[string]DeviceConfig, error) {
	if len(devices) == 0 {
		return nil, ErrDeviceRequired
	}
	out := map[string]DeviceConfig{}
	for _, d := range devices {
		if !validMQTTClientIDPart(d.ID) {
			return nil, fmt.Errorf("%w: %s", ErrInvalidDeviceID, d.ID)
		}
		if _, ok := out[d.ID]; ok {
			return nil, ErrDuplicateDeviceID
		}
		out[d.ID] = d
	}
	return out, nil
}

func validateBindingUniqueness(bindings []BindingConfig) error {
	if len(bindings) == 0 {
		return ErrBindingRequired
	}
	seen := map[string]struct{}{}
	targets := map[string]struct{}{}
	for _, b := range bindings {
		if !validMQTTClientIDPart(b.ID) {
			return ErrInvalidBindingID
		}
		if _, ok := seen[b.ID]; ok {
			return ErrDuplicateBindingID
		}
		seen[b.ID] = struct{}{}
		target := b.Gateway + "\x00" + b.Device
		if _, ok := targets[target]; ok {
			return fmt.Errorf("%w: %s/%s", ErrDuplicateBindingTarget, b.Gateway, b.Device)
		}
		targets[target] = struct{}{}
	}
	return nil
}
