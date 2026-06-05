package mqtt

import (
	"context"
	"errors"
	"sync"
	"testing"

	"diorama/internal/core"
)

func TestGatewaySessionConnectIsIdempotentWhileConnected(t *testing.T) {
	client := &countingClient{}
	session := NewGatewaySession("gw-1", "client-1", client, nil)

	if err := session.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := session.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	if client.connects != 1 {
		t.Fatalf("connects = %d, want 1", client.connects)
	}
	if client.subscribes != 2 {
		t.Fatalf("subscribes = %d, want 2", client.subscribes)
	}
}

func TestGatewaySessionConcurrentConnectIsIdempotent(t *testing.T) {
	client := &countingClient{}
	session := NewGatewaySession("gw-1", "client-1", client, nil)

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- session.Connect(context.Background())
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	if client.connects != 1 {
		t.Fatalf("connects = %d, want 1", client.connects)
	}
	if client.subscribes != 2 {
		t.Fatalf("subscribes = %d, want 2", client.subscribes)
	}
}

func TestGatewaySessionReconnectsAfterDisconnect(t *testing.T) {
	client := &countingClient{}
	session := NewGatewaySession("gw-1", "client-1", client, nil)

	if err := session.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := session.Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := session.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	if client.connects != 2 {
		t.Fatalf("connects = %d, want 2", client.connects)
	}
	if client.subscribes != 4 {
		t.Fatalf("subscribes = %d, want 4", client.subscribes)
	}
}

func TestGatewaySessionDisconnectIsIdempotentWhileDisconnected(t *testing.T) {
	client := &countingClient{disconnectErr: errors.New("must not disconnect")}
	session := NewGatewaySession("gw-1", "client-1", client, nil)

	if err := session.Disconnect(context.Background()); err != nil {
		t.Fatalf("Disconnect before Connect = %v, want nil", err)
	}
	if client.disconnects != 0 {
		t.Fatalf("disconnects = %d, want 0", client.disconnects)
	}
	if got := session.Snapshot().LastError; got != "" {
		t.Fatalf("LastError = %q, want empty", got)
	}
}

func TestGatewaySessionPublishRequiresConnection(t *testing.T) {
	client := &countingClient{}
	session := NewGatewaySession("gw-1", "client-1", client, nil)

	if err := session.Publish(context.Background(), Message{Topic: "gateway/gw-1/events"}); !errors.Is(err, ErrSessionDisconnected) {
		t.Fatalf("Publish before Connect = %v, want %v", err, ErrSessionDisconnected)
	}
	if got := session.Snapshot().LastError; got != ErrSessionDisconnected.Error() {
		t.Fatalf("LastError before Connect = %q, want %q", got, ErrSessionDisconnected.Error())
	}
	if err := session.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := session.Snapshot().LastError; got != "" {
		t.Fatalf("LastError after Connect = %q, want empty", got)
	}
	if err := session.Publish(context.Background(), Message{Topic: "gateway/gw-1/events"}); err != nil {
		t.Fatalf("Publish after Connect = %v, want nil", err)
	}
	if err := session.Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := session.Snapshot().LastError; got != "" {
		t.Fatalf("LastError after Disconnect = %q, want empty", got)
	}
	if err := session.Publish(context.Background(), Message{Topic: "gateway/gw-1/events"}); !errors.Is(err, ErrSessionDisconnected) {
		t.Fatalf("Publish after Disconnect = %v, want %v", err, ErrSessionDisconnected)
	}
	if got := session.Snapshot().LastError; got != ErrSessionDisconnected.Error() {
		t.Fatalf("LastError after Disconnect = %q, want %q", got, ErrSessionDisconnected.Error())
	}
}

func TestGatewaySessionConnectClearsPriorErrorWhenAlreadyConnected(t *testing.T) {
	publishErr := errors.New("publish failed")
	client := &countingClient{publishErr: publishErr}
	session := NewGatewaySession("gw-1", "client-1", client, nil)

	if err := session.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := session.Publish(context.Background(), Message{Topic: "gateway/gw-1/events"}); !errors.Is(err, publishErr) {
		t.Fatalf("Publish() = %v, want %v", err, publishErr)
	}
	if got := session.Snapshot().LastError; got != publishErr.Error() {
		t.Fatalf("LastError after publish failure = %q, want %q", got, publishErr.Error())
	}

	if err := session.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := session.Snapshot().LastError; got != "" {
		t.Fatalf("LastError after successful no-op Connect = %q, want empty", got)
	}
}

