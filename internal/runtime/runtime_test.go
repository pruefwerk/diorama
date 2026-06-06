package runtime

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"diorama/internal/config"
	"diorama/internal/core"
	"diorama/internal/trace"
	transportmqtt "diorama/internal/transport/mqtt"
)

func TestBuildFromMVPConfig(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Gateway("gw-alpha-001") == nil {
		t.Fatal("expected configured gateway")
	}
	checks := rt.ReadinessChecks()
	if !checks.ConfigLoaded {
		t.Fatalf("config not loaded: %+v", checks)
	}
	if checks.Ready {
		t.Fatalf("runtime is ready before Start: %+v", checks)
	}
	snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
	if !ok || snapshot.Lifecycle != string(core.LifecycleOnline) || snapshot.MQTTConnected {
		t.Fatalf("gateway snapshot before Start = %+v, want online lifecycle without MQTT connection", snapshot)
	}
}

func TestBuildFromConfigValidatesBeforeCreatingMQTTClients(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.MQTT.BrokerURL = "mqtt://localhost:1883"
	factoryCalled := false

	_, err = BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		factoryCalled = true
		return &transportmqtt.NoopClient{}
	}))
	if !errors.Is(err, config.ErrInvalidMQTTBrokerURL) {
		t.Fatalf("BuildFromConfig() = %v, want %v", err, config.ErrInvalidMQTTBrokerURL)
	}
	if factoryCalled {
		t.Fatal("MQTT client factory was called before config validation failed")
	}
}

func TestInventoryFromMVPConfig(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}

	inventory := rt.Inventory()
	if len(inventory) != 1 {
		t.Fatalf("expected one gateway inventory entry, got %d", len(inventory))
	}

	gateway := inventory[0]
	if gateway.GatewayID != "gw-alpha-001" {
		t.Fatalf("unexpected gateway id: %s", gateway.GatewayID)
	}
	if gateway.Identifier != "virtual-gateway@mvp" {
		t.Fatalf("unexpected gateway identifier: %s", gateway.Identifier)
	}
	if gateway.ConnectedDevices != 1 {
		t.Fatalf("unexpected connected device count: %d", gateway.ConnectedDevices)
	}
	if len(gateway.DeviceGroups) != 1 {
		t.Fatalf("expected one device group, got %d", len(gateway.DeviceGroups))
	}
	group := gateway.DeviceGroups[0]
	if group.Protocol != "meter-radio" || group.Mode != "raw-replay" || group.Duplex != "half" || group.Count != 1 {
		t.Fatalf("unexpected device group: %+v", group)
	}
}

func TestHalfDuplexDeviceBusyIsTracedAndDropped(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Lifecycle.RebootDisconnectDelay.Duration = time.Second
	cfg.Runtime.Lifecycle.RebootDuration.Duration = time.Second
	cfg.Devices[0].Link.Duplex = "half"
	cfg.Devices[0].Link.TurnaroundTime.Duration = time.Second
	cfg.Devices[0].Link.BusyBehavior = "traceAndDrop"

	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	event := core.Event{
		Kind:      core.EventDeviceEmissionDue,
		GatewayID: "gw-alpha-001",
		DeviceID:  "meter-alpha-001",
		Meta:      map[string]string{"emissionId": "readings"},
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", event); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", event); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(500 * time.Millisecond)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		for _, entry := range rt.Trace().Entries() {
			if entry.Reason == "half_duplex_busy" {
				return
			}
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("expected half_duplex_busy trace, got %+v", rt.Trace().Entries())
		}
	}
}

func TestInactiveBindingSuppressesRawEmission(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Devices[0].Link.Duplex = "full"
	cfg.Bindings[0].Active = false
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{
		Kind:      core.EventDeviceEmissionDue,
		GatewayID: "gw-alpha-001",
		DeviceID:  "meter-alpha-001",
		Meta:      map[string]string{"emissionId": "readings"},
	}); err != nil {
		t.Fatal(err)
	}

	waitRuntimeTrace(t, rt, func(reason string, _ string) bool {
		return reason == core.ErrDeviceNotBound.Error()
	})
	select {
	case msg := <-client.out:
		t.Fatalf("unexpected MQTT output for inactive binding: %+v", msg)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestBootstrapResetsRuntimeStateFromConfig(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Devices[0].Link.Duplex = "full"

	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer rt.Stop()

	firstPayload, err := hex.DecodeString("0102030405060708090a0b0c0d0e0f10")
	if err != nil {
		t.Fatal(err)
	}
	secondPayload, err := hex.DecodeString("1112131415161718191a1b1c1d1e1f20")
	if err != nil {
		t.Fatal(err)
	}

	emit := core.Event{
		Kind:      core.EventDeviceEmissionDue,
		GatewayID: "gw-alpha-001",
		DeviceID:  "meter-alpha-001",
		Meta:      map[string]string{"emissionId": "readings"},
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", emit); err != nil {
		t.Fatal(err)
	}
	if got := client.receive(t, ctx).Payload; !bytes.Equal(got, firstPayload) {
		t.Fatalf("first payload = %x, want %x", got, firstPayload)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", emit); err != nil {
		t.Fatal(err)
	}
	if got := client.receive(t, ctx).Payload; !bytes.Equal(got, secondPayload) {
		t.Fatalf("second payload = %x, want %x", got, secondPayload)
	}

	rt.RecordAssertion(AssertionResult{AssertionID: "test:1", ScenarioID: "test", Status: "passed"})
	if err := rt.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	if got := rt.AssertionResults(); len(got) != 1 || got[0].AssertionID != "test:1" {
		t.Fatalf("assertions after reset = %+v, want preserved assertion", got)
	}
	foundResetTrace := false
	for _, entry := range rt.Trace().Entries() {
		if entry.Reason == "runtime_state_reset_from_config" {
			foundResetTrace = true
			break
		}
	}
	if !foundResetTrace {
		t.Fatalf("missing reset trace in %+v", rt.Trace().Entries())
	}

	if err := rt.TellGateway(ctx, "gw-alpha-001", emit); err != nil {
		t.Fatal(err)
	}
	if got := client.receive(t, ctx).Payload; !bytes.Equal(got, firstPayload) {
		t.Fatalf("payload after reset = %x, want %x", got, firstPayload)
	}
}

func TestBootstrapReconnectsConfiguredOnlineGateway(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOffline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleOffline)

	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/ignored",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})
	select {
	case msg := <-client.out:
		t.Fatalf("unexpected response while reset precondition is offline: %+v", msg)
	case <-time.After(50 * time.Millisecond):
	}

	if err := rt.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := rt.GatewaySnapshot("gw-alpha-001")
	if snapshot.Lifecycle != string(core.LifecycleOnline) || !snapshot.MQTTConnected {
		t.Fatalf("snapshot after reset = %+v, want online and connected", snapshot)
	}
	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/1234",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})
	msg := client.receive(t, ctx)
	if msg.Topic != "gateway/gw-alpha-001/responses/devices/1234" {
		t.Fatalf("response topic after reset = %s, want device list response", msg.Topic)
	}
}

