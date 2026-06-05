package mqtt

import "context"

type NoopClient struct {
	handler func(Message)
}

func (n *NoopClient) Connect(context.Context) error {
	return nil
}

func (n *NoopClient) Disconnect(context.Context) error {
	return nil
}

func (n *NoopClient) Subscribe(_ context.Context, _ string, _ byte, handler func(Message)) error {
	n.handler = handler
	return nil
}

func (n *NoopClient) Publish(context.Context, Message) error {
	return nil
}
