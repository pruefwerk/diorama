package runtime

import (
	"context"
	"errors"

	"diorama/internal/core"
)

var ErrRuntimeNotStarted = errors.New("runtime not started")

func (r *Runtime) CanDispatchEvents() error {
	select {
	case <-r.ctx.Done():
		return r.ctx.Err()
	default:
	}
	if !r.isStarted() {
		return ErrRuntimeNotStarted
	}
	return nil
}

func (r *Runtime) TellGateway(ctx context.Context, gatewayID string, event core.Event) error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if err := r.CanDispatchEvents(); err != nil {
		return err
	}
	gw := r.gateways[gatewayID]
	if gw == nil {
		return core.ErrUnknownGateway
	}
	return gw.Tell(ctx, event)
}

func (r *Runtime) DispatchGatewayEvent(ctx context.Context, gatewayID string, event core.Event) (core.EventResult, error) {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if err := r.CanDispatchEvents(); err != nil {
		return core.EventResult{}, err
	}
	gw := r.gateways[gatewayID]
	if gw == nil {
		return core.EventResult{}, core.ErrUnknownGateway
	}
	result := make(chan core.EventResult, 1)
	event.Result = result
	if err := gw.Tell(ctx, event); err != nil {
		return core.EventResult{}, err
	}
	select {
	case out := <-result:
		return out, nil
	case <-ctx.Done():
		return core.EventResult{}, ctx.Err()
	case <-r.ctx.Done():
		return core.EventResult{}, r.ctx.Err()
	}
}
