package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"diorama/internal/config"
	"diorama/internal/core"
	"diorama/internal/device"
	"diorama/internal/gateway"
	storesqlite "diorama/internal/store/sqlite"
	"diorama/internal/topology"
	"diorama/internal/trace"
	transportmqtt "diorama/internal/transport/mqtt"
)

type Runtime struct {
	ctx              context.Context
	cancel           context.CancelFunc
	done             chan struct{}
	once             sync.Once
	cfg              config.Config
	trace            *trace.Journal
	assertions       *assertionJournal
	mqtt             *transportmqtt.Adapter
	store            *storesqlite.DB
	storeConfigured  bool
	storeReady       bool
	storeErr         error
	opMu             sync.Mutex
	startMu          sync.RWMutex
	started          bool
	startErr         error
	schedulerMu      sync.RWMutex
	schedulerStarted bool
	gateways         map[string]*gateway.Actor
	devices          map[string]*device.DeviceActor
}

type MQTTClientFactory func(gatewayID string, clientID string, brokerURL string) transportmqtt.Client

type BuildOption func(*buildOptions)

type buildOptions struct {
	mqttClientFactory MQTTClientFactory
	sqlitePath        string
	sqliteEnabled     bool
}

type InventoryGateway struct {
	GatewayID        string
	Identifier       string
	Lifecycle        string
	ConnectedDevices int
	DeviceGroups     []InventoryDeviceGroup
}

type InventoryDeviceGroup struct {
	Protocol string `json:"protocol"`
	Mode     string `json:"mode"`
	Duplex   string `json:"duplex"`
	Count    int    `json:"count"`
}

type GatewaySnapshot struct {
	GatewayID        string                 `json:"gatewayId"`
	Identifier       string                 `json:"identifier"`
	Lifecycle        string                 `json:"lifecycle"`
	MQTTConnected    bool                   `json:"mqttConnected"`
	ConnectedDevices int                    `json:"connectedDevices"`
	DeviceGroups     []InventoryDeviceGroup `json:"deviceGroups"`
}

func New() *Runtime {
	ctx, cancel := context.WithCancel(context.Background())
	return &Runtime{
		ctx:        ctx,
		cancel:     cancel,
		done:       make(chan struct{}),
		trace:      trace.NewJournal(),
		assertions: newAssertionJournal(),
		mqtt:       transportmqtt.NewAdapter(),
		gateways:   map[string]*gateway.Actor{},
		devices:    map[string]*device.DeviceActor{},
	}
}

func (r *Runtime) Start(ctx context.Context) error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.startMu.Lock()
	defer r.startMu.Unlock()
	if r.started {
		return nil
	}
	select {
	case <-r.ctx.Done():
		r.started = false
		r.startErr = r.ctx.Err()
		return r.ctx.Err()
	default:
	}
	r.startErr = nil
	for _, gw := range r.gateways {
		if err := gw.Start(r.ctx); err != nil {
			r.started = false
			r.startErr = err
			return err
		}
	}
	for _, snapshot := range r.GatewaySnapshots() {
		if snapshot.Lifecycle != string(core.LifecycleOnline) {
			continue
		}
		if err := r.mqtt.Connect(ctx, snapshot.GatewayID); err != nil {
			if gw := r.gateways[snapshot.GatewayID]; gw != nil {
				gw.SetMQTTConnected(false)
			}
			r.startErr = errors.Join(r.startErr, err)
			continue
		}
		if gw := r.gateways[snapshot.GatewayID]; gw != nil {
			state := gw.SetMQTTConnected(true)
			if err := r.persistGatewayState(snapshot.GatewayID, state); err != nil {
				r.startErr = errors.Join(r.startErr, err)
				continue
			}
		}
	}
	if r.startErr != nil {
		if err := r.disconnectConnectedSessionsAfterFailedStart(); err != nil {
			r.startErr = errors.Join(r.startErr, err)
		}
		r.started = false
		return r.startErr
	}
	r.startEmissionScheduler(r.ctx)
	r.started = true
	r.startErr = nil
	go func() {
		select {
		case <-ctx.Done():
			r.Stop()
		case <-r.ctx.Done():
		}
	}()
	return nil
}

