package device

import (
	"context"
	"errors"
	"sync"

	"diorama/internal/config"
)

var (
	ErrUnknownEmission = errors.New("unknown emission")
	ErrStreamExhausted = errors.New("stream exhausted")
)

type RawReplayBehavior struct {
	mu        sync.Mutex
	emissions map[string]*RawReplayEmissionRuntime
}

type RawReplayEmissionRuntime struct {
	id     string
	output config.OutputConfig
	stream *PayloadStream
}

func NewRawReplayBehavior(cfg config.RawReplayConfig, configRoot string) (*RawReplayBehavior, error) {
	emissions := map[string]*RawReplayEmissionRuntime{}
	for _, e := range cfg.Emissions {
		stream, err := BuildPayloadStream(e.Stream, configRoot)
		if err != nil {
			return nil, err
		}
		emissions[e.ID] = &RawReplayEmissionRuntime{id: e.ID, output: e.Output, stream: stream}
	}
	return &RawReplayBehavior{emissions: emissions}, nil
}

func (r *RawReplayBehavior) Emit(_ context.Context, emissionID string) (DeviceEmission, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	emission := r.emissions[emissionID]
	if emission == nil {
		return DeviceEmission{}, ErrUnknownEmission
	}
	payload, ok := emission.stream.Next()
	if !ok {
		return DeviceEmission{}, ErrStreamExhausted
	}
	return DeviceEmission{
		Payload:     payload.Bytes,
		Output:      emission.output,
		Source:      "raw-replay",
		StreamIndex: payload.Index,
	}, nil
}

func (r *RawReplayBehavior) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, e := range r.emissions {
		e.stream.Reset()
	}
}
