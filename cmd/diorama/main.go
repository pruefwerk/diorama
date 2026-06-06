package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"diorama/internal/config"
	"diorama/internal/controlapi"
	"diorama/internal/mqtttelemetry"
	"diorama/internal/runtime"
	"diorama/internal/scenario"
	"diorama/internal/simruntime"
	"diorama/internal/transcript"
	transportmqtt "diorama/internal/transport/mqtt"
	"diorama/internal/v01"
	"gopkg.in/yaml.v3"
)

func main() {
	if len(os.Args) > 1 {
		runCommand(os.Args[1:])
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, configRoot, err := config.LoadFromEnvWithRoot()
	if err != nil {
		log.Fatal(err)
	}
	applyEnvOverrides(&cfg)
	if err := config.ValidateWithRoot(&cfg, configRoot); err != nil {
		log.Fatal(err)
	}
	mqttOptions, err := mqttClientOptionsFromConfig(cfg.MQTT, configRoot)
	if err != nil {
		log.Fatal(err)
	}

	buildOptions := []runtime.BuildOption{
		runtime.WithMQTTClientFactory(func(_ string, clientID string, brokerURL string) transportmqtt.Client {
			return transportmqtt.NewPahoClientWithOptions(brokerURL, clientID, mqttOptions)
		}),
	}
	if cfg.Runtime.SQLite.Enabled {
		buildOptions = append(buildOptions, runtime.WithSQLitePath(cfg.Runtime.SQLite.Path))
	}
	app, err := runtime.BuildFromConfig(cfg, configRoot, buildOptions...)
	if err != nil {
		log.Fatal(err)
	}
	if err := app.Bootstrap(); err != nil {
		log.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		log.Fatal(err)
	}

	addr := os.Getenv("DIORAMA_CONTROL_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	serverOptions := controlAPIOptionsFromEnv()
	server := &http.Server{Addr: addr, Handler: controlapi.NewServer(app, serverOptions...).Handler()}
	go func() {
		log.Printf("diorama control API listening on %s", addr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("control API error: %v", err)
			app.Stop()
		}
	}()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("control API shutdown error: %v", err)
		}
	}()

	logStartupInventory(app)
	log.Printf("diorama started with %d gateway(s), %d device(s)", len(app.Config().Gateways), len(app.Config().Devices))
	app.Wait()
}

func runCommand(args []string) {
	if len(args) < 2 {
		usageAndExit()
	}
	switch args[0] {
	case "validate":
		if len(args) != 2 {
			usageAndExit()
		}
		if err := validateScenario(args[1]); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s is valid\n", args[1])
	case "run":
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		if err := runScenario(ctx, args[1:]); err != nil {
			log.Fatal(err)
		}
	default:
		usageAndExit()
	}
}

type runOverrides struct {
	mqttBroker     string
	transcriptPath string
	clockMode      string
	duration       string
}

func parseRunConfig(args []string) (v01.Config, error) {
	overrides, path, err := parseRunArgs(args)
	if err != nil {
		return v01.Config{}, err
	}
	return loadV01Config(path, overrides)
}

func parseRunArgs(args []string) (runOverrides, string, error) {
	overrides := runOverrides{}
	var configPath string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "" {
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			if configPath != "" {
				return runOverrides{}, "", fmt.Errorf("run requires exactly one config file")
			}
			configPath = arg
			continue
		}
		name, value, hasValue := strings.Cut(arg, "=")
		if !hasValue {
			i++
			if i >= len(args) {
				return runOverrides{}, "", fmt.Errorf("%s requires a value", name)
			}
			value = args[i]
		}
		switch name {
		case "--mqtt":
			overrides.mqttBroker = value
		case "--transcript":
			overrides.transcriptPath = value
		case "--clock":
			overrides.clockMode = value
		case "--duration":
			overrides.duration = value
		default:
			return runOverrides{}, "", fmt.Errorf("unknown run flag %s", name)
		}
	}
	if configPath == "" {
		return runOverrides{}, "", fmt.Errorf("run requires exactly one config file")
	}
	return overrides, configPath, nil
}

func runScenario(ctx context.Context, args []string) error {
	overrides, path, err := parseRunArgs(args)
	if err != nil {
		return err
	}
	version, err := loadScenarioVersion(path)
	if err != nil {
		return err
	}
	switch version {
	case v01.Version:
		cfg, err := loadV01Config(path, overrides)
		if err != nil {
			return err
		}
		return v01.NewRunner(cfg, v01.RunOptions{}).Run(ctx)
	case scenario.VersionV02:
		return runV02Plan(ctx, path, overrides)
	default:
		return fmt.Errorf("unsupported scenario version %q", version)
	}
}

