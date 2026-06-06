//go:build integration

package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/docker/go-connections/nat"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"diorama/internal/config"
	"diorama/internal/core"
	transportmqtt "diorama/internal/transport/mqtt"
)

const defaultEMQXImage = "emqx:5.8.8"

func TestMVPGatewayScenariosWithPinnedOpenSourceEMQX(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	brokerURL := startEMQX(t, ctx, emqxOptions{})
	runMVPGatewayScenarios(t, ctx, brokerURL, transportmqtt.PahoClientOptions{})
}

func TestMVPGatewayScenariosWithAuthenticatedOpenSourceEMQX(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	mqttOptions := transportmqtt.PahoClientOptions{Username: "diorama", Password: "gateway-secret"}
	brokerURL := startEMQX(t, ctx, emqxOptions{Auth: &emqxAuthOptions{
		Username: mqttOptions.Username,
		Password: mqttOptions.Password,
	}})
	assertMQTTConnectFails(t, ctx, transportmqtt.NewPahoClient(brokerURL, "diorama-e2e-anonymous"))
	runMVPGatewayScenarios(t, ctx, brokerURL, mqttOptions)
}

func TestMVPGatewayScenariosWithTLSOpenSourceEMQX(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	tlsFiles := generateEMQXTLSFiles(t)
	brokerURL := startEMQX(t, ctx, emqxOptions{TLS: tlsFiles})

	runMVPGatewayScenarios(t, ctx, brokerURL, mqttOptionsWithTestCA(t, tlsFiles))
}

func TestMVPGatewayScenariosWithAuthenticatedTLSOpenSourceEMQX(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	tlsFiles := generateEMQXTLSFiles(t)
	mqttOptions := transportmqtt.PahoClientOptions{Username: "diorama", Password: "gateway-secret"}
	brokerURL := startEMQX(t, ctx, emqxOptions{
		Auth: &emqxAuthOptions{
			Username: mqttOptions.Username,
			Password: mqttOptions.Password,
		},
		TLS: tlsFiles,
	})

	anonymousTLS := mqttOptionsWithTestCA(t, tlsFiles)
	assertMQTTConnectFails(t, ctx, transportmqtt.NewPahoClientWithOptions(brokerURL, "diorama-e2e-anonymous-tls", anonymousTLS))

	authTLS := mqttOptionsWithTestCA(t, tlsFiles)
	authTLS.Username = mqttOptions.Username
	authTLS.Password = mqttOptions.Password
	runMVPGatewayScenarios(t, ctx, brokerURL, authTLS)
}

