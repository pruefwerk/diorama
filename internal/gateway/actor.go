package gateway

import (
	"context"
	"errors"
	"sync"
	"time"

	"diorama/internal/config"
	"diorama/internal/core"
	"diorama/internal/device"
	"diorama/internal/topicprofile"
	"diorama/internal/topology"
	"diorama/internal/trace"
)

type Publisher interface {
	Publish(ctx context.Context, gatewayID string, publish core.MQTTPublish) error
	Connect(ctx context.Context, gatewayID string) error
	Disconnect(ctx context.Context, gatewayID string) error
	RecordState(ctx context.Context, gatewayID string, state State) error
}

type Actor struct {
	id         string
	startOnce  sync.Once
	stateMu    sync.RWMutex
	state      State
	generation uint64
	inbox      chan core.Event
	cfg        config.Config
	gatewayCfg config.GatewayConfig
	topology   *topology.Registry
	devices    map[string]*device.DeviceActor
	publisher  Publisher
	trace      *trace.Journal
}

func NewActor(cfg config.Config, gatewayCfg config.GatewayConfig, topo *topology.Registry, devices map[string]*device.DeviceActor, publisher Publisher, journal *trace.Journal) *Actor {
	capacity := cfg.Runtime.Mailbox.GatewayCapacity.Value
	initial := lifecycleState(gatewayCfg.Lifecycle.InitialState)
	return &Actor{
		id:         gatewayCfg.ID,
		state:      State{Lifecycle: initial},
		inbox:      make(chan core.Event, capacity),
		cfg:        cfg,
		gatewayCfg: gatewayCfg,
		topology:   topo,
		devices:    devices,
		publisher:  publisher,
		trace:      journal,
	}
}

func (g *Actor) ID() string { return g.id }

func (g *Actor) State() State {
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	return g.state
}

func (g *Actor) ResetToConfig() {
	g.stateMu.Lock()
	defer g.stateMu.Unlock()
	g.generation++
	initial := lifecycleState(g.gatewayCfg.Lifecycle.InitialState)
	g.state = State{Lifecycle: initial}
}

func (g *Actor) SetMQTTConnected(connected bool) State {
	return g.setMQTTConnected(connected)
}

func (g *Actor) setMQTTConnected(connected bool) State {
	g.stateMu.Lock()
	defer g.stateMu.Unlock()
	g.state.MQTTConnected = connected
	return g.state
}

func (g *Actor) setLifecycle(next core.LifecycleState) State {
	g.stateMu.Lock()
	defer g.stateMu.Unlock()
	g.state.Lifecycle = next
	if next != core.LifecycleOnline {
		g.state.MQTTConnected = false
	}
	return g.state
}

func (g *Actor) Start(ctx context.Context) error {
	g.startOnce.Do(func() {
		go g.loop(ctx)
	})
	return nil
}

func (g *Actor) Tell(ctx context.Context, event core.Event) error {
	timeout := g.cfg.Runtime.Mailbox.TellTimeout.Duration
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case g.inbox <- event:
		return nil
	case <-timer.C:
		g.trace.RecordMailboxFull(g.id, event)
		return core.ErrMailboxFull
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *Actor) loop(ctx context.Context) {
	for {
		select {
		case event := <-g.inbox:
			if event.Generation != 0 && event.Generation != g.currentGeneration() {
				g.trace.RecordIgnored(event, "stale_generation")
				completeEvent(event, nil)
				continue
			}
			actions, err := g.handle(ctx, event)
			if err != nil {
				g.trace.RecordIgnored(event, err.Error())
				completeEvent(event, err)
				continue
			}
			completeEvent(event, g.execute(ctx, actions))
		case <-ctx.Done():
			return
		}
	}
}

func (g *Actor) handle(ctx context.Context, event core.Event) ([]core.Action, error) {
	switch event.Kind {
	case core.EventMQTTMessageReceived:
		return g.handleMQTT(ctx, event)
	case core.EventDeviceEmissionDue:
		return g.handleDeviceEmissionDue(ctx, event)
	case core.EventGatewayOffline, core.EventGatewayOnline, core.EventGatewayReboot, core.EventGatewayRemove:
		return g.handleLifecycleEvent(event)
	default:
		return nil, nil
	}
}

