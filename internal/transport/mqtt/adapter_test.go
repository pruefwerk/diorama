package mqtt

import (
	"context"
	"errors"
	"testing"

	"diorama/internal/core"
)

func TestAdapterRejectsUnknownGateway(t *testing.T) {
	adapter := NewAdapter()
	ctx := context.Background()

	if err := adapter.Connect(ctx, "missing"); !errors.Is(err, core.ErrUnknownGateway) {
		t.Fatalf("Connect unknown gateway = %v, want %v", err, core.ErrUnknownGateway)
	}
	if err := adapter.Disconnect(ctx, "missing"); !errors.Is(err, core.ErrUnknownGateway) {
		t.Fatalf("Disconnect unknown gateway = %v, want %v", err, core.ErrUnknownGateway)
	}
	if err := adapter.Publish(ctx, "missing", core.MQTTPublish{Topic: "gateway/missing/events"}); !errors.Is(err, core.ErrUnknownGateway) {
		t.Fatalf("Publish unknown gateway = %v, want %v", err, core.ErrUnknownGateway)
	}
}

func TestAdapterDisconnectAllReturnsJoinedErrors(t *testing.T) {
	errA := errors.New("disconnect a failed")
	errB := errors.New("disconnect b failed")
	adapter := NewAdapter()
	sessionA := NewGatewaySession("gw-a", "client-a", &countingClient{disconnectErr: errA}, nil)
	sessionB := NewGatewaySession("gw-b", "client-b", &countingClient{disconnectErr: errB}, nil)
	adapter.Register(sessionA)
	adapter.Register(sessionB)

	if err := sessionA.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := sessionB.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	err := adapter.DisconnectAll(context.Background())
	if !errors.Is(err, errA) || !errors.Is(err, errB) {
		t.Fatalf("DisconnectAll() = %v, want joined errors %v and %v", err, errA, errB)
	}
	if !sessionA.Connected() || !sessionB.Connected() {
		t.Fatalf("sessions should remain connected after failed DisconnectAll")
	}
}

func TestAdapterPublishForwardsGatewayMessage(t *testing.T) {
	client := &countingClient{}
	session := NewGatewaySession("gw-a", "client-a", client, nil)
	adapter := NewAdapter()
	adapter.Register(session)

	if err := session.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	err := adapter.Publish(context.Background(), "gw-a", core.MQTTPublish{
		Topic:   "gateway/gw-a/events/meter-readings",
		Payload: []byte{0x01, 0x02},
		QoS:     1,
		Retain:  true,
	})
	if err != nil {
		t.Fatalf("Publish() = %v, want nil", err)
	}

	if len(client.published) != 1 {
		t.Fatalf("published messages = %d, want 1", len(client.published))
	}
	got := client.published[0]
	if got.Topic != "gateway/gw-a/events/meter-readings" || len(got.Payload) != 2 || got.Payload[0] != 0x01 || got.Payload[1] != 0x02 || got.QoS != 1 || !got.Retain {
		t.Fatalf("published message = %+v, want forwarded MQTT publish", got)
	}
}
