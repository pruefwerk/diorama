package controlapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"diorama/internal/config"
	"diorama/internal/core"
	"diorama/internal/runtime"
	transportmqtt "diorama/internal/transport/mqtt"
)

func TestAssertionsRouteReturnsRuntimeAssertions(t *testing.T) {
	rt := runtime.New()
	rt.RecordAssertion(runtime.AssertionResult{
		AssertionID: "scenario:1",
		ScenarioID:  "scenario",
		Status:      "passed",
		Message:     "matched expected MQTT publish",
	})

	req := httptest.NewRequest(http.MethodGet, "/sim/assertions", nil)
	rec := httptest.NewRecorder()

	NewServer(rt).Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var response struct {
		Status string                    `json:"status"`
		Items  []runtime.AssertionResult `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Status != "ok" {
		t.Fatalf("response status = %q, want ok", response.Status)
	}
	if len(response.Items) != 1 || response.Items[0].AssertionID != "scenario:1" {
		t.Fatalf("unexpected assertions: %+v", response.Items)
	}
}

func TestControlAPIEnvelopeShape(t *testing.T) {
	rt := buildTestRuntime(t)
	server := NewServer(rt).Handler()

	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d, want %d", rec.Code, http.StatusOK)
	}
	var okResponse struct {
		Status string          `json:"status"`
		Items  json.RawMessage `json:"items"`
		Error  *APIError       `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &okResponse); err != nil {
		t.Fatal(err)
	}
	if okResponse.Status != "ok" || len(okResponse.Items) == 0 || okResponse.Error != nil {
		t.Fatalf("unexpected ok envelope: %+v", okResponse)
	}

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sim/gateways/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing gateway status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	var errorResponse struct {
		Status string           `json:"status"`
		Items  *json.RawMessage `json:"items"`
		Error  *APIError        `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errorResponse); err != nil {
		t.Fatal(err)
	}
	if errorResponse.Status != "error" || errorResponse.Items != nil || errorResponse.Error == nil || errorResponse.Error.Code != "unknown_gateway" {
		t.Fatalf("unexpected error envelope: %+v", errorResponse)
	}
}

func TestReadyzReturnsChecksWhenNotReady(t *testing.T) {
	rt := buildTestRuntime(t)
	rec := httptest.NewRecorder()

	NewServer(rt).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var response struct {
		Status string `json:"status"`
		Items  struct {
			Checks runtime.ReadinessChecks `json:"checks"`
		} `json:"items"`
		Error *APIError `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Status != "error" || response.Error == nil || response.Error.Code != "not_ready" {
		t.Fatalf("unexpected readyz envelope: %+v", response)
	}
	if response.Items.Checks.Ready || response.Items.Checks.ConfigLoaded != true {
		t.Fatalf("unexpected readyz checks: %+v", response.Items.Checks)
	}
}

func TestReadyzReturnsOKAfterStart(t *testing.T) {
	rt := buildTestRuntime(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)

	rec := httptest.NewRecorder()
	NewServer(rt).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var response struct {
		Status string `json:"status"`
		Items  struct {
			Checks runtime.ReadinessChecks `json:"checks"`
		} `json:"items"`
		Error *APIError `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Status != "ok" || response.Error != nil {
		t.Fatalf("unexpected readyz envelope: %+v", response)
	}
	if !response.Items.Checks.Ready || !response.Items.Checks.MQTTBrokerReachable || !response.Items.Checks.SchedulerStarted {
		t.Fatalf("unexpected readyz checks: %+v", response.Items.Checks)
	}
}

func TestMetricsRouteReturnsPrometheusText(t *testing.T) {
	rt := buildTestRuntime(t)
	server := NewServer(rt).Handler()

	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if contentType := rec.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/plain") {
		t.Fatalf("content type = %q, want text/plain", contentType)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"diorama_ready 0",
		"diorama_gateways_total 1",
		"diorama_devices_total 1",
		`diorama_gateway_mqtt_connected{gateway_id="gw-alpha-001",lifecycle="online"} 0`,
		`diorama_gateway_connected_devices{gateway_id="gw-alpha-001",lifecycle="online"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics body missing %q:\n%s", want, body)
		}
	}
}

func TestBearerTokenProtectsSimulationRoutes(t *testing.T) {
	rt := buildTestRuntime(t)
	server := NewServer(rt, WithBearerToken("secret")).Handler()

	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code == http.StatusUnauthorized {
			t.Fatalf("%s should remain unauthenticated", path)
		}
	}

	for _, tt := range []struct {
		name          string
		authorization string
		want          int
	}{
		{name: "missing", want: http.StatusUnauthorized},
		{name: "wrong", authorization: "Bearer wrong", want: http.StatusUnauthorized},
		{name: "valid", authorization: "Bearer secret", want: http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/sim/gateways", nil)
			if tt.authorization != "" {
				req.Header.Set("Authorization", tt.authorization)
			}
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
			if rec.Code == http.StatusUnauthorized {
				var response ResponseEnvelope
				if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				if response.Status != "error" || response.Error == nil || response.Error.Code != "unauthorized" {
					t.Fatalf("unexpected auth error envelope: %+v", response)
				}
			}
		})
	}
}

