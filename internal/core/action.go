package core

import "time"

type ActionKind string

const (
	ActionMQTTPublish    ActionKind = "mqtt.publish"
	ActionMQTTConnect    ActionKind = "mqtt.connect"
	ActionMQTTDisconnect ActionKind = "mqtt.disconnect"
	ActionLifecycleSet   ActionKind = "lifecycle.set"
	ActionSchedule       ActionKind = "schedule"
	ActionStartEmitters  ActionKind = "emitters.start"
	ActionStopEmitters   ActionKind = "emitters.stop"
	ActionTrace          ActionKind = "trace"
)

type Action struct {
	Kind      ActionKind
	GatewayID string
	DeviceID  string
	Payload   any
	Meta      map[string]string
}

type MQTTPublish struct {
	Topic   string
	Payload []byte
	QoS     byte
	Retain  bool
}

type Schedule struct {
	Delay time.Duration
	Event Event
}

type LifecycleState string

const (
	LifecycleOffline   LifecycleState = "offline"
	LifecycleOnline    LifecycleState = "online"
	LifecycleRebooting LifecycleState = "rebooting"
	LifecycleRemoved   LifecycleState = "removed"
)