func TestBootstrapReconnectFailureCanRecoverOnNextReset(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newResetRecoveringClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOffline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleOffline)

	connectErr := errors.New("broker unavailable during reset")
	client.failNextConnect(connectErr)
	if err := rt.Bootstrap(); !errors.Is(err, connectErr) {
		t.Fatalf("Bootstrap() = %v, want %v", err, connectErr)
	}
	snapshot, _ := rt.GatewaySnapshot("gw-alpha-001")
	if snapshot.Lifecycle != string(core.LifecycleOnline) || snapshot.MQTTConnected {
		t.Fatalf("snapshot after failed reset = %+v, want online lifecycle with disconnected MQTT", snapshot)
	}
	if checks := rt.ReadinessChecks(); checks.Ready || len(checks.ActiveServiceFailures) != 1 || checks.ActiveServiceFailures[0] != connectErr.Error() {
		t.Fatalf("readiness after failed reset = %+v, want active failure", checks)
	}

	if err := rt.Bootstrap(); err != nil {
		t.Fatalf("second Bootstrap() = %v, want recovered reset", err)
	}
	checks := rt.ReadinessChecks()
	if !checks.Ready || len(checks.ActiveServiceFailures) != 0 {
		t.Fatalf("readiness after recovered reset = %+v, want ready", checks)
	}
}

func TestBootstrapReconnectFailureClearsPriorActionFailures(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	connectErr := errors.New("broker unavailable during reset")
	publishErr := errors.New("publish failed before reset")
	client := &publishThenResetFailingClient{publishErr: publishErr, connectErr: connectErr}
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/1234",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})
	waitRuntimeTrace(t, rt, func(reason string, _ string) bool {
		return reason == "action_error"
	})
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOffline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleOffline)

	if err := rt.Bootstrap(); !errors.Is(err, connectErr) {
		t.Fatalf("Bootstrap() = %v, want %v", err, connectErr)
	}
	checks := rt.ReadinessChecks()
	if checks.Ready || len(checks.ActiveServiceFailures) != 1 || checks.ActiveServiceFailures[0] != connectErr.Error() {
		t.Fatalf("readiness after failed reset = %+v, want only reset reconnect failure", checks)
	}
}

func TestOnlineLifecycleRetriesDisconnectedGateway(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newResetRecoveringClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOffline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleOffline)

	connectErr := errors.New("broker unavailable during online")
	client.failNextConnect(connectErr)
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOnline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleOnline)
	snapshot, _ := rt.GatewaySnapshot("gw-alpha-001")
	if snapshot.MQTTConnected {
		t.Fatalf("snapshot after failed online = %+v, want disconnected MQTT", snapshot)
	}

	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOnline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitGatewayConnected(t, rt, "gw-alpha-001")
}

func TestBootstrapReconnectFailurePersistsDisconnectedState(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	client := newResetRecoveringClient()
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(dbPath), WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOffline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleOffline)

	connectErr := errors.New("broker unavailable during reset")
	client.failNextConnect(connectErr)
	if err := rt.Bootstrap(); !errors.Is(err, connectErr) {
		t.Fatalf("Bootstrap() = %v, want %v", err, connectErr)
	}
	rt.Stop()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	var lifecycle string
	var mqttConnected int
	if err := db.QueryRow(`SELECT lifecycle_state, mqtt_connected FROM gateway_state WHERE gateway_id = ?`, "gw-alpha-001").Scan(&lifecycle, &mqttConnected); err != nil {
		t.Fatal(err)
	}
	if lifecycle != string(core.LifecycleOnline) || mqttConnected != 0 {
		t.Fatalf("persisted gateway state = lifecycle %q mqtt %d, want online/0", lifecycle, mqttConnected)
	}
}

func TestBootstrapReconcilesRemainingGatewaysAfterReconnectFailure(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateways = append(cfg.Gateways, config.GatewayConfig{
		ID:      "gw-beta-001",
		Profile: "virtual-gateway@mvp",
		Lifecycle: config.GatewayLifecycleConfig{
			InitialState: string(core.LifecycleOnline),
		},
		Topics: config.GatewayTopicsConfig{
			Modern: true,
			Legacy: false,
		},
	})
	cfg.Scenarios[0].Gateways = append(cfg.Scenarios[0].Gateways, "gw-beta-001")

	clients := map[string]*resetRecoveringClient{}
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(gatewayID string, _ string, _ string) transportmqtt.Client {
		client := newResetRecoveringClient()
		clients[gatewayID] = client
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	for _, gatewayID := range []string{"gw-alpha-001", "gw-beta-001"} {
		if err := rt.TellGateway(ctx, gatewayID, core.Event{Kind: core.EventGatewayOffline, GatewayID: gatewayID}); err != nil {
			t.Fatal(err)
		}
		waitRuntimeGatewayLifecycle(t, rt, gatewayID, core.LifecycleOffline)
	}

	connectErr := errors.New("alpha reconnect failed")
	clients["gw-alpha-001"].failNextConnect(connectErr)
	if err := rt.Bootstrap(); !errors.Is(err, connectErr) {
		t.Fatalf("Bootstrap() = %v, want %v", err, connectErr)
	}
	alpha, _ := rt.GatewaySnapshot("gw-alpha-001")
	beta, _ := rt.GatewaySnapshot("gw-beta-001")
	if alpha.Lifecycle != string(core.LifecycleOnline) || alpha.MQTTConnected {
		t.Fatalf("alpha snapshot after failed reset = %+v, want online/disconnected", alpha)
	}
	if beta.Lifecycle != string(core.LifecycleOnline) || !beta.MQTTConnected {
		t.Fatalf("beta snapshot after failed reset = %+v, want online/connected", beta)
	}
}

func TestEmissionSchedulerPublishesConfiguredRawReplay(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Devices[0].Link.Duplex = "full"
	cfg.Devices[0].Behavior.RawReplay.Emissions[0].Trigger.Interval.Duration = 10 * time.Millisecond

	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	got := client.receive(t, ctx)
	wantPayload, err := hex.DecodeString("0102030405060708090a0b0c0d0e0f10")
	if err != nil {
		t.Fatal(err)
	}
	if got.Topic != "gateway/gw-alpha-001/events/meter-readings" || !bytes.Equal(got.Payload, wantPayload) {
		t.Fatalf("scheduled publish = topic %s payload %x, want meter reading %x", got.Topic, got.Payload, wantPayload)
	}
}

func TestEmissionSchedulerSuppressesOfflineGateway(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Devices[0].Link.Duplex = "full"
	cfg.Devices[0].Behavior.RawReplay.Emissions[0].Trigger.Interval.Duration = 10 * time.Millisecond

	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOffline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleOffline)

	select {
	case msg := <-client.out:
		t.Fatalf("unexpected scheduled publish while offline: %+v", msg)
	case <-time.After(50 * time.Millisecond):
	}
	waitRuntimeTrace(t, rt, func(reason string, _ string) bool {
		return reason == "gateway_not_mqtt_connected_emission_suppressed"
	})
}

