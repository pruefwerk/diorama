package controlapi

import (
	"diorama/internal/runtime"
	"fmt"
	"net/http"
	"strings"
)

func writeMetrics(w http.ResponseWriter, rt *runtime.Runtime) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")

	checks := rt.ReadinessChecks()
	snapshots := rt.GatewaySnapshots()
	cfg := rt.Config()

	fmt.Fprintln(w, "# HELP diorama_ready Simulator service readiness state.")
	fmt.Fprintln(w, "# TYPE diorama_ready gauge")
	fmt.Fprintf(w, "diorama_ready %d\n", boolMetric(checks.Ready))
	fmt.Fprintln(w, "# HELP diorama_gateways_total Configured virtual gateways.")
	fmt.Fprintln(w, "# TYPE diorama_gateways_total gauge")
	fmt.Fprintf(w, "diorama_gateways_total %d\n", len(cfg.Gateways))
	fmt.Fprintln(w, "# HELP diorama_devices_total Configured simulated devices.")
	fmt.Fprintln(w, "# TYPE diorama_devices_total gauge")
	fmt.Fprintf(w, "diorama_devices_total %d\n", len(cfg.Devices))
	fmt.Fprintln(w, "# HELP diorama_active_service_failures_total Active simulator service failures.")
	fmt.Fprintln(w, "# TYPE diorama_active_service_failures_total gauge")
	fmt.Fprintf(w, "diorama_active_service_failures_total %d\n", len(checks.ActiveServiceFailures))
	fmt.Fprintln(w, "# HELP diorama_gateway_mqtt_connected Gateway MQTT connection state.")
	fmt.Fprintln(w, "# TYPE diorama_gateway_mqtt_connected gauge")
	for _, snapshot := range snapshots {
		fmt.Fprintf(w, "diorama_gateway_mqtt_connected{gateway_id=\"%s\",lifecycle=\"%s\"} %d\n", escapeMetricLabel(snapshot.GatewayID), escapeMetricLabel(snapshot.Lifecycle), boolMetric(snapshot.MQTTConnected))
	}
	fmt.Fprintln(w, "# HELP diorama_gateway_connected_devices Gateway connected device count.")
	fmt.Fprintln(w, "# TYPE diorama_gateway_connected_devices gauge")
	for _, snapshot := range snapshots {
		fmt.Fprintf(w, "diorama_gateway_connected_devices{gateway_id=\"%s\",lifecycle=\"%s\"} %d\n", escapeMetricLabel(snapshot.GatewayID), escapeMetricLabel(snapshot.Lifecycle), snapshot.ConnectedDevices)
	}
}

func boolMetric(value bool) int {
	if value {
		return 1
	}
	return 0
}

func escapeMetricLabel(value string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`).Replace(value)
}
