package mqtt

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"diorama/internal/core"
	"diorama/internal/topicprofile"
)

var ErrSessionDisconnected = errors.New("mqtt session disconnected")

type Gateway interface {
	Tell(ctx context.Context, event core.Event) error
}

type GatewaySession struct {
	gatewayID            string
	clientID             string
	client               Client
	opMu                 sync.Mutex
	connected            atomic.Bool
	connectComplete      atomic.Bool
	subscribeComplete    atomic.Bool
	initialConnectDone   atomic.Bool
	initialSubscribeDone atomic.Bool
	mu                   sync.RWMutex
	lastError            string
	gateway              Gateway
}

func NewGatewaySession(gatewayID string, clientID string, client Client, gateway Gateway) *GatewaySession {
	return &GatewaySession{gatewayID: gatewayID, clientID: clientID, client: client, gateway: gateway}
}

func (s *GatewaySession) GatewayID() string {
	return s.gatewayID
}

func (s *GatewaySession) Connected() bool {
	return s.connected.Load()
}

type SessionSnapshot struct {
	GatewayID                string
	ClientID                 string
	Connected                bool
	InitialConnectComplete   bool
	InitialSubscribeComplete bool
	LastError                string
}

func (s *GatewaySession) Snapshot() SessionSnapshot {
	s.mu.RLock()
	lastError := s.lastError
	s.mu.RUnlock()
	return SessionSnapshot{
		GatewayID:                s.gatewayID,
		ClientID:                 s.clientID,
		Connected:                s.connected.Load(),
		InitialConnectComplete:   s.initialConnectDone.Load(),
		InitialSubscribeComplete: s.initialSubscribeDone.Load(),
		LastError:                lastError,
	}
}

func (s *GatewaySession) Connect(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.connected.Load() {
		s.clearError()
		return nil
	}
	if err := s.client.Connect(ctx); err != nil {
		s.recordError(err)
		return err
	}
	s.connectComplete.Store(true)
	s.initialConnectDone.Store(true)
	for _, topic := range []string{
		topicprofile.DeviceListRequestSubscription(s.gatewayID),
		topicprofile.CommandSubscription(s.gatewayID),
	} {
		if err := s.client.Subscribe(ctx, topic, 0, s.onMessage); err != nil {
			err = errors.Join(err, s.client.Disconnect(ctx))
			s.connected.Store(false)
			s.recordError(err)
			return err
		}
	}
	s.subscribeComplete.Store(true)
	s.initialSubscribeDone.Store(true)
	s.connected.Store(true)
	s.clearError()
	return nil
}

func (s *GatewaySession) Disconnect(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if !s.connected.Load() {
		s.connectComplete.Store(false)
		s.subscribeComplete.Store(false)
		s.clearError()
		return nil
	}
	if err := s.client.Disconnect(ctx); err != nil {
		s.recordError(err)
		return err
	}
	s.connected.Store(false)
	s.connectComplete.Store(false)
	s.subscribeComplete.Store(false)
	s.clearError()
	return nil
}

func (s *GatewaySession) Publish(ctx context.Context, msg Message) error {
	if !s.connected.Load() {
		s.recordError(ErrSessionDisconnected)
		return ErrSessionDisconnected
	}
	if err := s.client.Publish(ctx, msg); err != nil {
		s.recordError(err)
		return err
	}
	s.clearError()
	return nil
}

func (s *GatewaySession) onMessage(msg Message) {
	if !s.connected.Load() || s.gateway == nil {
		return
	}
	if err := s.gateway.Tell(context.Background(), core.Event{
		Kind:      core.EventMQTTMessageReceived,
		GatewayID: s.gatewayID,
		Payload:   msg.Payload,
		MQTT:      &core.MQTTEvent{Topic: msg.Topic, QoS: msg.QoS, Retain: msg.Retain},
		Meta:      ParseTopicVariables(s.gatewayID, msg.Topic),
	}); err != nil {
		s.recordError(err)
		return
	}
	s.clearError()
}

func (s *GatewaySession) recordError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.lastError = ""
		return
	}
	s.lastError = err.Error()
}

func (s *GatewaySession) clearError() {
	s.recordError(nil)
}