func (r *Runtime) disconnectConnectedSessionsAfterFailedStart() error {
	var errs []error
	for gatewayID, session := range r.mqtt.SessionSnapshots() {
		if !session.Connected {
			continue
		}
		if err := r.mqtt.Disconnect(context.Background(), gatewayID); err != nil {
			errs = append(errs, err)
		}
		if gw := r.gateways[gatewayID]; gw != nil {
			state := gw.SetMQTTConnected(false)
			if err := r.persistGatewayState(gatewayID, state); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (r *Runtime) Stop() {
	r.once.Do(func() {
		r.opMu.Lock()
		defer r.opMu.Unlock()
		r.cancel()
		r.startMu.Lock()
		r.started = false
		r.startErr = nil
		r.startMu.Unlock()
		r.schedulerMu.Lock()
		r.schedulerStarted = false
		r.schedulerMu.Unlock()
		if err := r.mqtt.DisconnectAll(context.Background()); err != nil {
			r.recordRuntimeError(fmt.Errorf("mqtt disconnect failed: %w", err))
		}
		for _, gw := range r.gateways {
			gw.SetMQTTConnected(false)
		}
		if r.store != nil {
			if err := r.store.Close(); err != nil {
				r.recordRuntimeError(fmt.Errorf("sqlite close failed: %w", err))
			}
			r.storeReady = false
		}
		close(r.done)
	})
}

func (r *Runtime) Wait() {
	<-r.done
}

func (r *Runtime) Context() context.Context {
	return r.ctx
}

func (r *Runtime) Config() config.Config {
	return r.cfg
}

func (r *Runtime) Trace() *trace.Journal {
	return r.trace
}

func (r *Runtime) JournalEntries() []trace.Entry {
	if r.store != nil {
		entries, err := r.store.TraceEntries()
		if err == nil {
			return entries
		}
		r.recordRuntimeError(fmt.Errorf("trace journal read failed: %w", err))
	}
	return r.trace.Entries()
}

func (r *Runtime) Inventory() []InventoryGateway {
	devicesByID := map[string]config.DeviceConfig{}
	for _, dc := range r.cfg.Devices {
		devicesByID[dc.ID] = dc
	}

	out := make([]InventoryGateway, 0, len(r.cfg.Gateways))
	for _, gc := range r.cfg.Gateways {
		gw := InventoryGateway{
			GatewayID:  gc.ID,
			Identifier: gc.Profile,
			Lifecycle:  gc.Lifecycle.InitialState,
		}
		groups := map[InventoryDeviceGroup]int{}
		for _, binding := range r.cfg.Bindings {
			if !binding.Active || binding.Gateway != gc.ID {
				continue
			}
			dc, ok := devicesByID[binding.Device]
			if !ok {
				continue
			}
			key := InventoryDeviceGroup{
				Protocol: binding.Protocol,
				Mode:     dc.Behavior.Mode,
				Duplex:   dc.Link.Duplex,
			}
			groups[key]++
			gw.ConnectedDevices++
		}
		for group, count := range groups {
			group.Count = count
			gw.DeviceGroups = append(gw.DeviceGroups, group)
		}
		sort.Slice(gw.DeviceGroups, func(i, j int) bool {
			left := gw.DeviceGroups[i]
			right := gw.DeviceGroups[j]
			if left.Protocol != right.Protocol {
				return left.Protocol < right.Protocol
			}
			if left.Mode != right.Mode {
				return left.Mode < right.Mode
			}
			return left.Duplex < right.Duplex
		})
		out = append(out, gw)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].GatewayID < out[j].GatewayID
	})
	return out
}

func (r *Runtime) Gateway(id string) *gateway.Actor {
	return r.gateways[id]
}

func (r *Runtime) GatewaySnapshot(id string) (GatewaySnapshot, bool) {
	gw := r.gateways[id]
	if gw == nil {
		return GatewaySnapshot{}, false
	}
	state := gw.State()
	for _, inv := range r.Inventory() {
		if inv.GatewayID != id {
			continue
		}
		return GatewaySnapshot{
			GatewayID:        inv.GatewayID,
			Identifier:       inv.Identifier,
			Lifecycle:        string(state.Lifecycle),
			MQTTConnected:    state.MQTTConnected,
			ConnectedDevices: inv.ConnectedDevices,
			DeviceGroups:     inv.DeviceGroups,
		}, true
	}
	return GatewaySnapshot{GatewayID: id, Lifecycle: string(state.Lifecycle), MQTTConnected: state.MQTTConnected}, true
}

func (r *Runtime) GatewaySnapshots() []GatewaySnapshot {
	inventory := r.Inventory()
	out := make([]GatewaySnapshot, 0, len(inventory))
	for _, inv := range inventory {
		snapshot, ok := r.GatewaySnapshot(inv.GatewayID)
		if ok {
			out = append(out, snapshot)
		}
	}
	return out
}

func (r *Runtime) ReadinessChecks() ReadinessChecks {
	failures := []string{}
	failureDetails := []ServiceFailure{}
	sqliteReady := true
	if r.storeConfigured {
		sqliteReady = r.storeReady
		if r.storeErr != nil {
			failures = appendFailure(failures, r.storeErr.Error())
			failureDetails = appendServiceFailure(failureDetails, ServiceFailure{Source: "sqlite", Message: r.storeErr.Error()})
		}
	}
	r.startMu.RLock()
	started := r.started
	startErr := r.startErr
	r.startMu.RUnlock()
	r.schedulerMu.RLock()
	schedulerStarted := r.schedulerStarted
	r.schedulerMu.RUnlock()
	if startErr != nil {
		failures = appendFailure(failures, startErr.Error())
		failureDetails = appendServiceFailure(failureDetails, ServiceFailure{Source: "runtime", Message: startErr.Error()})
	}
	actionErrors := r.trace.ActionErrors()
	for _, entry := range actionErrors {
		message := fmt.Sprintf("gateway %s action failed: %s", entry.GatewayID, entry.Message)
		failures = appendFailure(failures, message)
		failureDetails = appendServiceFailure(failureDetails, ServiceFailure{Source: "action", GatewayID: entry.GatewayID, Message: entry.Message})
	}
	traceSinkErrors := r.trace.SinkErrors()
	for _, err := range traceSinkErrors {
		message := fmt.Sprintf("trace sink failed: %s", err.Message)
		failures = appendFailure(failures, message)
		failureDetails = appendServiceFailure(failureDetails, ServiceFailure{Source: "trace-sink", Message: err.Message})
	}
	sessionSnapshots := r.mqtt.SessionSnapshots()
	gatewayBootstrap := map[string]GatewaySessionReady{}
	mqttReady := started
	for _, snapshot := range r.GatewaySnapshots() {
		session := sessionSnapshots[snapshot.GatewayID]
		ready := GatewaySessionReady{
			InitialConnectComplete:   session.InitialConnectComplete,
			InitialSubscribeComplete: session.InitialSubscribeComplete,
			CurrentLifecycle:         snapshot.Lifecycle,
			LastKnownConnected:       session.Connected,
			LastError:                session.LastError,
		}
		gatewayBootstrap[snapshot.GatewayID] = ready
		if snapshot.Lifecycle == string(core.LifecycleOnline) && (!ready.InitialConnectComplete || !ready.InitialSubscribeComplete) {
			mqttReady = false
		}
		if ready.LastError != "" {
			failures = appendFailure(failures, ready.LastError)
			failureDetails = appendServiceFailure(failureDetails, ServiceFailure{Source: "mqtt", GatewayID: snapshot.GatewayID, Message: ready.LastError})
		}
	}
	ready := sqliteReady && mqttReady && schedulerStarted && startErr == nil && len(actionErrors) == 0 && len(traceSinkErrors) == 0 && len(failures) == 0
	return ReadinessChecks{
		Ready:                   ready,
		ConfigLoaded:            true,
		SQLiteReady:             sqliteReady,
		MQTTBrokerReachable:     mqttReady,
		InitialGatewayBootstrap: gatewayBootstrap,
		SchedulerStarted:        schedulerStarted,
		ActiveServiceFailures:   failures,
		ActiveFailureDetails:    failureDetails,
	}
}

func appendFailure(failures []string, failure string) []string {
	if failure == "" {
		return failures
	}
	for _, existing := range failures {
		if existing == failure {
			return failures
		}
	}
	return append(failures, failure)
}

func appendServiceFailure(failures []ServiceFailure, failure ServiceFailure) []ServiceFailure {
	if failure.Message == "" {
		return failures
	}
	for _, existing := range failures {
		if existing == failure {
			return failures
		}
	}
	return append(failures, failure)
}

type ReadinessChecks struct {
	Ready                   bool                           `json:"ready"`
	ConfigLoaded            bool                           `json:"configLoaded"`
	SQLiteReady             bool                           `json:"sqliteReady"`
	MQTTBrokerReachable     bool                           `json:"mqttBrokerReachable"`
	InitialGatewayBootstrap map[string]GatewaySessionReady `json:"initialGatewayBootstrap"`
	SchedulerStarted        bool                           `json:"schedulerStarted"`
	ActiveServiceFailures   []string                       `json:"activeServiceFailures"`
	ActiveFailureDetails    []ServiceFailure               `json:"activeFailureDetails,omitempty"`
}

type ServiceFailure struct {
	Source    string `json:"source"`
	GatewayID string `json:"gatewayId,omitempty"`
	Message   string `json:"message"`
}

type GatewaySessionReady struct {
	InitialConnectComplete   bool   `json:"initialConnectComplete"`
	InitialSubscribeComplete bool   `json:"initialSubscribeComplete"`
	CurrentLifecycle         string `json:"currentLifecycle"`
	LastKnownConnected       bool   `json:"lastKnownConnected"`
	LastError                string `json:"lastError,omitempty"`
}

func WithMQTTClientFactory(factory MQTTClientFactory) BuildOption {
	return func(opts *buildOptions) {
		opts.mqttClientFactory = factory
	}
}

func WithSQLitePath(path string) BuildOption {
	return func(opts *buildOptions) {
		opts.sqliteEnabled = true
		opts.sqlitePath = path
	}
}

func BuildFromConfig(cfg config.Config, configRoot string, options ...BuildOption) (*Runtime, error) {
	if err := config.ValidateWithRoot(&cfg, configRoot); err != nil {
		return nil, err
	}
	opts := buildOptions{
		mqttClientFactory: func(_ string, _ string, _ string) transportmqtt.Client {
			return &transportmqtt.NoopClient{}
		},
	}
	for _, option := range options {
		option(&opts)
	}
	r := New()
	built := false
	defer func() {
		if built || r.store == nil {
			return
		}
		_ = r.store.Close()
	}()
	r.cfg = cfg
	if opts.sqliteEnabled {
		r.storeConfigured = true
		path := opts.sqlitePath
		if path == "" {
			path = cfg.Runtime.SQLite.Path
		}
		store, err := storesqlite.Open(path)
		if err != nil {
			r.storeErr = err
			return nil, err
		}
		if err := store.Migrate(); err != nil {
			err = errors.Join(err, store.Close())
			r.storeErr = err
			return nil, err
		}
		r.store = store
		r.storeReady = true
		r.trace.AddSink(store)
	}
	for _, dc := range cfg.Devices {
		dev, err := device.NewActor(dc, configRoot)
		if err != nil {
			return nil, err
		}
		r.devices[dev.ID()] = dev
	}
	topo := topology.NewRegistry(cfg.Bindings)
	for _, gc := range cfg.Gateways {
		gw := gateway.NewActor(cfg, gc, topo, r.devices, gatewayPublisher{runtime: r}, r.trace)
		r.gateways[gw.ID()] = gw
		clientID := cfg.MQTT.ClientIDPrefix + "-" + gc.ID
		session := transportmqtt.NewGatewaySession(gc.ID, clientID, opts.mqttClientFactory(gc.ID, clientID, cfg.MQTT.BrokerURL), gw)
		r.mqtt.Register(session)
	}
	built = true
	return r, nil
}

func (r *Runtime) recordStarted() {
	r.startMu.Lock()
	defer r.startMu.Unlock()
	r.started = true
	r.startErr = nil
}

func (r *Runtime) recordStartError(err error) {
	r.startMu.Lock()
	defer r.startMu.Unlock()
	r.started = false
	r.startErr = err
}

func (r *Runtime) recordRuntimeError(err error) {
	r.startMu.Lock()
	defer r.startMu.Unlock()
	r.startErr = err
}

func (r *Runtime) startEmissionScheduler(ctx context.Context) {
	type scheduledEmission struct {
		gatewayID  string
		deviceID   string
		emissionID string
		interval   time.Duration
	}
	devicesByID := map[string]config.DeviceConfig{}
	for _, deviceCfg := range r.cfg.Devices {
		devicesByID[deviceCfg.ID] = deviceCfg
	}
	var emissions []scheduledEmission
	for _, binding := range r.cfg.Bindings {
		if !binding.Active {
			continue
		}
		deviceCfg, ok := devicesByID[binding.Device]
		if !ok || deviceCfg.Behavior.RawReplay == nil {
			continue
		}
		for _, emission := range deviceCfg.Behavior.RawReplay.Emissions {
			interval := emission.Trigger.Interval.Duration
			if interval <= 0 {
				continue
			}
			emissions = append(emissions, scheduledEmission{
				gatewayID:  binding.Gateway,
				deviceID:   binding.Device,
				emissionID: emission.ID,
				interval:   interval,
			})
		}
	}
	for _, emission := range emissions {
		emission := emission
		go func() {
			ticker := time.NewTicker(emission.interval)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					_ = r.TellGateway(ctx, emission.gatewayID, core.Event{
						Kind:      core.EventDeviceEmissionDue,
						GatewayID: emission.gatewayID,
						DeviceID:  emission.deviceID,
						Meta:      map[string]string{"emissionId": emission.emissionID},
					})
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	r.schedulerMu.Lock()
	r.schedulerStarted = true
	r.schedulerMu.Unlock()
}

func (r *Runtime) persistConfigState() error {
	if r.store == nil {
		return nil
	}
	for _, snapshot := range r.GatewaySnapshots() {
		if err := r.store.SaveGatewayState(storesqlite.GatewayState{
			GatewayID:      snapshot.GatewayID,
			LifecycleState: snapshot.Lifecycle,
			MQTTConnected:  snapshot.MQTTConnected,
		}); err != nil {
			return err
		}
	}
	for _, binding := range r.cfg.Bindings {
		if err := r.store.SaveBindingState(storesqlite.BindingState{
			BindingID: binding.ID,
			GatewayID: binding.Gateway,
			DeviceID:  binding.Device,
			Protocol:  binding.Protocol,
			Active:    binding.Active,
			VisibleIn: binding.VisibleIn,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runtime) persistGatewayState(gatewayID string, state gateway.State) error {
	if r.store == nil {
		return nil
	}
	return r.store.SaveGatewayState(storesqlite.GatewayState{
		GatewayID:      gatewayID,
		LifecycleState: string(state.Lifecycle),
		MQTTConnected:  state.MQTTConnected,
	})
}

type gatewayPublisher struct {
	runtime *Runtime
}

func (p gatewayPublisher) Publish(ctx context.Context, gatewayID string, publish core.MQTTPublish) error {
	return p.runtime.mqtt.Publish(ctx, gatewayID, publish)
}

func (p gatewayPublisher) Connect(ctx context.Context, gatewayID string) error {
	return p.runtime.mqtt.Connect(ctx, gatewayID)
}

func (p gatewayPublisher) Disconnect(ctx context.Context, gatewayID string) error {
	return p.runtime.mqtt.Disconnect(ctx, gatewayID)
}

func (p gatewayPublisher) RecordState(_ context.Context, gatewayID string, state gateway.State) error {
	return p.runtime.persistGatewayState(gatewayID, state)
}

func marshalAssertionValue(value map[string]any) string {
	if value == nil {
		return ""
	}
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(data)
}