func validateScenario(path string) error {
	version, err := loadScenarioVersion(path)
	if err != nil {
		return err
	}
	switch version {
	case v01.Version:
		_, err := loadV01Config(path, runOverrides{})
		return err
	case scenario.VersionV02:
		_, diagnostics := scenario.LoadPlan(path)
		if diagnostics.HasErrors() {
			return diagnostics
		}
		return nil
	default:
		return fmt.Errorf("unsupported scenario version %q", version)
	}
}

func runV02Plan(ctx context.Context, path string, overrides runOverrides) error {
	plan, diagnostics := scenario.LoadPlan(path)
	if diagnostics.HasErrors() {
		return diagnostics
	}
	if overrides.clockMode != "" {
		mode := scenario.ClockMode(overrides.clockMode)
		switch mode {
		case scenario.ClockModeFixedTick, scenario.ClockModeFast, scenario.ClockModeRealTime:
			plan.Runtime.Clock.Mode = mode
		default:
			return fmt.Errorf("unsupported clock mode %q", overrides.clockMode)
		}
	}
	if overrides.duration != "" {
		duration, err := time.ParseDuration(overrides.duration)
		if err != nil {
			return fmt.Errorf("invalid duration %q: %w", overrides.duration, err)
		}
		plan.Runtime.Duration = duration
	}
	transcriptPath := overrides.transcriptPath
	if transcriptPath == "" {
		transcriptPath = defaultTranscriptPath(path)
	}
	writer, closeWriter, err := transcriptWriter(transcriptPath)
	if err != nil {
		return err
	}
	defer closeWriter()
	var observers []simruntime.Observer
	if plan.MQTT.Enabled {
		publisher := mqtttelemetry.NewPublisher(plan, transportmqtt.NewPahoClient(plan.MQTT.Broker, plan.MQTT.ClientID))
		if err := publisher.Connect(ctx); err != nil {
			return err
		}
		defer func() {
			_ = publisher.Disconnect(context.Background())
		}()
		observers = append(observers, publisher)
	}
	return (&simruntime.Runtime{Plan: plan, Transcript: writer, Observers: observers}).Run(ctx)
}

func loadScenarioVersion(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var header struct {
		Version string `yaml:"version"`
	}
	if err := yaml.NewDecoder(f).Decode(&header); err != nil {
		return "", err
	}
	if header.Version == "" {
		return "", fmt.Errorf("scenario version is required")
	}
	return header.Version, nil
}

func defaultTranscriptPath(configPath string) string {
	base := strings.TrimSuffix(filepath.Base(configPath), filepath.Ext(configPath))
	return filepath.Join("out", base+".transcript.jsonl")
}

func transcriptWriter(path string) (transcript.Writer, func(), error) {
	if path == "-" {
		return transcript.NewJSONLWriter(os.Stdout), func() {}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, err
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, nil, err
	}
	return transcript.NewJSONLWriter(f), func() {
		if err := f.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "transcript close error: %v\n", err)
		}
	}, nil
}

func loadV01Config(path string, overrides runOverrides) (v01.Config, error) {
	cfg, err := v01.LoadFile(path)
	if err != nil {
		return v01.Config{}, err
	}
	if overrides.mqttBroker != "" {
		cfg.MQTT.Broker = overrides.mqttBroker
	}
	if overrides.transcriptPath != "" {
		cfg.Transcript.Path = overrides.transcriptPath
	}
	if err := v01.Validate(cfg); err != nil {
		return v01.Config{}, err
	}
	return cfg, nil
}

func usageAndExit() {
	fmt.Fprintln(os.Stderr, "usage: diorama run [--mqtt tcp://host:1883] [--clock fast] [--duration 30s] [--transcript out.jsonl] <config.yaml> | diorama validate <config.yaml>")
	os.Exit(2)
}

func controlAPIOptionsFromEnv() []controlapi.Option {
	if token := os.Getenv("DIORAMA_CONTROL_BEARER_TOKEN"); token != "" {
		return []controlapi.Option{controlapi.WithBearerToken(token)}
	}
	return nil
}