func TestGatewayRoutes(t *testing.T) {
	rt := buildTestRuntime(t)
	server := NewServer(rt).Handler()

	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sim/gateways", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want %d", rec.Code, http.StatusOK)
	}

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sim/gateways/gw-alpha-001", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, want %d", rec.Code, http.StatusOK)
	}
	var response struct {
		Status string                  `json:"status"`
		Items  runtime.GatewaySnapshot `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Items.GatewayID != "gw-alpha-001" || response.Items.Lifecycle != string(core.LifecycleOnline) {
		t.Fatalf("unexpected gateway snapshot: %+v", response.Items)
	}
	if len(response.Items.DeviceGroups) != 1 {
		t.Fatalf("device groups = %d, want 1", len(response.Items.DeviceGroups))
	}
	if response.Items.DeviceGroups[0].Duplex != "half" {
		t.Fatalf("device group duplex = %q, want half", response.Items.DeviceGroups[0].Duplex)
	}

	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	items := raw["items"].(map[string]any)
	group := items["deviceGroups"].([]any)[0].(map[string]any)
	for _, field := range []string{"protocol", "mode", "duplex", "count"} {
		if _, ok := group[field]; !ok {
			t.Fatalf("device group JSON missing %q in %+v", field, group)
		}
	}

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sim/gateways/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	var missing struct {
		Status string                   `json:"status"`
		Items  *runtime.GatewaySnapshot `json:"items"`
		Error  *APIError                `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &missing); err != nil {
		t.Fatal(err)
	}
	if missing.Items != nil || missing.Error == nil {
		t.Fatalf("unexpected error envelope: %+v", missing)
	}
}

func TestGatewayLifecycleRoutes(t *testing.T) {
	rt := buildTestRuntime(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)

	server := NewServer(rt).Handler()
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/offline", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("offline status = %d, want %d", rec.Code, http.StatusOK)
	}
	var offlineResponse struct {
		Status string                  `json:"status"`
		Items  runtime.GatewaySnapshot `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &offlineResponse); err != nil {
		t.Fatal(err)
	}
	if offlineResponse.Items.Lifecycle != string(core.LifecycleOffline) {
		t.Fatalf("offline response lifecycle = %q, want offline", offlineResponse.Items.Lifecycle)
	}
	waitGatewayLifecycle(t, rt, core.LifecycleOffline)

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/online", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("online status = %d, want %d", rec.Code, http.StatusOK)
	}
	var onlineResponse struct {
		Status string                  `json:"status"`
		Items  runtime.GatewaySnapshot `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &onlineResponse); err != nil {
		t.Fatal(err)
	}
	if onlineResponse.Items.Lifecycle != string(core.LifecycleOnline) {
		t.Fatalf("online response lifecycle = %q, want online", onlineResponse.Items.Lifecycle)
	}
	waitGatewayLifecycle(t, rt, core.LifecycleOnline)
}

func TestGatewayLifecycleRoutesRequireRunningRuntime(t *testing.T) {
	rt := buildTestRuntime(t)
	server := NewServer(rt).Handler()

	for _, path := range []string{
		"/sim/gateways/gw-alpha-001/online",
		"/sim/gateways/gw-alpha-001/offline",
		"/sim/gateways/gw-alpha-001/remove",
		"/sim/gateways/gw-alpha-001/reboot",
	} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
		if rec.Code != http.StatusConflict {
			t.Fatalf("%s before start status = %d, want %d", path, rec.Code, http.StatusConflict)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	rt.Stop()

	for _, path := range []string{
		"/sim/gateways/gw-alpha-001/online",
		"/sim/gateways/gw-alpha-001/offline",
		"/sim/gateways/gw-alpha-001/remove",
		"/sim/gateways/gw-alpha-001/reboot",
	} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
		if rec.Code != http.StatusConflict {
			t.Fatalf("%s after stop status = %d, want %d", path, rec.Code, http.StatusConflict)
		}
	}
}

