package sqlite

import (
	"encoding/json"
	"time"
)

type GatewayState struct {
	GatewayID      string
	LifecycleState string
	MQTTConnected  bool
	UpdatedAt      time.Time
}

type BindingState struct {
	BindingID string
	GatewayID string
	DeviceID  string
	Protocol  string
	Active    bool
	VisibleIn []string
}

func (db *DB) ClearRuntimeState() error {
	_, err := db.db.Exec(`
DELETE FROM gateway_state;
DELETE FROM binding_state;
`)
	return err
}

func (db *DB) SaveGatewayState(state GatewayState) error {
	updatedAt := state.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	_, err := db.db.Exec(`
INSERT INTO gateway_state (gateway_id, lifecycle_state, mqtt_connected, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(gateway_id) DO UPDATE SET
  lifecycle_state = excluded.lifecycle_state,
  mqtt_connected = excluded.mqtt_connected,
  updated_at = excluded.updated_at
`, state.GatewayID, state.LifecycleState, boolInt(state.MQTTConnected), updatedAt.Format(time.RFC3339Nano))
	return err
}

func (db *DB) SaveBindingState(state BindingState) error {
	visibleIn, err := json.Marshal(state.VisibleIn)
	if err != nil {
		return err
	}
	_, err = db.db.Exec(`
INSERT INTO binding_state (binding_id, gateway_id, device_id, protocol, active, visible_in_json)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(binding_id) DO UPDATE SET
  gateway_id = excluded.gateway_id,
  device_id = excluded.device_id,
  protocol = excluded.protocol,
  active = excluded.active,
  visible_in_json = excluded.visible_in_json
`, state.BindingID, state.GatewayID, state.DeviceID, state.Protocol, boolInt(state.Active), string(visibleIn))
	return err
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