func TestBootstrapPersistsConfigStateToSQLite(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)

	rt.RecordAssertion(AssertionResult{
		AssertionID: "assertion-1",
		ScenarioID:  "mvp",
		Status:      "passed",
		Expected:    map[string]any{"topic": "gateway/gw-alpha-001/events/meter-readings"},
		Actual:      map[string]any{"topic": "gateway/gw-alpha-001/events/meter-readings"},
		Message:     "ok",
	})
	if err := rt.Bootstrap(); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})

	assertTableCount(t, db, "gateway_state", 1)
	assertTableCount(t, db, "binding_state", 1)
	assertTableCount(t, db, "assertion_results", 1)

	var lifecycle string
	var mqttConnected int
	if err := db.QueryRow(`SELECT lifecycle_state, mqtt_connected FROM gateway_state WHERE gateway_id = ?`, "gw-alpha-001").Scan(&lifecycle, &mqttConnected); err != nil {
		t.Fatal(err)
	}
	if lifecycle != string(core.LifecycleOnline) || mqttConnected != 0 {
		t.Fatalf("persisted gateway state = lifecycle %q mqtt %d, want online/0 before MQTT start", lifecycle, mqttConnected)
	}
	if got := rt.AssertionResults(); len(got) != 1 || got[0].AssertionID != "assertion-1" || got[0].Expected["topic"] == nil || got[0].Actual["topic"] == nil {
		t.Fatalf("assertions after persisted bootstrap = %+v, want persisted assertion", got)
	}
}

func TestStartPersistsConnectedGatewayStateToSQLite(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	if err := rt.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	lifecycle, mqttConnected := waitSQLiteGatewayState(t, dbPath, "gw-alpha-001")
	if lifecycle != string(core.LifecycleOnline) || mqttConnected != 1 {
		t.Fatalf("persisted gateway state after Start = lifecycle %q mqtt %d, want online/1", lifecycle, mqttConnected)
	}
}

func TestLifecycleTransitionsPersistGatewayStateToSQLite(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	if err := rt.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOffline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleOffline)

	lifecycle, mqttConnected := waitSQLiteGatewayStateEquals(t, dbPath, "gw-alpha-001", core.LifecycleOffline, 0)
	if lifecycle != string(core.LifecycleOffline) || mqttConnected != 0 {
		t.Fatalf("persisted gateway state = lifecycle %q mqtt %d, want offline/0", lifecycle, mqttConnected)
	}
}

func TestReadinessReflectsMQTTSessionState(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	checks := rt.ReadinessChecks()
	if !checks.Ready || !checks.MQTTBrokerReachable {
		t.Fatalf("runtime readiness = %+v, want ready MQTT runtime", checks)
	}
	gateway := checks.InitialGatewayBootstrap["gw-alpha-001"]
	if !gateway.InitialConnectComplete || !gateway.InitialSubscribeComplete || !gateway.LastKnownConnected {
		t.Fatalf("gateway readiness = %+v, want connected and subscribed", gateway)
	}
}

func TestStartIsIdempotent(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := &countingMQTTClient{}
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	if got := client.ConnectCount(); got != 1 {
		t.Fatalf("Connect count = %d, want one connection after duplicate Start", got)
	}
}

func TestStopUnblocksWait(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		rt.Wait()
		close(done)
	}()
	rt.Stop()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Wait did not unblock after Stop")
	}
}

func TestStopBeforeSuccessfulStartUnblocksWait(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	connectErr := errors.New("mqtt unavailable")
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return failingMQTTClient{err: connectErr}
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); !errors.Is(err, connectErr) {
		t.Fatalf("Start error = %v, want %v", err, connectErr)
	}

	done := make(chan struct{})
	go func() {
		rt.Wait()
		close(done)
	}()
	rt.Stop()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Wait did not unblock after failed Start and Stop")
	}
}

func TestReadinessReflectsStoppedRuntime(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	rt.Stop()

	checks := rt.ReadinessChecks()
	if checks.Ready || checks.MQTTBrokerReachable || checks.SchedulerStarted {
		t.Fatalf("readiness after Stop = %+v, want stopped runtime to be not ready", checks)
	}
	snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
	if !ok || snapshot.MQTTConnected {
		t.Fatalf("gateway snapshot after Stop = %+v, want disconnected", snapshot)
	}
}

func TestReadinessReflectsClosedSQLiteAfterStop(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	rt.Stop()

	checks := rt.ReadinessChecks()
	if checks.SQLiteReady {
		t.Fatalf("readiness after Stop = %+v, want closed SQLite to be not ready", checks)
	}
}

func TestTellGatewayRejectsAfterStop(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	rt.Stop()

	err = rt.TellGateway(context.Background(), "gw-alpha-001", core.Event{
		Kind:      core.EventGatewayOffline,
		GatewayID: "gw-alpha-001",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("TellGateway after Stop = %v, want context.Canceled", err)
	}
}

func TestTellGatewayRejectsBeforeStart(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}

	err = rt.TellGateway(context.Background(), "gw-alpha-001", core.Event{
		Kind:      core.EventGatewayOffline,
		GatewayID: "gw-alpha-001",
	})
	if !errors.Is(err, ErrRuntimeNotStarted) {
		t.Fatalf("TellGateway before Start = %v, want %v", err, ErrRuntimeNotStarted)
	}
}