func runMVPGatewayScenarios(t *testing.T, ctx context.Context, brokerURL string, mqttOptions transportmqtt.PahoClientOptions) {
	t.Helper()
	cfg, err := config.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	cfg.MQTT.BrokerURL = brokerURL
	cfg.Runtime.Lifecycle.RebootDisconnectDelay.Duration = 150 * time.Millisecond
	cfg.Runtime.Lifecycle.RebootDuration.Duration = 150 * time.Millisecond
	scenario := mustMVPScenario(t, cfg)

	app, err := BuildFromConfig(cfg, "../..", WithMQTTClientFactory(func(_ string, clientID string, brokerURL string) transportmqtt.Client {
		return transportmqtt.NewPahoClientWithOptions(brokerURL, clientID, mqttOptions)
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Stop)
	waitForRuntimeReady(t, ctx, app)

	client := transportmqtt.NewPahoClientWithOptions(brokerURL, "diorama-e2e-test", mqttOptions)
	if err := client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.Disconnect(context.Background())
	})

	rawEventTopic := fmt.Sprintf("gateway/%s/events/meter-readings", scenario.GatewayID)
	rawEventMessages := make(chan transportmqtt.Message, 4)
	if err := client.Subscribe(ctx, rawEventTopic, 0, func(msg transportmqtt.Message) {
		rawEventMessages <- msg
	}); err != nil {
		t.Fatal(err)
	}

	commandMessages := make(chan transportmqtt.Message, 4)
	commandTopic := fmt.Sprintf("gateway/%s/commands/reboot", scenario.GatewayID)
	if err := client.Subscribe(ctx, commandTopic, 0, func(msg transportmqtt.Message) {
		commandMessages <- msg
	}); err != nil {
		t.Fatal(err)
	}

	requestID := "e2e"
	responseTopic := fmt.Sprintf("gateway/%s/responses/devices/%s", scenario.GatewayID, requestID)
	responses := make(chan transportmqtt.Message, 1)
	if err := client.Subscribe(ctx, responseTopic, 0, func(msg transportmqtt.Message) {
		responses <- msg
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("MVP-1 raw device event publish", func(t *testing.T) {
		err := app.TellGateway(ctx, scenario.GatewayID, core.Event{
			Kind:      core.EventDeviceEmissionDue,
			GatewayID: scenario.GatewayID,
			DeviceID:  scenario.DeviceID,
			Meta:      map[string]string{"emissionId": scenario.EmissionID},
		})
		if err != nil {
			t.Fatal(err)
		}

		msg := receiveMessage(t, ctx, rawEventMessages)
		assertRawEventMessage(t, msg, rawEventTopic, scenario.RawPayloads[0])

		err = app.TellGateway(ctx, scenario.GatewayID, core.Event{
			Kind:      core.EventDeviceEmissionDue,
			GatewayID: scenario.GatewayID,
			DeviceID:  scenario.DeviceID,
			Meta:      map[string]string{"emissionId": scenario.EmissionID},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertNoMessage(t, rawEventMessages, scenario.TurnaroundTime/2)

		time.Sleep(scenario.TurnaroundTime + 10*time.Millisecond)
		err = app.TellGateway(ctx, scenario.GatewayID, core.Event{
			Kind:      core.EventDeviceEmissionDue,
			GatewayID: scenario.GatewayID,
			DeviceID:  scenario.DeviceID,
			Meta:      map[string]string{"emissionId": scenario.EmissionID},
		})
		if err != nil {
			t.Fatal(err)
		}
		msg = receiveMessage(t, ctx, rawEventMessages)
		assertRawEventMessage(t, msg, rawEventTopic, scenario.RawPayloads[1])
	})

	t.Run("MVP-2 device list request", func(t *testing.T) {
		requestTopic := fmt.Sprintf("gateway/%s/requests/devices/%s", scenario.GatewayID, requestID)
		payload := []byte(`{"operation":"list","resource":"devices"}`)

		msg := publishUntilMessage(t, ctx, client, transportmqtt.Message{Topic: requestTopic, Payload: payload}, responses)
		if msg.Topic != responseTopic {
			t.Fatalf("unexpected device list response topic: %s", msg.Topic)
		}
		if msg.QoS != 0 || msg.Retain {
			t.Fatalf("unexpected device list MQTT flags: qos=%d retain=%v", msg.QoS, msg.Retain)
		}
		var response struct {
			Operation string `json:"operation"`
			Resource  string `json:"resource"`
			Status    string `json:"status"`
			Items     []struct {
				Manufacturer string `json:"manufacturer"`
				SerialNumber string `json:"serialNumber"`
				DeviceType   string `json:"deviceType"`
				Version      int    `json:"version"`
			} `json:"items"`
		}
		if err := json.Unmarshal(msg.Payload, &response); err != nil {
			t.Fatal(err)
		}
		if response.Operation != "list" || response.Resource != "devices" || response.Status != "ok" {
			t.Fatalf("unexpected device list response: %+v", response)
		}
		if len(response.Items) != 1 {
			t.Fatalf("expected one device, got %d", len(response.Items))
		}
		if response.Items[0].Manufacturer != scenario.Identity.Manufacturer ||
			response.Items[0].SerialNumber != scenario.Identity.SerialNumber ||
			response.Items[0].DeviceType != scenario.Identity.DeviceType ||
			response.Items[0].Version != scenario.Identity.Version {
			t.Fatalf("unexpected device projection: %+v", response.Items[0])
		}
	})

	t.Run("MVP-3 retained reboot command", func(t *testing.T) {
		msg := publishUntilEmptyPayloadMessage(t, ctx, client, transportmqtt.Message{Topic: commandTopic, Payload: []byte("1"), Retain: true}, commandMessages)
		if msg.Topic != commandTopic {
			t.Fatalf("unexpected command cleanup topic: %s", msg.Topic)
		}
		if len(msg.Payload) != 0 {
			t.Fatalf("expected retained command clear payload, got %q", msg.Payload)
		}
		waitForGatewayLifecycle(t, ctx, app, scenario.GatewayID, core.LifecycleRebooting)
		waitForGatewayLifecycle(t, ctx, app, scenario.GatewayID, core.LifecycleOffline)
		waitForGatewayLifecycle(t, ctx, app, scenario.GatewayID, core.LifecycleOnline)
	})
}

func mqttOptionsWithTestCA(t *testing.T, tlsFiles *emqxTLSOptions) transportmqtt.PahoClientOptions {
	t.Helper()

	dir := t.TempDir()
	caFile := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caFile, tlsFiles.CA, 0o600); err != nil {
		t.Fatal(err)
	}
	tlsConfig, err := transportmqtt.LoadTLSConfig(transportmqtt.TLSFiles{
		CAFile:     caFile,
		ServerName: tlsFiles.ServerName,
	})
	if err != nil {
		t.Fatal(err)
	}
	return transportmqtt.PahoClientOptions{TLSConfig: tlsConfig}
}

type mvpScenarioFixture struct {
	GatewayID      string
	DeviceID       string
	EmissionID     string
	Identity       config.DeviceIdentity
	TurnaroundTime time.Duration
	RawPayloads    [][]byte
}

func mustMVPScenario(t *testing.T, cfg config.Config) mvpScenarioFixture {
	t.Helper()

	var gatewayID string
	for _, scenario := range cfg.Scenarios {
		if scenario.ID != "mvp" {
			continue
		}
		if len(scenario.Gateways) != 1 {
			t.Fatalf("expected mvp scenario to reference one gateway, got %d", len(scenario.Gateways))
		}
		gatewayID = scenario.Gateways[0]
		break
	}
	if gatewayID == "" {
		t.Fatal("missing mvp scenario")
	}

	for _, binding := range cfg.Bindings {
		if binding.Gateway != gatewayID || !binding.Active || binding.Protocol != "meter-radio" {
			continue
		}
		for _, device := range cfg.Devices {
			if device.ID != binding.Device {
				continue
			}
			if device.Behavior.RawReplay == nil || len(device.Behavior.RawReplay.Emissions) == 0 {
				t.Fatalf("mvp device %q does not define raw replay emissions", device.ID)
			}
			emission := device.Behavior.RawReplay.Emissions[0]
			rawPayloads := parseHexStreamPayloads(t, emission.Stream.Content)
			if len(rawPayloads) < 2 {
				t.Fatalf("mvp emission %q must define at least two raw payloads", emission.ID)
			}
			return mvpScenarioFixture{
				GatewayID:      gatewayID,
				DeviceID:       device.ID,
				EmissionID:     emission.ID,
				Identity:       device.Identity,
				TurnaroundTime: device.Link.TurnaroundTime.Duration,
				RawPayloads:    rawPayloads,
			}
		}
	}
	t.Fatalf("mvp scenario gateway %q has no active meter-radio raw replay device", gatewayID)
	return mvpScenarioFixture{}
}

func parseHexStreamPayloads(t *testing.T, content string) [][]byte {
	t.Helper()

	payloads := [][]byte{}
	for _, line := range strings.Split(content, "\n") {
		line = strings.Join(strings.Fields(line), "")
		if line == "" {
			continue
		}
		payload, err := hex.DecodeString(line)
		if err != nil {
			t.Fatalf("invalid hex stream payload %q: %v", line, err)
		}
		payloads = append(payloads, payload)
	}
	return payloads
}

func assertRawEventMessage(t *testing.T, msg transportmqtt.Message, wantTopic string, wantPayload []byte) {
	t.Helper()

	if msg.Topic != wantTopic {
		t.Fatalf("unexpected raw event topic: %s", msg.Topic)
	}
	if !bytes.Equal(msg.Payload, wantPayload) {
		t.Fatalf("unexpected raw device event payload: %x", msg.Payload)
	}
	if msg.QoS != 0 || msg.Retain {
		t.Fatalf("unexpected raw event MQTT flags: qos=%d retain=%v", msg.QoS, msg.Retain)
	}
}

func assertNoMessage(t *testing.T, messages <-chan transportmqtt.Message, duration time.Duration) {
	t.Helper()

	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case msg := <-messages:
		t.Fatalf("unexpected MQTT message while device should be half-duplex busy: %+v", msg)
	case <-timer.C:
	}
}

func receiveMessage(t *testing.T, ctx context.Context, messages <-chan transportmqtt.Message) transportmqtt.Message {
	t.Helper()

	select {
	case msg := <-messages:
		return msg
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return transportmqtt.Message{}
}

func receiveMessageWithin(messages <-chan transportmqtt.Message, timeout time.Duration) (transportmqtt.Message, bool) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case msg := <-messages:
		return msg, true
	case <-timer.C:
		return transportmqtt.Message{}, false
	}
}

func publishUntilMessage(t *testing.T, ctx context.Context, client transportmqtt.Client, msg transportmqtt.Message, messages <-chan transportmqtt.Message) transportmqtt.Message {
	t.Helper()

	deadline, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		attemptCtx, attemptCancel := context.WithTimeout(deadline, 2*time.Second)
		err := client.Publish(attemptCtx, msg)
		attemptCancel()
		if err != nil {
			t.Fatal(err)
		}
		if received, ok := receiveMessageWithin(messages, 750*time.Millisecond); ok {
			return received
		}
		select {
		case <-ticker.C:
		case <-deadline.Done():
			t.Fatalf("timed out waiting for MQTT response on publish topic %s: %v", msg.Topic, deadline.Err())
		}
	}
}

