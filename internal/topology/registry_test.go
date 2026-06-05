package topology

import (
	"testing"

	"diorama/internal/config"
)

func TestBindingForIndexesByGatewayAndDevice(t *testing.T) {
	registry := NewRegistry([]config.BindingConfig{
		{
			ID:       "binding-alpha",
			Gateway:  "gw-alpha",
			Device:   "meter-1",
			Protocol: "meter-radio",
			Active:   true,
		},
		{
			ID:       "binding-beta",
			Gateway:  "gw-beta",
			Device:   "meter-1",
			Protocol: "meter-radio",
			Active:   true,
		},
	})

	alpha, ok := registry.BindingFor("gw-alpha", "meter-1")
	if !ok || alpha.ID != "binding-alpha" {
		t.Fatalf("alpha binding = %+v ok=%v, want binding-alpha", alpha, ok)
	}
	beta, ok := registry.BindingFor("gw-beta", "meter-1")
	if !ok || beta.ID != "binding-beta" {
		t.Fatalf("beta binding = %+v ok=%v, want binding-beta", beta, ok)
	}
	if _, ok := registry.BindingFor("gw-missing", "meter-1"); ok {
		t.Fatal("expected missing gateway/device binding")
	}
}

func TestBoundDevicesFiltersActiveProtocolAndVisibility(t *testing.T) {
	registry := NewRegistry([]config.BindingConfig{
		{
			ID:        "visible",
			Gateway:   "gw-alpha",
			Device:    "meter-visible",
			Protocol:  "meter-radio",
			Active:    true,
			VisibleIn: []string{"device-list"},
		},
		{
			ID:        "hidden",
			Gateway:   "gw-alpha",
			Device:    "meter-hidden",
			Protocol:  "meter-radio",
			Active:    true,
			VisibleIn: []string{"backup/devices"},
		},
		{
			ID:        "inactive",
			Gateway:   "gw-alpha",
			Device:    "meter-inactive",
			Protocol:  "meter-radio",
			Active:    false,
			VisibleIn: []string{"device-list"},
		},
		{
			ID:        "other-protocol",
			Gateway:   "gw-alpha",
			Device:    "meter-other-protocol",
			Protocol:  "other",
			Active:    true,
			VisibleIn: []string{"device-list"},
		},
	})

	refs := registry.BoundDevices("gw-alpha", "meter-radio", "device-list")
	if len(refs) != 1 || refs[0].ID != "meter-visible" {
		t.Fatalf("bound devices = %+v, want only visible meter-radio device", refs)
	}
}
