package topology

type Binding struct {
	ID        string
	GatewayID string
	DeviceID  string
	Protocol  string
	Active    bool
	VisibleIn []string
}

type DeviceRef struct {
	ID string
}
