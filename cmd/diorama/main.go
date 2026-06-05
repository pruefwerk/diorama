package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"diorama/internal/config"
	"diorama/internal/controlapi"
	"diorama/internal/runtime"
	transportmqtt "diorama/internal/transport/mqtt"
	"diorama/internal/v01"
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
		if _, err := loadV01Config(args[1], runOverrides{}); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s is valid\n", args[1])
	case "run":
		cfg, err := parseRunConfig(args[1:])
		if err != nil {
			log.Fatal(err)
		}
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		if err := v01.NewRunner(cfg, v01.RunOptions{}).Run(ctx); err != nil {
			log.Fatal(err)
		}
	default:
		usageAndExit()
	}
}

type runOverrides struct {
	mqttBroker     string
	transcriptPath string
}

func parseRunConfig(args []string) (v01.Config, error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	overrides := runOverrides{}
	fs.StringVar(&overrides.mqttBroker, "mqtt", "", "override mqtt.broker")
	fs.StringVar(&overrides.transcriptPath, "transcript", "", "override transcript.path")
	if err := fs.Parse(args); err != nil {
		return v01.Config{}, err
	}
	if fs.NArg() != 1 {
		return v01.Config{}, fmt.Errorf("run requires exactly one config file")
	}
	return loadV01Config(fs.Arg(0), overrides)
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
	fmt.Fprintln(os.Stderr, "usage: diorama run [--mqtt tcp://host:1883] [--transcript out.jsonl] <config.yaml> | diorama validate <config.yaml>")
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