func TestReadOnlyRoutesWorkAfterRuntimeStop(t *testing.T) {
	rt := buildTestRuntime(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	rt.Stop()

	server := NewServer(rt).Handler()
	tests := []struct {
		path string
		want int
	}{
		{path: "/healthz", want: http.StatusOK},
		{path: "/readyz", want: http.StatusServiceUnavailable},
		{path: "/sim/gateways", want: http.StatusOK},
		{path: "/sim/journal", want: http.StatusOK},
		{path: "/sim/assertions", want: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != tt.want {
				t.Fatalf("%s after stop status = %d, want %d", tt.path, rec.Code, tt.want)
			}
		})
	}
}

func TestGatewayLifecycleIdempotencyIsTraced(t *testing.T) {
	rt := buildTestRuntime(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)

	server := NewServer(rt).Handler()
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/online", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("online status = %d, want %d", rec.Code, http.StatusOK)
	}
	waitTraceReason(t, rt, "idempotent_noop")

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/offline", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("offline status = %d, want %d", rec.Code, http.StatusOK)
	}
	waitGatewayLifecycle(t, rt, core.LifecycleOffline)

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/offline", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("offline idempotent status = %d, want %d", rec.Code, http.StatusOK)
	}
	waitTraceReason(t, rt, "idempotent_noop")
}