func waitForGatewayLifecycle(t *testing.T, ctx context.Context, app *Runtime, gatewayID string, want core.LifecycleState) {
	t.Helper()

	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	for {
		if state := app.Gateway(gatewayID).State(); state.Lifecycle == want {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("gateway %s did not reach lifecycle %s: %v", gatewayID, want, ctx.Err())
		}
	}
}

func waitForRuntimeReady(t *testing.T, ctx context.Context, app *Runtime) {
	t.Helper()

	deadline, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		if checks := app.ReadinessChecks(); checks.Ready {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline.Done():
			t.Fatalf("runtime did not become ready: %+v", app.ReadinessChecks())
		}
	}
}

func receiveEmptyPayloadMessage(t *testing.T, ctx context.Context, messages <-chan transportmqtt.Message) transportmqtt.Message {
	t.Helper()

	for {
		msg := receiveMessage(t, ctx, messages)
		if len(msg.Payload) == 0 {
			return msg
		}
	}
}

func publishUntilEmptyPayloadMessage(t *testing.T, ctx context.Context, client transportmqtt.Client, msg transportmqtt.Message, messages <-chan transportmqtt.Message) transportmqtt.Message {
	t.Helper()

	deadline, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		attemptCtx, attemptCancel := context.WithTimeout(deadline, 2*time.Second)
		err := client.Publish(attemptCtx, msg)
		attemptCancel()
		if err != nil {
			t.Fatal(err)
		}
		for {
			received, ok := receiveMessageWithin(messages, 750*time.Millisecond)
			if !ok {
				break
			}
			if len(received.Payload) == 0 {
				return received
			}
		}
		select {
		case <-ticker.C:
		case <-deadline.Done():
			t.Fatalf("timed out waiting for retained command cleanup on topic %s: %v", msg.Topic, deadline.Err())
		}
	}
}

