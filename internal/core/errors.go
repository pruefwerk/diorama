package core

import "errors"

var (
	ErrMailboxFull          = errors.New("mailbox full")
	ErrUnsupportedLifecycle = errors.New("unsupported lifecycle event")
	ErrUnknownGateway       = errors.New("unknown gateway")
	ErrUnknownDevice        = errors.New("unknown device")
	ErrDeviceNotBound       = errors.New("device not bound")
)
