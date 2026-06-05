package v01

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	transportmqtt "diorama/internal/transport/mqtt"
)

type ClientFactory func(broker string, clientID string) transportmqtt.Client

type RunOptions struct {
	ClientFactory ClientFactory
	Stdout        *os.File
}

type Runner struct {
	cfg           Config
	clientFactory ClientFactory
	stdout        *os.File
}

type deviceState struct {
	cfg    DeviceConfig
	status string
	reason string
}

type runStats struct {
	telemetry        int
	commandResponses int
	faultsApplied    int
	recoveries       int
}

type transcriptEvent struct {
	Time       string         `json:"time"`
	Type       string         `json:"type"`
	Gateway    string         `json:"gateway,omitempty"`
	Address    string         `json:"address,omitempty"`
	Device     string         `json:"device,omitempty"`
	Protocol   string         `json:"protocol,omitempty"`
	Metric     string         `json:"metric,omitempty"`
	Unit       string         `json:"unit,omitempty"`
	Value      float64        `json:"value,omitempty"`
	Target     string         `json:"target,omitempty"`
	Kind       string         `json:"kind,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Topic      string         `json:"topic,omitempty"`
	Payload    map[string]any `json:"payload,omitempty"`
	CustomName string         `json:"customName,omitempty"`
}

func NewRunner(cfg Config, opts RunOptions) *Runner {
	factory := opts.ClientFactory
	if factory == nil {
		factory = func(broker string, clientID string) transportmqtt.Client {
			return transportmqtt.NewPahoClient(broker, clientID)
		}
	}
	stdout := opts.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	return &Runner{cfg: cfg, clientFactory: factory, stdout: stdout}
}

func (r *Runner) Run(ctx context.Context) error {
	if err := Validate(r.cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.cfg.Transcript.Path), 0o755); err != nil {
		return err
	}
	transcript, err := os.Create(r.cfg.Transcript.Path)
	if err != nil {
		return err
	}
	defer transcript.Close()
	encoder := json.NewEncoder(transcript)

	gateways := map[string]GatewayConfig{}
	for _, gateway := range r.cfg.Gateways {
		gateways[gateway.ID] = gateway
	}
	devices := map[string]*deviceState{}
	for _, device := range r.cfg.Devices {
		devices[device.ID] = &deviceState{cfg: device, status: "ok"}
	}
	var stats runStats

	client := r.clientFactory(r.cfg.MQTT.Broker, r.cfg.MQTT.ClientID)
	if err := client.Connect(ctx); err != nil {
		return fmt.Errorf("connect mqtt broker: %w", err)
	}
	defer client.Disconnect(context.Background())

	var mu sync.Mutex
	var commandErr error
	for _, gateway := range sortedGateways(r.cfg.Gateways) {
		if !gateway.Online {
			continue
		}
		topic := fmt.Sprintf("gateway/%s/ssapi/+/request/+", gateway.Address)
		if err := client.Subscribe(ctx, topic, 0, func(msg transportmqtt.Message) {
			mu.Lock()
			defer mu.Unlock()
			if err := r.handleCommand(ctx, client, encoder, elapsedZero(), gateways, msg); err != nil {
				commandErr = err
			}
		}); err != nil {
			return fmt.Errorf("subscribe command topics: %w", err)
		}
	}

	for _, gateway := range sortedGateways(r.cfg.Gateways) {
		if gateway.Online {
			if err := encoder.Encode(transcriptEvent{Time: "0s", Type: "gateway.online", Gateway: gateway.ID, Address: gateway.Address}); err != nil {
				return err
			}
		}
	}

	for t := time.Duration(0); t <= r.cfg.Simulation.Duration.Duration; t += r.cfg.Simulation.Tick.Duration {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, fault := range faultsAt(r.cfg.Faults, t) {
			state := devices[fault.Target]
			if state == nil {
				continue
			}
			switch fault.Kind {
			case "recover":
				state.status = "ok"
				state.reason = ""
				if err := encoder.Encode(transcriptEvent{Time: formatOffset(t), Type: "fault.recovered", Target: fault.Target, Kind: fault.Kind}); err != nil {
					return err
				}
				stats.recoveries++
			default:
				state.status = fault.Kind
				state.reason = fault.Reason
				if err := encoder.Encode(transcriptEvent{Time: formatOffset(t), Type: "fault.applied", Target: fault.Target, Kind: fault.Kind, Reason: fault.Reason}); err != nil {
					return err
				}
				stats.faultsApplied++
			}
		}
		for _, command := range commandsAt(r.cfg.Commands, t) {
			if err := r.publishCommandResponse(ctx, client, encoder, t, gateways[command.Gateway], command.Protocol, command.CustomName, command.Payload, devices); err != nil {
				return err
			}
			stats.commandResponses++
		}
		for _, state := range sortedDevices(devices) {
			gateway := gateways[state.cfg.Gateway]
			if !gateway.Online {
				continue
			}
			for _, metric := range state.cfg.Metrics {
				value := metric.Value.Start + metric.Value.Step*float64(int64(t/r.cfg.Simulation.Tick.Duration))
				payload := map[string]any{
					"simulation": r.cfg.Simulation.Name,
					"gateway":    gateway.ID,
					"device":     state.cfg.ID,
					"protocol":   state.cfg.Protocol,
					"metric":     metric.Name,
					"unit":       metric.Unit,
					"value":      value,
					"status":     state.status,
				}
				if state.reason != "" {
					payload["reason"] = state.reason
				}
				payloadBytes, err := json.Marshal(payload)
				if err != nil {
					return err
				}
				topic := fmt.Sprintf("gateway/%s/%s", gateway.Address, state.cfg.Protocol)
				if err := client.Publish(ctx, transportmqtt.Message{Topic: topic, Payload: payloadBytes}); err != nil {
					return fmt.Errorf("publish telemetry: %w", err)
				}
				if err := encoder.Encode(transcriptEvent{Time: formatOffset(t), Type: "telemetry.published", Gateway: gateway.ID, Address: gateway.Address, Device: state.cfg.ID, Protocol: state.cfg.Protocol, Metric: metric.Name, Unit: metric.Unit, Value: value, Topic: topic}); err != nil {
					return err
				}
				stats.telemetry++
			}
		}
		mu.Lock()
		err := commandErr
		mu.Unlock()
		if err != nil {
			return err
		}
	}
	fmt.Fprintf(r.stdout, "Diorama staged %q\n", r.cfg.Simulation.Name)
	fmt.Fprintf(r.stdout, "telemetry published: %d\n", stats.telemetry)
	fmt.Fprintf(r.stdout, "command responses: %d\n", stats.commandResponses)
	fmt.Fprintf(r.stdout, "faults applied: %d\n", stats.faultsApplied)
	fmt.Fprintf(r.stdout, "recoveries: %d\n", stats.recoveries)
	fmt.Fprintf(r.stdout, "transcript: %s\n", r.cfg.Transcript.Path)
	return nil
}

func (r *Runner) handleCommand(ctx context.Context, client transportmqtt.Client, encoder *json.Encoder, at time.Duration, gateways map[string]GatewayConfig, msg transportmqtt.Message) error {
	parts := strings.Split(msg.Topic, "/")
	if len(parts) != 6 || parts[0] != "gateway" || parts[2] != "ssapi" || parts[4] != "request" {
		return nil
	}
	var gateway GatewayConfig
	for _, candidate := range gateways {
		if candidate.Address == parts[1] {
			gateway = candidate
			break
		}
	}
	if gateway.ID == "" {
		return nil
	}
	var payload any
	_ = json.Unmarshal(msg.Payload, &payload)
	return r.publishCommandResponse(ctx, client, encoder, at, gateway, parts[3], parts[5], payload, nil)
}

func (r *Runner) publishCommandResponse(ctx context.Context, client transportmqtt.Client, encoder *json.Encoder, at time.Duration, gateway GatewayConfig, protocol string, customName string, payload any, devices map[string]*deviceState) error {
	if gateway.ID == "" {
		return nil
	}
	topic := fmt.Sprintf("gateway/%s/ssapi/%s/response/%s", gateway.Address, protocol, customName)
	response := map[string]any{
		"status":     "ok",
		"gateway":    gateway.ID,
		"protocol":   protocol,
		"customName": customName,
		"devices":    visibleDevices(gateway.ID, protocol, devices),
	}
	payloadBytes, err := json.Marshal(response)
	if err != nil {
		return err
	}
	if err := client.Publish(ctx, transportmqtt.Message{Topic: topic, Payload: payloadBytes}); err != nil {
		return fmt.Errorf("publish command response: %w", err)
	}
	eventPayload := map[string]any{"request": payload, "response": response}
	return encoder.Encode(transcriptEvent{Time: formatOffset(at), Type: "command.responded", Gateway: gateway.ID, Address: gateway.Address, Protocol: protocol, CustomName: customName, Topic: topic, Payload: eventPayload})
}

func visibleDevices(gatewayID string, protocol string, devices map[string]*deviceState) []string {
	if devices == nil {
		return nil
	}
	var out []string
	for _, state := range devices {
		if state.cfg.Gateway == gatewayID && state.cfg.Protocol == protocol {
			out = append(out, state.cfg.ID)
		}
	}
	sort.Strings(out)
	return out
}

func faultsAt(faults []FaultConfig, at time.Duration) []FaultConfig {
	var out []FaultConfig
	for _, fault := range faults {
		if fault.At.Duration == at {
			out = append(out, fault)
		}
	}
	return out
}

func commandsAt(commands []CommandConfig, at time.Duration) []CommandConfig {
	var out []CommandConfig
	for _, command := range commands {
		if command.At.Duration == at {
			out = append(out, command)
		}
	}
	return out
}

func sortedGateways(gateways []GatewayConfig) []GatewayConfig {
	out := append([]GatewayConfig(nil), gateways...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sortedDevices(devices map[string]*deviceState) []*deviceState {
	out := make([]*deviceState, 0, len(devices))
	for _, device := range devices {
		out = append(out, device)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].cfg.ID < out[j].cfg.ID })
	return out
}

func formatOffset(d time.Duration) string {
	return d.String()
}

func elapsedZero() time.Duration {
	return 0
}