func TestGatewayDispatchRejectsUnknownGateway(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	err = rt.TellGateway(ctx, "missing", core.Event{
		Kind:      core.EventGatewayOffline,
		GatewayID: "missing",
	})
	if !errors.Is(err, core.ErrUnknownGateway) {
		t.Fatalf("TellGateway unknown gateway = %v, want %v", err, core.ErrUnknownGateway)
	}

	_, err = rt.DispatchGatewayEvent(ctx, "missing", core.Event{
		Kind:      core.EventGatewayOffline,
		GatewayID: "missing",
	})
	if !errors.Is(err, core.ErrUnknownGateway) {
		t.Fatalf("DispatchGatewayEvent unknown gateway = %v, want %v", err, core.ErrUnknownGateway)
	}
}

func TestReadinessSurvivesIntentionalOfflineLifecycle(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOffline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleOffline)

	checks := rt.ReadinessChecks()
	if !checks.Ready || !checks.MQTTBrokerReachable {
		t.Fatalf("runtime readiness after intentional offline = %+v, want ready", checks)
	}
	gateway := checks.InitialGatewayBootstrap["gw-alpha-001"]
	if !gateway.InitialConnectComplete || !gateway.InitialSubscribeComplete || gateway.LastKnownConnected {
		t.Fatalf("gateway readiness after intentional offline = %+v, want bootstrapped but disconnected", gateway)
	}
}

func TestStartDoesNotConnectInitiallyOfflineGateway(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateways[0].Lifecycle.InitialState = string(core.LifecycleOffline)
	connectErr := errors.New("must not connect")
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return failingMQTTClient{err: connectErr}
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatalf("Start() = %v, want nil for initially offline gateway", err)
	}

	checks := rt.ReadinessChecks()
	if !checks.Ready || !checks.MQTTBrokerReachable {
		t.Fatalf("readiness for initially offline gateway = %+v, want ready", checks)
	}
	gateway := checks.InitialGatewayBootstrap["gw-alpha-001"]
	if gateway.InitialConnectComplete || gateway.LastKnownConnected || gateway.LastError != "" {
		t.Fatalf("offline gateway readiness = %+v, want no initial MQTT bootstrap", gateway)
	}
}

func TestStartDoesNotConnectInitiallyRebootingGateway(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateways[0].Lifecycle.InitialState = string(core.LifecycleRebooting)
	connectErr := errors.New("must not connect")
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return failingMQTTClient{err: connectErr}
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatalf("Start() = %v, want nil for initially rebooting gateway", err)
	}

	checks := rt.ReadinessChecks()
	if !checks.Ready || !checks.MQTTBrokerReachable {
		t.Fatalf("readiness for initially rebooting gateway = %+v, want ready", checks)
	}
	gateway := checks.InitialGatewayBootstrap["gw-alpha-001"]
	if gateway.InitialConnectComplete || gateway.LastKnownConnected || gateway.LastError != "" || gateway.CurrentLifecycle != string(core.LifecycleRebooting) {
		t.Fatalf("rebooting gateway readiness = %+v, want no initial MQTT bootstrap", gateway)
	}
	snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
	if !ok || snapshot.Lifecycle != string(core.LifecycleRebooting) || snapshot.MQTTConnected {
		t.Fatalf("gateway snapshot after Start = %+v, want rebooting and disconnected", snapshot)
	}
}

func TestControlRebootWithoutMetadataIsRejectedAndTraced(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{
		Kind:      core.EventGatewayReboot,
		GatewayID: "gw-alpha-001",
	}); err != nil {
		t.Fatal(err)
	}

	waitRuntimeTrace(t, rt, func(reason string, _ string) bool {
		return reason == "control_reboot_rejected_missing_reboot_request"
	})
	snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
	if !ok || snapshot.Lifecycle != string(core.LifecycleOnline) {
		t.Fatalf("gateway snapshot after rejected reboot = %+v, want online", snapshot)
	}
}

func TestRemoveDuringRebootPreventsScheduledOnlineResurrection(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Lifecycle.RebootDisconnectDelay.Duration = 25 * time.Millisecond
	cfg.Runtime.Lifecycle.RebootDuration.Duration = 25 * time.Millisecond
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{
		Kind:      core.EventGatewayReboot,
		GatewayID: "gw-alpha-001",
		Reboot:    &core.RebootRequest{Source: "control-api"},
	}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleRebooting)

	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{
		Kind:      core.EventGatewayRemove,
		GatewayID: "gw-alpha-001",
	}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleRemoved)

	time.Sleep(100 * time.Millisecond)
	snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
	if !ok || snapshot.Lifecycle != string(core.LifecycleRemoved) || snapshot.MQTTConnected {
		t.Fatalf("gateway snapshot after scheduled reboot events = %+v, want removed and disconnected", snapshot)
	}
	waitRuntimeTrace(t, rt, func(reason string, _ string) bool {
		return reason == "stale_generation"
	})
}

func TestManualOfflineDuringRebootCancelsScheduledOnline(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Lifecycle.RebootDisconnectDelay.Duration = 25 * time.Millisecond
	cfg.Runtime.Lifecycle.RebootDuration.Duration = 25 * time.Millisecond
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{
		Kind:      core.EventGatewayReboot,
		GatewayID: "gw-alpha-001",
		Reboot:    &core.RebootRequest{Source: "control-api"},
	}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleRebooting)

	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{
		Kind:      core.EventGatewayOffline,
		GatewayID: "gw-alpha-001",
	}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeGatewayLifecycle(t, rt, "gw-alpha-001", core.LifecycleOffline)

	time.Sleep(100 * time.Millisecond)
	snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
	if !ok || snapshot.Lifecycle != string(core.LifecycleOffline) || snapshot.MQTTConnected {
		t.Fatalf("gateway snapshot after canceled reboot schedule = %+v, want offline and disconnected", snapshot)
	}
}

func TestReadinessReflectsMQTTConnectFailure(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	connectErr := errors.New("mqtt unavailable")
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return failingMQTTClient{err: connectErr}
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); !errors.Is(err, connectErr) {
		t.Fatalf("Start error = %v, want %v", err, connectErr)
	}

	checks := rt.ReadinessChecks()
	if checks.Ready || checks.MQTTBrokerReachable {
		t.Fatalf("runtime readiness = %+v, want not ready", checks)
	}
	if len(checks.ActiveServiceFailures) != 1 || checks.ActiveServiceFailures[0] != connectErr.Error() {
		t.Fatalf("active service failures = %+v, want one MQTT failure", checks.ActiveServiceFailures)
	}
	gateway := checks.InitialGatewayBootstrap["gw-alpha-001"]
	if gateway.InitialConnectComplete || gateway.LastKnownConnected || gateway.LastError != connectErr.Error() {
		t.Fatalf("gateway readiness = %+v, want connect failure", gateway)
	}
	snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
	if !ok || snapshot.MQTTConnected {
		t.Fatalf("gateway snapshot after connect failure = %+v, want disconnected", snapshot)
	}
}

