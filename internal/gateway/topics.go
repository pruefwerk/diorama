package gateway

import "diorama/internal/topicprofile"

type TopicMatch struct {
	RequestID string
	Command   string
}

func MatchDeviceListRequest(topic string) *TopicMatch {
	match := topicprofile.MatchDeviceListRequest(topic)
	if match == nil {
		return nil
	}
	return &TopicMatch{RequestID: match.RequestID}
}

func MatchCommand(topic string) *TopicMatch {
	match := topicprofile.MatchCommand(topic)
	if match == nil {
		return nil
	}
	return &TopicMatch{Command: match.Command}
}
