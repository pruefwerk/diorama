package gateway

import (
	"context"

	"diorama/internal/core"
)

func (g *Actor) handleCommand(_ context.Context, event core.Event, command string) ([]core.Action, error) {
	if !g.isOnlineAndConnected() {
		g.trace.RecordIgnored(event, "mqtt_undelivered_offline")
		return nil, nil
	}
	if len(event.Payload) == 0 {
		g.trace.RecordIgnored(event, "empty_command_payload")
		return nil, nil
	}
	switch command {
	case "reboot":
		return g.acceptMQTTReboot(event), nil
	default:
		g.trace.RecordIgnored(event, "unsupported_command_mvp")
		return nil, nil
	}
}

func (g *Actor) acceptMQTTReboot(event core.Event) []core.Action {
	actions := []core.Action{publishAction(g.id, core.MQTTPublish{Topic: event.MQTT.Topic, Payload: []byte{}, QoS: 0, Retain: true})}
	return append(actions, g.buildLifecycleRebootActions()...)
}

func (g *Actor) acceptControlReboot(req core.RebootRequest) []core.Action {
	if g.State().Lifecycle != core.LifecycleOnline && !req.AllowOffline {
		return []core.Action{traceAction("control_reboot_rejected_not_online")}
	}
	return g.buildLifecycleRebootActions()
}