func assertMQTTConnectFails(t *testing.T, ctx context.Context, client transportmqtt.Client) {
	t.Helper()

	deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		attemptCtx, attemptCancel := context.WithTimeout(deadline, time.Second)
		err := client.Connect(attemptCtx)
		attemptCancel()
		if err != nil {
			return
		}
		_ = client.Disconnect(context.Background())

		select {
		case <-ticker.C:
		case <-deadline.Done():
			t.Fatal("anonymous MQTT client connected to authenticated broker")
		}
	}
}

type emqxOptions struct {
	Auth *emqxAuthOptions
	TLS  *emqxTLSOptions
}

type emqxAuthOptions struct {
	Username string
	Password string
}

type emqxTLSOptions struct {
	ServerName string
	CA         []byte
	Cert       []byte
	Key        []byte
}

func startEMQX(t *testing.T, ctx context.Context, options emqxOptions) (brokerURL string) {
	t.Helper()

	image := os.Getenv("DIORAMA_EMQX_IMAGE")
	if image == "" {
		image = defaultEMQXImage
	}
	defer func() {
		if r := recover(); r != nil {
			t.Skipf("skipping EMQX integration test because Docker/Testcontainers is unavailable: %v", r)
		}
	}()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: emqxContainerRequest(image, options),
		Started:          true,
	})
	if err != nil {
		t.Skipf("skipping EMQX integration test because Docker/Testcontainers is unavailable: %v", err)
	}
	t.Cleanup(func() {
		_ = container.Terminate(context.Background())
	})

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	portName := "1883/tcp"
	if options.TLS != nil {
		portName = "8883/tcp"
	}
	port, err := container.MappedPort(ctx, nat.Port(portName))
	if err != nil {
		t.Fatal(err)
	}
	if options.TLS != nil {
		brokerURL = fmt.Sprintf("ssl://%s:%s", host, port.Port())
	} else {
		brokerURL = fmt.Sprintf("tcp://%s:%s", host, port.Port())
	}
	readyOptions := transportmqtt.PahoClientOptions{}
	if options.Auth != nil {
		readyOptions.Username = options.Auth.Username
		readyOptions.Password = options.Auth.Password
	}
	if options.TLS != nil {
		readyOptions.TLSConfig = mqttOptionsWithTestCA(t, options.TLS).TLSConfig
	}
	waitForMQTTConnect(t, ctx, brokerURL, "diorama-e2e-ready", readyOptions)
	return brokerURL
}