func TestGatewayOnlineRouteRequiresMQTTConnection(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := &controlRecoveringClient{}
	rt, err := runtime.BuildFromConfig(cfg, "../..", runtime.WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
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
	t.Cleanup(rt.Stop)

	server := NewServer(rt).Handler()
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/offline", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("offline status = %d, want %d", rec.Code, http.StatusOK)
	}
	waitGatewayLifecycle(t, rt, core.LifecycleOffline)

	client.failNextConnect(errors.New("mqtt unavailable"))
	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/online", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("online status = %d, want %d", rec.Code, http.StatusConflict)
	}
	snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
	if !ok || snapshot.Lifecycle != string(core.LifecycleOnline) || snapshot.MQTTConnected {
		t.Fatalf("gateway after failed online = %+v, want online lifecycle without MQTT connection", snapshot)
	}

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var readyz struct {
		Items struct {
			Checks runtime.ReadinessChecks `json:"checks"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &readyz); err != nil {
		t.Fatal(err)
	}
	hasMQTTDetail := false
	for _, failure := range readyz.Items.Checks.ActiveFailureDetails {
		if failure.Source == "mqtt" && failure.GatewayID == "gw-alpha-001" && failure.Message == "mqtt unavailable" {
			hasMQTTDetail = true
		}
	}
	if !hasMQTTDetail {
		t.Fatalf("active failure details = %+v, want structured MQTT failure", readyz.Items.Checks.ActiveFailureDetails)
	}
}

func TestGatewayOfflineRouteReportsDisconnectFailure(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := &controlRecoveringClient{}
	rt, err := runtime.BuildFromConfig(cfg, "../..", runtime.WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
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
	t.Cleanup(rt.Stop)

	client.failNextDisconnect(errors.New("mqtt disconnect failed"))
	rec := httptest.NewRecorder()
	NewServer(rt).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/offline", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("offline status = %d, want %d", rec.Code, http.StatusConflict)
	}
	snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
	if !ok || snapshot.Lifecycle != string(core.LifecycleOnline) || !snapshot.MQTTConnected {
		t.Fatalf("gateway after failed offline = %+v, want online and connected", snapshot)
	}
}

func TestGatewayRebootStatusRules(t *testing.T) {
	rt := buildTestRuntime(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)

	server := NewServer(rt).Handler()
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/reboot", nil))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("reboot status = %d, want %d", rec.Code, http.StatusAccepted)
	}
	waitGatewayLifecycle(t, rt, core.LifecycleRebooting)

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/reboot", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("rebooting status = %d, want %d", rec.Code, http.StatusConflict)
	}
}

func TestGatewayRebootRouteReportsDisconnectFailure(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	client := &controlRecoveringClient{}
	rt, err := runtime.BuildFromConfig(cfg, "../..", runtime.WithMQTTClientFactory(func(_ string, _ string, _ string) transportmqtt.Client {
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
	t.Cleanup(rt.Stop)

	client.failNextDisconnect(errors.New("mqtt disconnect failed"))
	rec := httptest.NewRecorder()
	NewServer(rt).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/reboot", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("reboot status = %d, want %d", rec.Code, http.StatusConflict)
	}
	checks := rt.ReadinessChecks()
	if checks.Ready || len(checks.ActiveServiceFailures) == 0 {
		t.Fatalf("readiness after failed reboot = %+v, want active service failure", checks)
	}
	snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
	if !ok || snapshot.Lifecycle != string(core.LifecycleOnline) || !snapshot.MQTTConnected {
		t.Fatalf("gateway after failed reboot = %+v, want online and connected", snapshot)
	}
}

func TestGatewayRebootOfflineConflictAndAllowedMode(t *testing.T) {
	rt := buildTestRuntime(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)

	server := NewServer(rt).Handler()
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/offline", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("offline status = %d, want %d", rec.Code, http.StatusOK)
	}
	waitGatewayLifecycle(t, rt, core.LifecycleOffline)

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/reboot", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("offline reboot status = %d, want %d", rec.Code, http.StatusConflict)
	}

	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateways[0].Lifecycle.InitialState = string(core.LifecycleOffline)
	cfg.Runtime.Control.AllowOfflineReboot = true
	allowed, err := runtime.BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	allowedCtx, allowedCancel := context.WithCancel(context.Background())
	defer allowedCancel()
	if err := allowed.Start(allowedCtx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(allowed.Stop)
	allowedServer := NewServer(allowed).Handler()
	rec = httptest.NewRecorder()
	allowedServer.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/reboot", nil))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("allowed offline reboot status = %d, want %d", rec.Code, http.StatusAccepted)
	}
}

func TestGatewayRebootRemovedReturnsGone(t *testing.T) {
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Gateways[0].Lifecycle.InitialState = string(core.LifecycleRemoved)
	rt, err := runtime.BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)

	server := NewServer(rt).Handler()
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/reboot", nil))
	if rec.Code != http.StatusGone {
		t.Fatalf("removed reboot status = %d, want %d", rec.Code, http.StatusGone)
	}
}

func TestGatewayRemoveLifecycleRoute(t *testing.T) {
	rt := buildTestRuntime(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)

	server := NewServer(rt).Handler()
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/remove", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("remove status = %d, want %d", rec.Code, http.StatusOK)
	}
	waitGatewayLifecycle(t, rt, core.LifecycleRemoved)

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/online", nil))
	if rec.Code != http.StatusGone {
		t.Fatalf("online after remove status = %d, want %d", rec.Code, http.StatusGone)
	}

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/offline", nil))
	if rec.Code != http.StatusGone {
		t.Fatalf("offline after remove status = %d, want %d", rec.Code, http.StatusGone)
	}

	rec = httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sim/gateways/gw-alpha-001/remove", nil))
	if rec.Code != http.StatusGone {
		t.Fatalf("second remove status = %d, want %d", rec.Code, http.StatusGone)
	}
}

func buildTestRuntime(t *testing.T) *runtime.Runtime {
	t.Helper()

	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := runtime.BuildFromConfig(cfg, "../..")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func waitTraceReason(t *testing.T, rt *runtime.Runtime, reason string) {
	t.Helper()

	deadline := time.After(time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		for _, entry := range rt.Trace().Entries() {
			if entry.Reason == reason {
				return
			}
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("trace did not contain %q", reason)
		}
	}
}

func waitGatewayLifecycle(t *testing.T, rt *runtime.Runtime, want core.LifecycleState) {
	t.Helper()

	deadline := time.After(time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		snapshot, ok := rt.GatewaySnapshot("gw-alpha-001")
		if ok && snapshot.Lifecycle == string(want) {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("gateway did not reach lifecycle %s", want)
		}
	}
}

type controlRecoveringClient struct {
	connectErr    error
	disconnectErr error
	handler       func(transportmqtt.Message)
}

func (c *controlRecoveringClient) failNextConnect(err error) {
	c.connectErr = err
}

func (c *controlRecoveringClient) failNextDisconnect(err error) {
	c.disconnectErr = err
}

func (c *controlRecoveringClient) Connect(context.Context) error {
	if c.connectErr != nil {
		err := c.connectErr
		c.connectErr = nil
		return err
	}
	return nil
}

func (c *controlRecoveringClient) Disconnect(context.Context) error {
	if c.disconnectErr != nil {
		err := c.disconnectErr
		c.disconnectErr = nil
		return err
	}
	return nil
}

func (c *controlRecoveringClient) Subscribe(_ context.Context, _ string, _ byte, handler func(transportmqtt.Message)) error {
	c.handler = handler
	return nil
}

func (c *controlRecoveringClient) Publish(context.Context, transportmqtt.Message) error {
	return nil
}