func TestStartAttemptsRemainingGatewaysAndRollsBackAfterConnectFailure(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateways = append(cfg.Gateways, config.GatewayConfig{
		ID:      "gw-beta-001",
		Profile: "virtual-gateway@mvp",
		Lifecycle: config.GatewayLifecycleConfig{
			InitialState: string(core.LifecycleOnline),
		},
		Topics: config.GatewayTopicsConfig{
			Modern: true,
			Legacy: false,
		},
	})
	cfg.Scenarios[0].Gateways = append(cfg.Scenarios[0].Gateways, "gw-beta-001")

	clients := map[string]*resetRecoveringClient{}
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(gatewayID string, _ string, _ string) transportmqtt.Client {
		client := newResetRecoveringClient()
		clients[gatewayID] = client
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	connectErr := errors.New("alpha connect failed")
	clients["gw-alpha-001"].failNextConnect(connectErr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); !errors.Is(err, connectErr) {
		t.Fatalf("Start() = %v, want %v", err, connectErr)
	}

	alpha, _ := rt.GatewaySnapshot("gw-alpha-001")
	beta, _ := rt.GatewaySnapshot("gw-beta-001")
	if alpha.MQTTConnected {
		t.Fatalf("alpha snapshot after failed start = %+v, want disconnected", alpha)
	}
	if beta.MQTTConnected {
		t.Fatalf("beta snapshot after failed start = %+v, want rolled back disconnected", beta)
	}
	checks := rt.ReadinessChecks()
	betaReady := checks.InitialGatewayBootstrap["gw-beta-001"]
	if !betaReady.InitialConnectComplete || betaReady.LastKnownConnected {
		t.Fatalf("beta readiness after failed start = %+v, want attempted then disconnected", betaReady)
	}
}

func TestFailedStartPersistsRolledBackGatewayStateToSQLite(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateways = append(cfg.Gateways, config.GatewayConfig{
		ID:      "gw-beta-001",
		Profile: "virtual-gateway@mvp",
		Lifecycle: config.GatewayLifecycleConfig{
			InitialState: string(core.LifecycleOnline),
		},
		Topics: config.GatewayTopicsConfig{
			Modern: true,
			Legacy: false,
		},
	})
	cfg.Scenarios[0].Gateways = append(cfg.Scenarios[0].Gateways, "gw-beta-001")

	clients := map[string]*resetRecoveringClient{}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(dbPath), WithMQTTClientFactory(func(gatewayID string, _ string, _ string) transportmqtt.Client {
		client := newResetRecoveringClient()
		clients[gatewayID] = client
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	if err := rt.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	connectErr := errors.New("alpha connect failed")
	clients["gw-alpha-001"].failNextConnect(connectErr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); !errors.Is(err, connectErr) {
		t.Fatalf("Start() = %v, want %v", err, connectErr)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, gatewayID := range []string{"gw-alpha-001", "gw-beta-001"} {
		var lifecycle string
		var mqttConnected int
		if err := db.QueryRow(`SELECT lifecycle_state, mqtt_connected FROM gateway_state WHERE gateway_id = ?`, gatewayID).Scan(&lifecycle, &mqttConnected); err != nil {
			t.Fatal(err)
		}
		if lifecycle != string(core.LifecycleOnline) || mqttConnected != 0 {
			t.Fatalf("persisted gateway %s state after failed Start = lifecycle %q mqtt %d, want online/0", gatewayID, lifecycle, mqttConnected)
		}
	}
}

func TestStartCanRecoverAfterTransientConnectFailure(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newResetRecoveringClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	connectErr := errors.New("transient connect failure")
	client.failNextConnect(connectErr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); !errors.Is(err, connectErr) {
		t.Fatalf("first Start() = %v, want %v", err, connectErr)
	}
	if err := rt.Start(ctx); err != nil {
		t.Fatalf("second Start() = %v, want recovered startup", err)
	}

	checks := rt.ReadinessChecks()
	if !checks.Ready || len(checks.ActiveServiceFailures) != 0 {
		t.Fatalf("readiness after recovered Start = %+v, want ready", checks)
	}
	snapshot, _ := rt.GatewaySnapshot("gw-alpha-001")
	if !snapshot.MQTTConnected {
		t.Fatalf("snapshot after recovered Start = %+v, want connected", snapshot)
	}
}

func TestTraceRecordsMatchedMQTTAndObservableOutput(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/1234",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})
	_ = client.receive(t, ctx)

	waitRuntimeTrace(t, rt, func(entryReason string, topic string) bool {
		return entryReason == "mqtt_inbound_matched" && topic == "gateway/gw-alpha-001/requests/devices/1234"
	})
	waitRuntimeTrace(t, rt, func(entryReason string, topic string) bool {
		return entryReason == "mqtt_output" && topic == "gateway/gw-alpha-001/responses/devices/1234"
	})
}

func TestUnsupportedAndEmptyCommandsAreIgnored(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		topic   string
		payload []byte
		reason  string
	}{
		{
			name:    "empty reboot command",
			topic:   "gateway/gw-alpha-001/commands/reboot",
			payload: nil,
			reason:  "empty_command_payload",
		},
		{
			name:    "unsupported command",
			topic:   "gateway/gw-alpha-001/commands/factory-reset",
			payload: []byte("1"),
			reason:  "unsupported_command_mvp",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client.deliver(transportmqtt.Message{Topic: tt.topic, Payload: tt.payload})
			waitRuntimeTrace(t, rt, func(reason string, topic string) bool {
				return reason == tt.reason && topic == tt.topic
			})
			select {
			case msg := <-client.out:
				t.Fatalf("unexpected MQTT output for ignored command: %+v", msg)
			case <-time.After(50 * time.Millisecond):
			}
		})
	}
}

func TestTraceRecordsLifecycleChanges(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{Kind: core.EventGatewayOffline, GatewayID: "gw-alpha-001"}); err != nil {
		t.Fatal(err)
	}
	waitRuntimeTrace(t, rt, func(reason string, _ string) bool {
		for _, entry := range rt.Trace().Entries() {
			if entry.Reason == "gateway_lifecycle_changed" && entry.Message == string(core.LifecycleOffline) {
				return true
			}
		}
		return reason == "gateway_lifecycle_changed"
	})
}

func TestReadinessReflectsActionExecutionFailure(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	publishErr := errors.New("publish failed")
	client := &publishFailingClient{err: publishErr}
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/1234",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})

	waitRuntimeTrace(t, rt, func(reason string, _ string) bool {
		return reason == "action_error"
	})
	checks := rt.ReadinessChecks()
	if checks.Ready {
		t.Fatalf("readiness = %+v, want not ready after action error", checks)
	}
	if len(checks.ActiveServiceFailures) == 0 || checks.ActiveServiceFailures[0] == "" {
		t.Fatalf("active service failures = %+v, want action failure", checks.ActiveServiceFailures)
	}
	hasActionFailureDetail := false
	for _, failure := range checks.ActiveFailureDetails {
		if failure.Source == "action" && failure.GatewayID == "gw-alpha-001" && failure.Message == publishErr.Error() {
			hasActionFailureDetail = true
		}
	}
	if !hasActionFailureDetail {
		t.Fatalf("active failure details = %+v, want structured action failure", checks.ActiveFailureDetails)
	}

	if err := rt.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	checks = rt.ReadinessChecks()
	if !checks.Ready || len(checks.ActiveServiceFailures) != 0 {
		t.Fatalf("readiness after reset = %+v, want ready with no active failures", checks)
	}
}

func TestReadinessReflectsTraceSinkFailure(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	rt.Trace().AddSink(failingTraceSink{err: errors.New("journal unavailable")})
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/1234",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})
	_ = client.receive(t, ctx)
	waitRuntimeTrace(t, rt, func(reason string, topic string) bool {
		return reason == "mqtt_output" && topic == "gateway/gw-alpha-001/responses/devices/1234"
	})

	checks := rt.ReadinessChecks()
	if checks.Ready {
		t.Fatalf("readiness = %+v, want not ready after trace sink failure", checks)
	}
	if len(checks.ActiveServiceFailures) != 1 || checks.ActiveServiceFailures[0] != "trace sink failed: journal unavailable" {
		t.Fatalf("active service failures = %+v, want trace sink failure", checks.ActiveServiceFailures)
	}

	if err := rt.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	checks = rt.ReadinessChecks()
	if checks.Ready {
		t.Fatalf("readiness after reset = %+v, want not ready while trace sink still fails", checks)
	}
	if len(checks.ActiveServiceFailures) != 1 || checks.ActiveServiceFailures[0] != "trace sink failed: journal unavailable" {
		t.Fatalf("active service failures after reset = %+v, want current trace sink failure", checks.ActiveServiceFailures)
	}
}

func TestReadinessFailureListsAreUnique(t *testing.T) {
	failures := []string{}
	failures = appendFailure(failures, "broker unavailable")
	failures = appendFailure(failures, "broker unavailable")
	failures = appendFailure(failures, "")
	failures = appendFailure(failures, "publish failed")

	if len(failures) != 2 || failures[0] != "broker unavailable" || failures[1] != "publish failed" {
		t.Fatalf("failures = %+v, want unique non-empty messages", failures)
	}

	details := []ServiceFailure{}
	details = appendServiceFailure(details, ServiceFailure{Source: "mqtt", GatewayID: "gw-1", Message: "broker unavailable"})
	details = appendServiceFailure(details, ServiceFailure{Source: "mqtt", GatewayID: "gw-1", Message: "broker unavailable"})
	details = appendServiceFailure(details, ServiceFailure{Source: "mqtt", GatewayID: "gw-2", Message: "broker unavailable"})
	details = appendServiceFailure(details, ServiceFailure{Source: "runtime"})

	if len(details) != 2 {
		t.Fatalf("details = %+v, want unique non-empty structured failures", details)
	}
	if details[0].GatewayID != "gw-1" || details[1].GatewayID != "gw-2" {
		t.Fatalf("details = %+v, want gateway-specific structured failures preserved", details)
	}
}

func TestReadinessReflectsAssertionStoreFailure(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(filepath.Join(t.TempDir(), "state.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	if err := rt.store.Close(); err != nil {
		t.Fatal(err)
	}
	rt.storeReady = false
	rt.RecordAssertion(AssertionResult{
		AssertionID: "assertion-store-failure",
		ScenarioID:  "mvp",
		Status:      "failed",
		Message:     "should surface persistence failure",
	})

	checks := rt.ReadinessChecks()
	if checks.Ready {
		t.Fatalf("readiness = %+v, want not ready after assertion store failure", checks)
	}
	found := false
	for _, failure := range checks.ActiveFailureDetails {
		if failure.Source == "runtime" && strings.Contains(failure.Message, "assertion store failed") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("active failure details = %+v, want assertion store failure", checks.ActiveFailureDetails)
	}
	if got := rt.AssertionResults(); len(got) != 1 || got[0].AssertionID != "assertion-store-failure" {
		t.Fatalf("assertion fallback entries = %+v, want in-memory assertion", got)
	}
}

func TestSQLitePersistsMQTTTraceJournal(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(dbPath), WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/1234",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})
	_ = client.receive(t, ctx)
	waitRuntimeTrace(t, rt, func(entryReason string, topic string) bool {
		return entryReason == "mqtt_output" && topic == "gateway/gw-alpha-001/responses/devices/1234"
	})
	rt.Stop()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})

	waitTableCount(t, db, "interaction_journal", 1)
	waitTableCount(t, db, "output_journal", 1)

	var result string
	if err := db.QueryRow(`SELECT result FROM interaction_journal WHERE topic = ?`, "gateway/gw-alpha-001/requests/devices/1234").Scan(&result); err != nil {
		t.Fatal(err)
	}
	if result != "matched" {
		t.Fatalf("interaction result = %q, want matched", result)
	}
	var payloadDigest string
	if err := db.QueryRow(`SELECT payload_digest FROM output_journal WHERE topic = ?`, "gateway/gw-alpha-001/responses/devices/1234").Scan(&payloadDigest); err != nil {
		t.Fatal(err)
	}
	if payloadDigest == "" {
		t.Fatal("expected persisted output payload digest")
	}
}