func (g *Actor) handleMQTT(ctx context.Context, event core.Event) ([]core.Action, error) {
	if event.MQTT == nil {
		g.trace.RecordIgnored(event, "mqtt_missing_metadata")
		return nil, nil
	}
	if !g.isOnlineAndConnected() {
		g.trace.RecordIgnored(event, "mqtt_undelivered_offline")
		return nil, nil
	}
	if !topicprofile.TargetsGateway(event.MQTT.Topic, g.id) {
		g.trace.RecordIgnored(event, "mqtt_topic_gateway_mismatch")
		return nil, nil
	}
	if m := MatchDeviceListRequest(event.MQTT.Topic); m != nil {
		g.trace.RecordMatchedMQTT(event)
		return g.handleDeviceListRequest(ctx, event, m.RequestID)
	}
	if m := MatchCommand(event.MQTT.Topic); m != nil {
		g.trace.RecordMatchedMQTT(event)
		return g.handleCommand(ctx, event, m.Command)
	}
	g.trace.RecordIgnored(event, "mqtt_inbound_unmatched")
	return nil, nil
}

func (g *Actor) handleDeviceEmissionDue(ctx context.Context, event core.Event) ([]core.Action, error) {
	if !g.isOnlineAndConnected() {
		g.trace.RecordIgnored(event, "gateway_not_mqtt_connected_emission_suppressed")
		return nil, nil
	}
	dev := g.devices[event.DeviceID]
	if dev == nil {
		return nil, core.ErrUnknownDevice
	}
	binding, ok := g.topology.BindingFor(g.id, event.DeviceID)
	if !ok || !binding.Active {
		return nil, core.ErrDeviceNotBound
	}
	out, err := dev.Emit(ctx, event.Meta["emissionId"])
	if errors.Is(err, device.ErrHalfDuplexBusy) {
		g.trace.RecordIgnored(event, "half_duplex_busy")
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return []core.Action{publishAction(g.id, core.MQTTPublish{Topic: topicprofile.MeterReadingEvent(g.id), Payload: out.Payload, QoS: byte(out.Output.QoS), Retain: out.Output.Retain})}, nil
}

func (g *Actor) handleLifecycleEvent(event core.Event) ([]core.Action, error) {
	state := g.State()
	switch event.Kind {
	case core.EventGatewayOffline:
		if state.Lifecycle == core.LifecycleRemoved {
			return []core.Action{traceAction("gateway_removed")}, nil
		}
		if state.Lifecycle == core.LifecycleOffline {
			return []core.Action{traceAction("idempotent_noop")}, nil
		}
		if event.Generation == 0 {
			g.nextGeneration()
		}
		return []core.Action{mqttDisconnectAction(g.id), lifecycleSetAction(core.LifecycleOffline)}, nil
	case core.EventGatewayOnline:
		if state.Lifecycle == core.LifecycleRemoved {
			return []core.Action{traceAction("gateway_removed")}, nil
		}
		if state.Lifecycle == core.LifecycleOnline && state.MQTTConnected {
			return []core.Action{traceAction("idempotent_noop")}, nil
		}
		if event.Generation == 0 {
			g.nextGeneration()
		}
		if state.Lifecycle == core.LifecycleOnline {
			return []core.Action{mqttConnectAction(g.id), startEmittersAction(g.id)}, nil
		}
		return []core.Action{lifecycleSetAction(core.LifecycleOnline), mqttConnectAction(g.id), startEmittersAction(g.id)}, nil
	case core.EventGatewayReboot:
		if state.Lifecycle == core.LifecycleRemoved {
			return []core.Action{traceAction("gateway_removed")}, nil
		}
		if event.Reboot == nil {
			return []core.Action{traceAction("control_reboot_rejected_missing_reboot_request")}, nil
		}
		return g.acceptControlReboot(*event.Reboot), nil
	case core.EventGatewayRemove:
		if state.Lifecycle == core.LifecycleRemoved {
			return []core.Action{traceAction("idempotent_noop")}, nil
		}
		g.nextGeneration()
		return []core.Action{stopEmittersAction(g.id), mqttDisconnectAction(g.id), lifecycleSetAction(core.LifecycleRemoved)}, nil
	default:
		return nil, core.ErrUnsupportedLifecycle
	}
}

func (g *Actor) buildLifecycleRebootActions() []core.Action {
	gen := g.nextGeneration()
	offlineAt := g.cfg.Runtime.Lifecycle.RebootDisconnectDelay.Duration
	onlineAt := g.cfg.Runtime.Lifecycle.RebootDisconnectDelay.Duration + g.cfg.Runtime.Lifecycle.RebootDuration.Duration
	return []core.Action{
		stopEmittersAction(g.id),
		mqttDisconnectAction(g.id),
		lifecycleSetAction(core.LifecycleRebooting),
		scheduleAction(offlineAt, core.Event{Kind: core.EventGatewayOffline, GatewayID: g.id, Generation: gen}),
		scheduleAction(onlineAt, core.Event{Kind: core.EventGatewayOnline, GatewayID: g.id, Generation: gen}),
	}
}

func (g *Actor) currentGeneration() uint64 {
	g.stateMu.RLock()
	defer g.stateMu.RUnlock()
	return g.generation
}

func (g *Actor) nextGeneration() uint64 {
	g.stateMu.Lock()
	defer g.stateMu.Unlock()
	g.generation++
	return g.generation
}

func (g *Actor) isOnlineAndConnected() bool {
	state := g.State()
	return state.Lifecycle == core.LifecycleOnline && state.MQTTConnected
}

func (g *Actor) execute(ctx context.Context, actions []core.Action) error {
	for _, action := range actions {
		if err := g.executeOne(ctx, action); err != nil {
			g.trace.RecordActionError(g.id, action, err)
			return err
		}
	}
	return nil
}

func (g *Actor) executeOne(ctx context.Context, action core.Action) error {
	switch action.Kind {
	case core.ActionMQTTPublish:
		if g.publisher == nil {
			return nil
		}
		publish := action.Payload.(core.MQTTPublish)
		if err := g.publisher.Publish(ctx, action.GatewayID, publish); err != nil {
			return err
		}
		g.trace.RecordMQTTOutput(action.GatewayID, publish)
	case core.ActionLifecycleSet:
		next := action.Payload.(core.LifecycleState)
		state := g.setLifecycle(next)
		g.trace.RecordLifecycleChanged(g.id, state.Lifecycle)
		if g.publisher != nil {
			if err := g.publisher.RecordState(ctx, g.id, state); err != nil {
				return err
			}
		}
	case core.ActionMQTTDisconnect:
		if g.publisher != nil {
			if err := g.publisher.Disconnect(ctx, action.GatewayID); err != nil {
				return err
			}
		}
		state := g.setMQTTConnected(false)
		if g.publisher != nil {
			if err := g.publisher.RecordState(ctx, g.id, state); err != nil {
				return err
			}
		}
	case core.ActionMQTTConnect:
		if g.publisher != nil {
			if err := g.publisher.Connect(ctx, action.GatewayID); err != nil {
				return err
			}
		}
		state := g.setMQTTConnected(true)
		if g.publisher != nil {
			if err := g.publisher.RecordState(ctx, g.id, state); err != nil {
				return err
			}
		}
	case core.ActionSchedule:
		s := action.Payload.(core.Schedule)
		go func() {
			timer := time.NewTimer(s.Delay)
			defer timer.Stop()
			select {
			case <-timer.C:
				_ = g.Tell(ctx, s.Event)
			case <-ctx.Done():
			}
		}()
	case core.ActionTrace:
		g.trace.RecordRuntime(action.Meta["reason"])
	}
	return nil
}

func publishAction(gatewayID string, publish core.MQTTPublish) core.Action {
	return core.Action{Kind: core.ActionMQTTPublish, GatewayID: gatewayID, Payload: publish}
}

func lifecycleSetAction(state core.LifecycleState) core.Action {
	return core.Action{Kind: core.ActionLifecycleSet, Payload: state}
}

func mqttDisconnectAction(gatewayID string) core.Action {
	return core.Action{Kind: core.ActionMQTTDisconnect, GatewayID: gatewayID}
}

func mqttConnectAction(gatewayID string) core.Action {
	return core.Action{Kind: core.ActionMQTTConnect, GatewayID: gatewayID}
}

func startEmittersAction(gatewayID string) core.Action {
	return core.Action{Kind: core.ActionStartEmitters, GatewayID: gatewayID}
}

func stopEmittersAction(gatewayID string) core.Action {
	return core.Action{Kind: core.ActionStopEmitters, GatewayID: gatewayID}
}

func scheduleAction(delay time.Duration, event core.Event) core.Action {
	return core.Action{Kind: core.ActionSchedule, Payload: core.Schedule{Delay: delay, Event: event}}
}

func traceAction(reason string) core.Action {
	return core.Action{Kind: core.ActionTrace, Meta: map[string]string{"reason": reason}}
}

func completeEvent(event core.Event, err error) {
	if event.Result == nil {
		return
	}
	select {
	case event.Result <- core.EventResult{Err: err}:
	default:
	}
}
