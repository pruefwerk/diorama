package sqlite

const schema = `
CREATE TABLE IF NOT EXISTS gateway_state (
  gateway_id TEXT PRIMARY KEY,
  lifecycle_state TEXT NOT NULL,
  mqtt_connected INTEGER NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS binding_state (
  binding_id TEXT PRIMARY KEY,
  gateway_id TEXT NOT NULL,
  device_id TEXT NOT NULL,
  protocol TEXT NOT NULL,
  active INTEGER NOT NULL,
  visible_in_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS trace_journal (
  trace_id TEXT PRIMARY KEY,
  sequence INTEGER NOT NULL,
  observed_at TEXT NOT NULL,
  gateway_id TEXT,
  device_id TEXT,
  reason TEXT NOT NULL,
  message TEXT,
  direction TEXT,
  transport TEXT,
  topic TEXT,
  payload_digest TEXT,
  payload_bytes INTEGER NOT NULL,
  trace_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS interaction_journal (
  event_id TEXT PRIMARY KEY,
  observed_at TEXT NOT NULL,
  gateway_id TEXT,
  device_id TEXT,
  direction TEXT NOT NULL,
  transport TEXT NOT NULL,
  topic TEXT,
  payload_digest TEXT,
  payload_preview TEXT,
  result TEXT NOT NULL,
  reason TEXT,
  event_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS output_journal (
  output_id TEXT PRIMARY KEY,
  caused_by_event_id TEXT,
  emitted_at TEXT NOT NULL,
  gateway_id TEXT,
  device_id TEXT,
  transport TEXT NOT NULL,
  topic TEXT,
  payload_digest TEXT,
  payload_preview TEXT,
  output_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS assertion_results (
  assertion_id TEXT PRIMARY KEY,
  scenario_id TEXT NOT NULL,
  evaluated_at TEXT NOT NULL,
  status TEXT NOT NULL,
  expected_json TEXT NOT NULL,
  actual_json TEXT,
  message TEXT NOT NULL
);
`

func (db *DB) Migrate() error {
	_, err := db.db.Exec(schema)
	return err
}