func TestBootstrapKeepsPersistedMQTTJournalEvidence(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(dbPath), WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/1234",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})
	_ = client.receive(t, ctx)
	waitRuntimeTrace(t, rt, func(entryReason string, topic string) bool {
		return entryReason == "mqtt_output" && topic == "gateway/gw-alpha-001/responses/devices/1234"
	})

	if err := rt.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	rt.Stop()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	assertTableCount(t, db, "interaction_journal", 1)
	assertTableCount(t, db, "output_journal", 1)
}

func TestJournalEntriesReadsPersistedTraceEvidence(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(dbPath), WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/1234",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})
	_ = client.receive(t, ctx)
	waitRuntimeTrace(t, rt, func(entryReason string, topic string) bool {
		return entryReason == "mqtt_output" && topic == "gateway/gw-alpha-001/responses/devices/1234"
	})
	rt.Stop()

	reopened, err := BuildFromConfig(cfg, "../..", WithSQLitePath(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Stop)

	found := false
	for _, entry := range reopened.JournalEntries() {
		if entry.Reason == "mqtt_output" && entry.Topic == "gateway/gw-alpha-001/responses/devices/1234" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("persisted journal entries = %+v, want MQTT output evidence", reopened.JournalEntries())
	}
}

func TestReadinessReflectsTraceJournalReadFailure(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..", WithSQLitePath(filepath.Join(t.TempDir(), "state.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.store.Close(); err != nil {
		t.Fatal(err)
	}
	rt.storeReady = false

	_ = rt.JournalEntries()
	checks := rt.ReadinessChecks()
	if checks.Ready {
		t.Fatalf("readiness = %+v, want not ready after trace journal read failure", checks)
	}
	found := false
	for _, failure := range checks.ActiveFailureDetails {
		if failure.Source == "runtime" && strings.Contains(failure.Message, "trace journal read failed") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("active failure details = %+v, want trace journal read failure", checks.ActiveFailureDetails)
	}
}

func TestTraceRecordsUnmatchedMQTT(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{
		Kind:      core.EventMQTTMessageReceived,
		GatewayID: "gw-alpha-001",
		Payload:   []byte("payload"),
		MQTT:      &core.MQTTEvent{Topic: "gateway/gw-alpha-001/unknown"},
	}); err != nil {
		t.Fatal(err)
	}

	waitRuntimeTrace(t, rt, func(reason string, topic string) bool {
		return reason == "mqtt_inbound_unmatched" && topic == "gateway/gw-alpha-001/unknown"
	})
}

