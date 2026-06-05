package topicprofile

import "testing"

func TestMVPTopicProfileBuildsGatewayTopics(t *testing.T) {
	gatewayID := "gw-alpha-001"
	if got := DeviceListRequestSubscription(gatewayID); got != "gateway/gw-alpha-001/requests/devices/+" {
		t.Fatalf("device list subscription = %q", got)
	}
	if got := CommandSubscription(gatewayID); got != "gateway/gw-alpha-001/commands/+" {
		t.Fatalf("command subscription = %q", got)
	}
	if got := MeterReadingEvent(gatewayID); got != "gateway/gw-alpha-001/events/meter-readings" {
		t.Fatalf("meter reading event = %q", got)
	}
	if got := DeviceListResponse(gatewayID, "1234"); got != "gateway/gw-alpha-001/responses/devices/1234" {
		t.Fatalf("device list response = %q", got)
	}
}

func TestMVPTopicProfileMatchesInboundTopics(t *testing.T) {
	if !TargetsGateway("gateway/gw-alpha-001/commands/reboot", "gw-alpha-001") {
		t.Fatal("expected command topic to target gateway")
	}
	if TargetsGateway("gateway/gw-beta-001/commands/reboot", "gw-alpha-001") {
		t.Fatal("expected different gateway topic not to target gateway")
	}
	request := MatchDeviceListRequest("gateway/gw-alpha-001/requests/devices/1234")
	if request == nil || request.RequestID != "1234" {
		t.Fatalf("device list match = %+v, want request 1234", request)
	}
	command := MatchCommand("gateway/gw-alpha-001/commands/reboot")
	if command == nil || command.Command != "reboot" {
		t.Fatalf("command match = %+v, want reboot", command)
	}
	if request := MatchDeviceListRequest("gateway/gw-alpha-001/requests/devices/"); request != nil {
		t.Fatalf("empty request id matched as %+v, want nil", request)
	}
	if command := MatchCommand("gateway/gw-alpha-001/commands/"); command != nil {
		t.Fatalf("empty command matched as %+v, want nil", command)
	}
	vars := Variables("gw-alpha-001", "gateway/gw-alpha-001/requests/devices/1234")
	if vars["gateway"] != "gw-alpha-001" || vars["resource"] != "devices" || vars["requestId"] != "1234" {
		t.Fatalf("topic vars = %+v", vars)
	}
	vars = Variables("gw-alpha-001", "gateway/gw-alpha-001/requests/devices/")
	if _, ok := vars["requestId"]; ok {
		t.Fatalf("topic vars = %+v, want no empty request id", vars)
	}
	vars = Variables("gw-alpha-001", "gateway/gw-alpha-001/requests/other/1234")
	if _, ok := vars["requestId"]; ok {
		t.Fatalf("topic vars = %+v, want no request id for unsupported resource", vars)
	}
	vars = Variables("gw-alpha-001", "gateway/gw-alpha-001/commands/reboot/extra")
	if _, ok := vars["command"]; ok {
		t.Fatalf("topic vars = %+v, want no command for extra topic level", vars)
	}
	vars = Variables("gw-alpha-001", "gateway/gw-beta-001/commands/reboot")
	if _, ok := vars["command"]; ok {
		t.Fatalf("topic vars = %+v, want no command for different gateway", vars)
	}
}
