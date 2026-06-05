package mqtt

import "diorama/internal/topicprofile"

func ParseTopicVariables(gatewayID string, topic string) map[string]string {
	return topicprofile.Variables(gatewayID, topic)
}
