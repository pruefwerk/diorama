package device

import (
	"context"
	"errors"
	"time"

	"diorama/internal/config"
)

var ErrUnsupportedMode = errors.New("unsupported device mode")

type DeviceActor struct {
	id       string
	protocol string
	identity config.DeviceIdentity
	link     *Link
	behavior *RawReplayBehavior
}

type DeviceEmission struct {
	DeviceID    string
	Protocol    string
	Identity    config.DeviceIdentity
	Payload     []byte
	Output      config.OutputConfig
	Source      string
	StreamIndex int
}

func NewActor(cfg config.DeviceConfig, configRoot string) (*DeviceActor, error) {
	var behavior *RawReplayBehavior
	if cfg.Behavior.RawReplay != nil {
		var err error
		behavior, err = NewRawReplayBehavior(*cfg.Behavior.RawReplay, configRoot)
		if err != nil {
			return nil, err
		}
	}
	return &DeviceActor{id: cfg.ID, protocol: cfg.Protocol, identity: cfg.Identity, link: NewLink(cfg.Link), behavior: behavior}, nil
}

func (d *DeviceActor) ID() string {
	return d.id
}

func (d *DeviceActor) Identity() config.DeviceIdentity {
	return d.identity
}

func (d *DeviceActor) Emit(ctx context.Context, emissionID string) (DeviceEmission, error) {
	if d.behavior == nil {
		return DeviceEmission{}, ErrUnsupportedMode
	}
	if !d.link.BeginDeviceToGateway(time.Now()) {
		return DeviceEmission{}, ErrHalfDuplexBusy
	}
	out, err := d.behavior.Emit(ctx, emissionID)
	if err != nil {
		d.link.CancelDeviceToGateway()
		return DeviceEmission{}, err
	}
	out.DeviceID = d.id
	out.Protocol = d.protocol
	out.Identity = d.identity
	return out, nil
}

func (d *DeviceActor) Reset() {
	if d.behavior != nil {
		d.behavior.Reset()
	}
	if d.link != nil {
		d.link.Reset()
	}
}
