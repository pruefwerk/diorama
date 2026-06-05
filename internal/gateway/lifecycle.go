package gateway

import "diorama/internal/core"

type State struct {
	Lifecycle     core.LifecycleState
	MQTTConnected bool
}

func lifecycleState(v string) core.LifecycleState {
	switch v {
	case string(core.LifecycleOffline):
		return core.LifecycleOffline
	case string(core.LifecycleRebooting):
		return core.LifecycleRebooting
	case string(core.LifecycleRemoved):
		return core.LifecycleRemoved
	default:
		return core.LifecycleOnline
	}
}
