package runtime

import (
	"context"
	"errors"

	"diorama/internal/core"
)

var ErrRestoreDeferredInMVP = errors.New("snapshot restore is deferred in MVP")

func (r *Runtime) Bootstrap() error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if r.store != nil {
		if err := r.store.ClearRuntimeState(); err != nil {
			return err
		}
	}
	for _, dev := range r.devices {
		dev.Reset()
	}
	for _, gw := range r.gateways {
		gw.ResetToConfig()
	}
	r.trace.RecordRuntime("runtime_state_reset_from_config")
	if r.isStarted() {
		if err := r.reconcileMQTTSessionsAfterReset(context.Background()); err != nil {
			r.recordRuntimeError(err)
			if persistErr := r.persistConfigState(); persistErr != nil {
				return errors.Join(err, persistErr)
			}
			return err
		}
		r.recordStarted()
	}
	return r.persistConfigState()
}

func (r *Runtime) isStarted() bool {
	r.startMu.RLock()
	defer r.startMu.RUnlock()
	return r.started
}

func (r *Runtime) reconcileMQTTSessionsAfterReset(ctx context.Context) error {
	var errs []error
	for _, snapshot := range r.GatewaySnapshots() {
		gw := r.gateways[snapshot.GatewayID]
		if snapshot.Lifecycle == string(core.LifecycleOnline) {
			if err := r.mqtt.Connect(ctx, snapshot.GatewayID); err != nil {
				if gw != nil {
					gw.SetMQTTConnected(false)
				}
				errs = append(errs, err)
				continue
			}
			if gw != nil {
				gw.SetMQTTConnected(true)
			}
			continue
		}
		if err := r.mqtt.Disconnect(ctx, snapshot.GatewayID); err != nil {
			errs = append(errs, err)
			continue
		}
		if gw != nil {
			gw.SetMQTTConnected(false)
		}
	}
	return errors.Join(errs...)
}
