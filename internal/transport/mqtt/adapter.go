package mqtt

import (
	"context"
	"errors"
	"sync"

	"diorama/internal/core"
)

type Message struct {
	Topic   string
	Payload []byte
	QoS     byte
	Retain  bool
}

type Client interface {
	Connect(ctx context.Context) error
	Disconnect(ctx context.Context) error
	Subscribe(ctx context.Context, topic string, qos byte, handler func(Message)) error
	Publish(ctx context.Context, msg Message) error
}

type Adapter struct {
	mu       sync.Mutex
	sessions map[string]*GatewaySession
}

func NewAdapter() *Adapter {
	return &Adapter{sessions: map[string]*GatewaySession{}}
}

func (a *Adapter) Register(session *GatewaySession) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessions[session.GatewayID()] = session
}

func (a *Adapter) ConnectAll(ctx context.Context) error {
	a.mu.Lock()
	sessions := make([]*GatewaySession, 0, len(a.sessions))
	for _, session := range a.sessions {
		sessions = append(sessions, session)
	}
	a.mu.Unlock()

	for _, session := range sessions {
		if err := session.Connect(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (a *Adapter) DisconnectAll(ctx context.Context) error {
	a.mu.Lock()
	sessions := make([]*GatewaySession, 0, len(a.sessions))
	for _, session := range a.sessions {
		sessions = append(sessions, session)
	}
	a.mu.Unlock()

	errs := make([]error, 0)
	for _, session := range sessions {
		if err := session.Disconnect(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a *Adapter) Connect(ctx context.Context, gatewayID string) error {
	a.mu.Lock()
	session := a.sessions[gatewayID]
	a.mu.Unlock()
	if session == nil {
		return core.ErrUnknownGateway
	}
	return session.Connect(ctx)
}

func (a *Adapter) Disconnect(ctx context.Context, gatewayID string) error {
	a.mu.Lock()
	session := a.sessions[gatewayID]
	a.mu.Unlock()
	if session == nil {
		return core.ErrUnknownGateway
	}
	return session.Disconnect(ctx)
}

func (a *Adapter) SessionSnapshots() map[string]SessionSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[string]SessionSnapshot, len(a.sessions))
	for gatewayID, session := range a.sessions {
		out[gatewayID] = session.Snapshot()
	}
	return out
}

func (a *Adapter) Publish(ctx context.Context, gatewayID string, publish core.MQTTPublish) error {
	a.mu.Lock()
	session := a.sessions[gatewayID]
	a.mu.Unlock()
	if session == nil {
		return core.ErrUnknownGateway
	}
	return session.Publish(ctx, Message{Topic: publish.Topic, Payload: publish.Payload, QoS: publish.QoS, Retain: publish.Retain})
}