func waitForMQTTConnect(t *testing.T, ctx context.Context, brokerURL string, clientID string, options transportmqtt.PahoClientOptions) {
	t.Helper()

	deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		attemptCtx, attemptCancel := context.WithTimeout(deadline, time.Second)
		client := transportmqtt.NewPahoClientWithOptions(brokerURL, clientID, options)
		err := client.Connect(attemptCtx)
		attemptCancel()
		if err == nil {
			_ = client.Disconnect(context.Background())
			return
		}

		select {
		case <-ticker.C:
		case <-deadline.Done():
			t.Fatalf("MQTT client could not connect to EMQX: %v", err)
		}
	}
}

func emqxContainerRequest(image string, options emqxOptions) testcontainers.ContainerRequest {
	env := map[string]string{
		"EMQX_LISTENERS__TCP__DEFAULT__ENABLE_AUTHN": "false",
	}
	var files []testcontainers.ContainerFile
	if options.Auth != nil {
		env = map[string]string{
			"EMQX_LISTENERS__TCP__DEFAULT__ENABLE_AUTHN":                     "true",
			"EMQX_AUTHENTICATION__1__ENABLE":                                 "true",
			"EMQX_AUTHENTICATION__1__MECHANISM":                              "password_based",
			"EMQX_AUTHENTICATION__1__BACKEND":                                "built_in_database",
			"EMQX_AUTHENTICATION__1__USER_ID_TYPE":                           "username",
			"EMQX_AUTHENTICATION__1__PASSWORD_HASH_ALGORITHM__NAME":          "plain",
			"EMQX_AUTHENTICATION__1__PASSWORD_HASH_ALGORITHM__SALT_POSITION": "disable",
			"EMQX_AUTHENTICATION__1__BOOTSTRAP_FILE":                         "/opt/emqx/etc/auth-built-in-db-bootstrap.csv",
			"EMQX_AUTHENTICATION__1__BOOTSTRAP_TYPE":                         "plain",
		}
		files = append(files, testcontainers.ContainerFile{
			Reader:            strings.NewReader(fmt.Sprintf("user_id,password,is_superuser\n%s,%s,true\n", options.Auth.Username, options.Auth.Password)),
			ContainerFilePath: "/opt/emqx/etc/auth-built-in-db-bootstrap.csv",
			FileMode:          0o644,
		})
	}
	exposedPorts := []string{"1883/tcp"}
	if options.TLS != nil {
		exposedPorts = append(exposedPorts, "8883/tcp")
		env["EMQX_LISTENERS__SSL__DEFAULT__BIND"] = `"0.0.0.0:8883"`
		env["EMQX_LISTENERS__SSL__DEFAULT__SSL_OPTIONS__CACERTFILE"] = "/opt/emqx/etc/certs/diorama-ca.pem"
		env["EMQX_LISTENERS__SSL__DEFAULT__SSL_OPTIONS__CERTFILE"] = "/opt/emqx/etc/certs/diorama-server.pem"
		env["EMQX_LISTENERS__SSL__DEFAULT__SSL_OPTIONS__KEYFILE"] = "/opt/emqx/etc/certs/diorama-server.key"
		env["EMQX_LISTENERS__SSL__DEFAULT__SSL_OPTIONS__VERIFY"] = "verify_none"
		env["EMQX_LISTENERS__SSL__DEFAULT__SSL_OPTIONS__FAIL_IF_NO_PEER_CERT"] = "false"
		files = append(files,
			testcontainers.ContainerFile{
				Reader:            bytes.NewReader(options.TLS.CA),
				ContainerFilePath: "/opt/emqx/etc/certs/diorama-ca.pem",
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            bytes.NewReader(options.TLS.Cert),
				ContainerFilePath: "/opt/emqx/etc/certs/diorama-server.pem",
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            bytes.NewReader(options.TLS.Key),
				ContainerFilePath: "/opt/emqx/etc/certs/diorama-server.key",
				FileMode:          0o644,
			},
		)
	}
	return testcontainers.ContainerRequest{
		Image:        image,
		ExposedPorts: exposedPorts,
		Env:          env,
		Files:        files,
		WaitingFor:   wait.ForListeningPort(nat.Port(exposedPorts[len(exposedPorts)-1])).WithStartupTimeout(time.Minute),
	}
}

func generateEMQXTLSFiles(t *testing.T) *emqxTLSOptions {
	t.Helper()

	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serverKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{Organization: []string{"Diorama Test CA"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	serverName := "emqx.test"
	serverTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{Organization: []string{"Diorama Test Broker"}},
		DNSNames:     []string{serverName},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, caTemplate, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return &emqxTLSOptions{
		ServerName: serverName,
		CA:         pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		Cert:       pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER}),
		Key:        pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(serverKey)}),
	}
}