func TestGatewaySessionDisconnectFailureKeepsSessionConnected(t *testing.T) {
	disconnectErr := errors.New("disconnect failed")
	client := &countingClient{disconnectErr: disconnectErr}
	session := NewGatewaySession("gw-1", "client-1", client, nil)

	if err := session.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := session.Disconnect(context.Background()); !errors.Is(err, disconnectErr) {
		t.Fatalf("Disconnect() = %v, want %v", err, disconnectErr)
	}
	snapshot := session.Snapshot()
	if !snapshot.Connected || snapshot.LastError != disconnectErr.Error() {
		t.Fatalf("snapshot after failed Disconnect = %+v, want connected with last error", snapshot)
	}
}

func TestGatewaySessionSubscribeFailureLeavesSessionDisconnected(t *testing.T) {
	subscribeErr := errors.New("subscribe failed")
	disconnectErr := errors.New("cleanup disconnect failed")
	client := &countingClient{subscribeErr: subscribeErr, disconnectErr: disconnectErr}
	session := NewGatewaySession("gw-1", "client-1", client, nil)

	err := session.Connect(context.Background())
	if !errors.Is(err, subscribeErr) || !errors.Is(err, disconnectErr) {
		t.Fatalf("Connect() = %v, want joined errors %v and %v", err, subscribeErr, disconnectErr)
	}
	snapshot := session.Snapshot()
	if snapshot.Connected || !snapshot.InitialConnectComplete || snapshot.InitialSubscribeComplete || snapshot.LastError != err.Error() {
		t.Fatalf("snapshot after failed Subscribe = %+v, want disconnected with connect complete, subscribe incomplete, and last error %q", snapshot, err.Error())
	}
	if client.disconnects != 1 {
		t.Fatalf("disconnects after failed Subscribe = %d, want cleanup disconnect", client.disconnects)
	}
}

func TestGatewaySessionRecordsInboundDeliveryFailure(t *testing.T) {
	deliveryErr := errors.New("gateway mailbox closed")
	gateway := &recordingGateway{err: deliveryErr}
	session := NewGatewaySession("gw-1", "client-1", &countingClient{}, gateway)

	if err := session.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	session.onMessage(Message{
		Topic:   "gateway/gw-1/command/reboot",
		Payload: []byte(`{"command":"reboot"}`),
		QoS:     1,
		Retain:  true,
	})

	if got := session.Snapshot().LastError; got != deliveryErr.Error() {
		t.Fatalf("LastError after delivery failure = %q, want %q", got, deliveryErr.Error())
	}
	if len(gateway.events) != 1 {
		t.Fatalf("gateway events = %d, want 1", len(gateway.events))
	}
	event := gateway.events[0]
	if event.Kind != core.EventMQTTMessageReceived || event.GatewayID != "gw-1" || event.MQTT == nil || event.MQTT.Topic != "gateway/gw-1/command/reboot" {
		t.Fatalf("delivered event = %+v, want MQTT event for gw-1 reboot command", event)
	}

	gateway.err = nil
	session.onMessage(Message{Topic: "gateway/gw-1/command/reboot"})
	if got := session.Snapshot().LastError; got != "" {
		t.Fatalf("LastError after successful delivery = %q, want empty", got)
	}
}

type countingClient struct {
	mu            sync.Mutex
	connects      int
	disconnects   int
	subscribes    int
	published     []Message
	publishErr    error
	disconnectErr error
	subscribeErr  error
}

func (c *countingClient) Connect(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connects++
	return nil
}

func (c *countingClient) Disconnect(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.disconnects++
	return c.disconnectErr
}

func (c *countingClient) Subscribe(context.Context, string, byte, func(Message)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.subscribes++
	return c.subscribeErr
}

func (c *countingClient) Publish(_ context.Context, msg Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	msg.Payload = append([]byte(nil), msg.Payload...)
	c.published = append(c.published, msg)
	return c.publishErr
}

type recordingGateway struct {
	err    error
	events []core.Event
}

func (g *recordingGateway) Tell(_ context.Context, event core.Event) error {
	g.events = append(g.events, event)
	return g.err
}
