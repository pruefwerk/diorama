package core

import "time"

type EventKind string

const (
	EventMQTTMessageReceived EventKind = "mqtt.message.received"
	EventDeviceEmissionDue   EventKind = "device.emission.due"
	EventGatewayOnline       EventKind = "gateway.online"
	EventGatewayOffline      EventKind = "gateway.offline"
	EventGatewayReboot       EventKind = "gateway.reboot"
	EventGatewayRemove       EventKind = "gateway.remove"
)

type Event struct {
	ID        string
	Kind      EventKind
	Time      time.Time
	GatewayID string
	DeviceID  string

	Payload []byte
	MQTT    *MQTTEvent
	Reboot  *RebootRequest

	Meta       map[string]string
	Generation uint64
	Result     chan EventResult
}

type EventResult struct {
	Err error
}

type MQTTEvent struct {
	Topic  string
	QoS    byte
	Retain bool
}

type RebootRequest struct {
	Source       string
	AllowOffline bool
}