func TestInjectedMQTTTopicMustTargetGateway(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{
		Kind:      core.EventMQTTMessageReceived,
		GatewayID: "gw-alpha-001",
		Payload:   []byte(`{"operation":"list","resource":"devices"}`),
		MQTT:      &core.MQTTEvent{Topic: "gateway/other-gateway/requests/devices/1234"},
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case msg := <-client.out:
		t.Fatalf("unexpected response for mismatched gateway topic: %+v", msg)
	case <-time.After(50 * time.Millisecond):
	}
	waitRuntimeTrace(t, rt, func(reason string, topic string) bool {
		return reason == "mqtt_topic_gateway_mismatch" && topic == "gateway/other-gateway/requests/devices/1234"
	})
}

func TestMalformedMQTTEventWithoutMetadataIsTracedAndIgnored(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.TellGateway(ctx, "gw-alpha-001", core.Event{
		Kind:      core.EventMQTTMessageReceived,
		GatewayID: "gw-alpha-001",
		Payload:   []byte(`{"operation":"list","resource":"devices"}`),
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case msg := <-client.out:
		t.Fatalf("unexpected response for malformed MQTT event: %+v", msg)
	case <-time.After(50 * time.Millisecond):
	}
	waitRuntimeTrace(t, rt, func(reason string, topic string) bool {
		return reason == "mqtt_missing_metadata" && topic == ""
	})
}

func TestInvalidDeviceListRequestUsesSpecErrorEnvelope(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/bad",
		Payload: []byte(`{"operation":"get","resource":"devices"}`),
	})

	msg := client.receive(t, ctx)
	var response struct {
		Status string `json:"status"`
		Error  struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(msg.Payload, &response); err != nil {
		t.Fatal(err)
	}
	if msg.Topic != "gateway/gw-alpha-001/responses/devices/bad" || response.Status != "error" || response.Error.Code != "invalid_request" || response.Error.Message != "payload does not match accepted MVP request schema" {
		t.Fatalf("invalid request response topic=%s payload=%s", msg.Topic, msg.Payload)
	}
}

func TestDeviceListRequestIDDoesNotDeduplicateRequests(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}

	request := transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/repeated",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	}
	client.deliver(request)
	client.deliver(request)

	for i := 0; i < 2; i++ {
		msg := client.receive(t, ctx)
		if msg.Topic != "gateway/gw-alpha-001/responses/devices/repeated" {
			t.Fatalf("response %d topic = %s, want repeated request response", i+1, msg.Topic)
		}
	}
}

func TestDeviceListTemplateJSONEscapesDeviceIdentity(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Devices[0].Identity.Manufacturer = `SI"M`
	cfg.Devices[0].Identity.SerialNumber = `1000\0001`
	cfg.Devices[0].Identity.DeviceType = `Reading"Device`
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/escaped",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})

	msg := client.receive(t, ctx)
	var response struct {
		Items []struct {
			Manufacturer string `json:"manufacturer"`
			SerialNumber string `json:"serialNumber"`
			DeviceType   string `json:"deviceType"`
		} `json:"items"`
	}
	if err := json.Unmarshal(msg.Payload, &response); err != nil {
		t.Fatalf("device list response is not valid JSON: %v; payload=%s", err, msg.Payload)
	}
	if len(response.Items) != 1 ||
		response.Items[0].Manufacturer != `SI"M` ||
		response.Items[0].SerialNumber != `1000\0001` ||
		response.Items[0].DeviceType != `Reading"Device` {
		t.Fatalf("unexpected escaped device identity response: %+v", response.Items)
	}
}

func TestDeviceListOmitsHiddenBindings(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Bindings[0].VisibleIn = []string{"backup/devices"}
	client := newTranscriptClient()
	rt, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
		return client
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	client.deliver(transportmqtt.Message{
		Topic:   "gateway/gw-alpha-001/requests/devices/hidden",
		Payload: []byte(`{"operation":"list","resource":"devices"}`),
	})

	msg := client.receive(t, ctx)
	var response struct {
		Status string `json:"status"`
		Items  []struct {
			SerialNumber string `json:"serialNumber"`
		} `json:"items"`
	}
	if err := json.Unmarshal(msg.Payload, &response); err != nil {
		t.Fatalf("device list response is not valid JSON: %v; payload=%s", err, msg.Payload)
	}
	if msg.Topic != "gateway/gw-alpha-001/responses/devices/hidden" || response.Status != "ok" || len(response.Items) != 0 {
		t.Fatalf("hidden binding response topic=%s payload=%s", msg.Topic, msg.Payload)
	}
}

func waitRuntimeGatewayLifecycle(t *testing.T, rt *Runtime, gatewayID string, want core.LifecycleState) {
	t.Helper()

	deadline := time.After(time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		snapshot, ok := rt.GatewaySnapshot(gatewayID)
		if ok && snapshot.Lifecycle == string(want) {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("gateway %s did not reach lifecycle %s", gatewayID, want)
		}
	}
}

