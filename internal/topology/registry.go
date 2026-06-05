package topology

import "diorama/internal/config"

type Registry struct {
	bindingsByGateway      map[string][]Binding
	bindingByGatewayDevice map[bindingKey]Binding
}

type bindingKey struct {
	gatewayID string
	deviceID  string
}

func NewRegistry(bindings []config.BindingConfig) *Registry {
	r := &Registry{
		bindingsByGateway:      map[string][]Binding{},
		bindingByGatewayDevice: map[bindingKey]Binding{},
	}
	for _, b := range bindings {
		binding := Binding{
			ID:        b.ID,
			GatewayID: b.Gateway,
			DeviceID:  b.Device,
			Protocol:  b.Protocol,
			Active:    b.Active,
			VisibleIn: append([]string(nil), b.VisibleIn...),
		}
		r.bindingsByGateway[binding.GatewayID] = append(r.bindingsByGateway[binding.GatewayID], binding)
		r.bindingByGatewayDevice[bindingKey{gatewayID: binding.GatewayID, deviceID: binding.DeviceID}] = binding
	}
	return r
}

func (r *Registry) BoundDevices(gatewayID string, protocol string, visibleIn string) []DeviceRef {
	out := []DeviceRef{}
	for _, b := range r.bindingsByGateway[gatewayID] {
		if !b.Active || b.Protocol != protocol || !contains(b.VisibleIn, visibleIn) {
			continue
		}
		out = append(out, DeviceRef{ID: b.DeviceID})
	}
	return out
}

func (r *Registry) BindingFor(gatewayID string, deviceID string) (Binding, bool) {
	b, ok := r.bindingByGatewayDevice[bindingKey{gatewayID: gatewayID, deviceID: deviceID}]
	if !ok {
		return Binding{}, false
	}
	return b, true
}

func contains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
