package topicprofile

import (
	"fmt"
	"strings"
)

type Match struct {
	RequestID string
	Command   string
}

func DeviceListRequestSubscription(gatewayID string) string {
	return fmt.Sprintf("gateway/%s/requests/devices/+", gatewayID)
}

func CommandSubscription(gatewayID string) string {
	return fmt.Sprintf("gateway/%s/commands/+", gatewayID)
}

func MeterReadingEvent(gatewayID string) string {
	return fmt.Sprintf("gateway/%s/events/meter-readings", gatewayID)
}

func DeviceListResponse(gatewayID string, requestID string) string {
	return fmt.Sprintf("gateway/%s/responses/devices/%s", gatewayID, requestID)
}

func TargetsGateway(topic string, gatewayID string) bool {
	parts := strings.Split(topic, "/")
	return len(parts) >= 2 && parts[0] == "gateway" && parts[1] == gatewayID
}

func MatchDeviceListRequest(topic string) *Match {
	parts := strings.Split(topic, "/")
	if len(parts) != 5 {
		return nil
	}
	if parts[0] == "gateway" && parts[2] == "requests" && parts[3] == "devices" && parts[4] != "" {
		return &Match{RequestID: parts[4]}
	}
	return nil
}

func MatchCommand(topic string) *Match {
	parts := strings.Split(topic, "/")
	if len(parts) != 4 {
		return nil
	}
	if parts[0] == "gateway" && parts[2] == "commands" && parts[3] != "" {
		return &Match{Command: parts[3]}
	}
	return nil
}

func Variables(gatewayID string, topic string) map[string]string {
	vars := map[string]string{"gateway": gatewayID}
	parts := strings.Split(topic, "/")
	if len(parts) < 2 || parts[0] != "gateway" || parts[1] != gatewayID {
		return vars
	}
	if len(parts) == 5 && parts[2] == "requests" && parts[3] == "devices" && parts[4] != "" {
		vars["resource"] = parts[3]
		vars["requestId"] = parts[4]
	}
	if len(parts) == 4 && parts[2] == "commands" && parts[3] != "" {
		vars["command"] = parts[3]
	}
	return vars
}