func waitGatewayConnected(t *testing.T, rt *Runtime, gatewayID string) {
	t.Helper()

	deadline := time.After(time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		snapshot, ok := rt.GatewaySnapshot(gatewayID)
		if ok && snapshot.MQTTConnected {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("gateway %s did not connect MQTT", gatewayID)
		}
	}
}

func waitSQLiteGatewayState(t *testing.T, dbPath string, gatewayID string) (string, int) {
	t.Helper()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	db.SetMaxOpenConns(1)
	_, _ = db.Exec(`PRAGMA busy_timeout = 1000`)

	deadline := time.After(time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	var lastErr error
	for {
		var lifecycle string
		var mqttConnected int
		err := db.QueryRow(`SELECT lifecycle_state, mqtt_connected FROM gateway_state WHERE gateway_id = ?`, gatewayID).Scan(&lifecycle, &mqttConnected)
		if err == nil {
			return lifecycle, mqttConnected
		}
		lastErr = err
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("gateway %s persisted state not readable: %v", gatewayID, lastErr)
		}
	}
}

func waitSQLiteGatewayStateEquals(t *testing.T, dbPath string, gatewayID string, wantLifecycle core.LifecycleState, wantMQTTConnected int) (string, int) {
	t.Helper()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	db.SetMaxOpenConns(1)
	_, _ = db.Exec(`PRAGMA busy_timeout = 1000`)

	deadline := time.After(time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	var lastLifecycle string
	var lastMQTTConnected int
	var lastErr error
	for {
		err := db.QueryRow(`SELECT lifecycle_state, mqtt_connected FROM gateway_state WHERE gateway_id = ?`, gatewayID).Scan(&lastLifecycle, &lastMQTTConnected)
		if err == nil && lastLifecycle == string(wantLifecycle) && lastMQTTConnected == wantMQTTConnected {
			return lastLifecycle, lastMQTTConnected
		}
		lastErr = err
		select {
		case <-ticker.C:
		case <-deadline:
			if lastErr != nil {
				t.Fatalf("gateway %s persisted state not readable: %v", gatewayID, lastErr)
			}
			return lastLifecycle, lastMQTTConnected
		}
	}
}

func waitRuntimeTrace(t *testing.T, rt *Runtime, matches func(reason string, topic string) bool) {
	t.Helper()

	deadline := time.After(time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		for _, entry := range rt.Trace().Entries() {
			if matches(entry.Reason, entry.Topic) {
				return
			}
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("trace did not contain expected entry: %+v", rt.Trace().Entries())
		}
	}
}

func assertTableCount(t *testing.T, db *sql.DB, table string, want int) {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("%s count = %d, want %d", table, count, want)
	}
}

func waitTableCount(t *testing.T, db *sql.DB, table string, want int) {
	t.Helper()
	deadline := time.After(time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == want {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("%s count did not reach %d", table, want)
		}
	}
}

type failingMQTTClient struct {
	err error
}

func (c failingMQTTClient) Connect(context.Context) error {
	return c.err
}

func (c failingMQTTClient) Disconnect(context.Context) error {
	return nil
}

func (c failingMQTTClient) Subscribe(context.Context, string, byte, func(transportmqtt.Message)) error {
	return nil
}

func (c failingMQTTClient) Publish(context.Context, transportmqtt.Message) error {
	return nil
}

type countingMQTTClient struct {
	mu       sync.Mutex
	connects int
}

func (c *countingMQTTClient) Connect(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connects++
	return nil
}

func (c *countingMQTTClient) Disconnect(context.Context) error {
	return nil
}

func (c *countingMQTTClient) Subscribe(context.Context, string, byte, func(transportmqtt.Message)) error {
	return nil
}

func (c *countingMQTTClient) Publish(context.Context, transportmqtt.Message) error {
	return nil
}

func (c *countingMQTTClient) ConnectCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connects
}

type publishFailingClient struct {
	err     error
	handler func(transportmqtt.Message)
}

func (c *publishFailingClient) Connect(context.Context) error {
	return nil
}

func (c *publishFailingClient) Disconnect(context.Context) error {
	return nil
}

func (c *publishFailingClient) Subscribe(_ context.Context, _ string, _ byte, handler func(transportmqtt.Message)) error {
	c.handler = handler
	return nil
}

func (c *publishFailingClient) Publish(context.Context, transportmqtt.Message) error {
	return c.err
}

func (c *publishFailingClient) deliver(msg transportmqtt.Message) {
	if c.handler != nil {
		c.handler(msg)
	}
}

type publishThenResetFailingClient struct {
	mu         sync.Mutex
	publishErr error
	connectErr error
	handler    func(transportmqtt.Message)
	connects   int
}

func (c *publishThenResetFailingClient) Connect(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connects++
	if c.connects > 1 && c.connectErr != nil {
		return c.connectErr
	}
	return nil
}

func (c *publishThenResetFailingClient) Disconnect(context.Context) error {
	return nil
}

func (c *publishThenResetFailingClient) Subscribe(_ context.Context, _ string, _ byte, handler func(transportmqtt.Message)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handler = handler
	return nil
}

func (c *publishThenResetFailingClient) Publish(context.Context, transportmqtt.Message) error {
	return c.publishErr
}

func (c *publishThenResetFailingClient) deliver(msg transportmqtt.Message) {
	c.mu.Lock()
	handler := c.handler
	c.mu.Unlock()
	if handler != nil {
		handler(msg)
	}
}

type resetRecoveringClient struct {
	mu         sync.Mutex
	nextError  error
	connected  bool
	handler    func(transportmqtt.Message)
	publishOut chan transportmqtt.Message
}

func newResetRecoveringClient() *resetRecoveringClient {
	return &resetRecoveringClient{publishOut: make(chan transportmqtt.Message, 16)}
}

func (c *resetRecoveringClient) failNextConnect(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextError = err
}

func (c *resetRecoveringClient) Connect(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.nextError != nil {
		err := c.nextError
		c.nextError = nil
		return err
	}
	c.connected = true
	return nil
}

func (c *resetRecoveringClient) Disconnect(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connected = false
	return nil
}

func (c *resetRecoveringClient) Subscribe(_ context.Context, _ string, _ byte, handler func(transportmqtt.Message)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handler = handler
	return nil
}

func (c *resetRecoveringClient) Publish(_ context.Context, msg transportmqtt.Message) error {
	c.publishOut <- msg
	return nil
}

type failingTraceSink struct {
	err error
}

func (s failingTraceSink) RecordTraceEntry(trace.Entry) error {
	return s.err
}