func applyEnvOverrides(cfg *config.Config) {
	if brokerURL := os.Getenv("DIORAMA_MQTT_BROKER_URL"); brokerURL != "" {
		cfg.MQTT.BrokerURL = brokerURL
	}
	if username := os.Getenv("DIORAMA_MQTT_USERNAME"); username != "" {
		cfg.MQTT.Auth.Username = username
	}
	if password := os.Getenv("DIORAMA_MQTT_PASSWORD"); password != "" {
		cfg.MQTT.Auth.Password = password
	}
	if enabled, ok := envBool("DIORAMA_MQTT_TLS_ENABLED"); ok {
		cfg.MQTT.TLS.Enabled = enabled
	}
	if caFile := os.Getenv("DIORAMA_MQTT_TLS_CA_FILE"); caFile != "" {
		cfg.MQTT.TLS.CAFile = caFile
	}
	if certFile := os.Getenv("DIORAMA_MQTT_TLS_CERT_FILE"); certFile != "" {
		cfg.MQTT.TLS.CertFile = certFile
	}
	if keyFile := os.Getenv("DIORAMA_MQTT_TLS_KEY_FILE"); keyFile != "" {
		cfg.MQTT.TLS.KeyFile = keyFile
	}
	if serverName := os.Getenv("DIORAMA_MQTT_TLS_SERVER_NAME"); serverName != "" {
		cfg.MQTT.TLS.ServerName = serverName
	}
	if insecureSkipVerify, ok := envBool("DIORAMA_MQTT_TLS_INSECURE_SKIP_VERIFY"); ok {
		cfg.MQTT.TLS.InsecureSkipVerify = insecureSkipVerify
	}
	if sqlitePath := os.Getenv("DIORAMA_SQLITE_PATH"); sqlitePath != "" {
		cfg.Runtime.SQLite.Enabled = true
		cfg.Runtime.SQLite.Path = sqlitePath
	}
}

func envBool(name string) (bool, bool) {
	value, ok := os.LookupEnv(name)
	if !ok || value == "" {
		return false, false
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		log.Fatalf("invalid boolean environment variable %s=%q", name, value)
	}
	return parsed, true
}

func mqttClientOptionsFromConfig(mqtt config.MQTTConfig, configRoot string) (transportmqtt.PahoClientOptions, error) {
	options := transportmqtt.PahoClientOptions{
		Username: mqtt.Auth.Username,
		Password: mqtt.Auth.Password,
	}
	if !mqtt.TLS.Enabled &&
		mqtt.TLS.CAFile == "" &&
		mqtt.TLS.CertFile == "" &&
		mqtt.TLS.KeyFile == "" &&
		mqtt.TLS.ServerName == "" &&
		!mqtt.TLS.InsecureSkipVerify {
		return options, nil
	}
	tlsConfig, err := transportmqtt.LoadTLSConfig(transportmqtt.TLSFiles{
		CAFile:             resolveOptionalMQTTTLSFile(configRoot, mqtt.TLS.CAFile),
		CertFile:           resolveOptionalMQTTTLSFile(configRoot, mqtt.TLS.CertFile),
		KeyFile:            resolveOptionalMQTTTLSFile(configRoot, mqtt.TLS.KeyFile),
		ServerName:         mqtt.TLS.ServerName,
		InsecureSkipVerify: mqtt.TLS.InsecureSkipVerify,
	})
	if err != nil {
		return options, err
	}
	options.TLSConfig = tlsConfig
	return options, nil
}

func resolveOptionalMQTTTLSFile(configRoot string, path string) string {
	if path == "" {
		return ""
	}
	return config.ResolveMQTTTLSFile(configRoot, path)
}

func logStartupInventory(app *runtime.Runtime) {
	for _, gw := range app.Inventory() {
		log.Print(formatStartupInventoryLine(gw))
	}
}

func formatStartupInventoryLine(gw runtime.InventoryGateway) string {
	return fmt.Sprintf(
		"virtual gateway gatewayId=%s identifier=%s connectedDevices=%d deviceGroups=%s lifecycle=%s",
		gw.GatewayID,
		gw.Identifier,
		gw.ConnectedDevices,
		formatDeviceGroups(gw.DeviceGroups),
		gw.Lifecycle,
	)
}

func formatDeviceGroups(groups []runtime.InventoryDeviceGroup) string {
	if len(groups) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(groups))
	for _, group := range groups {
		parts = append(parts, fmt.Sprintf("%s/%s/%s=%d", group.Protocol, group.Mode, group.Duplex, group.Count))
	}
	return strings.Join(parts, ",")
}
