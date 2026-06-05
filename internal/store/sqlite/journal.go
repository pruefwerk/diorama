package sqlite

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"diorama/internal/trace"
)

type AssertionResult struct {
	AssertionID string
	ScenarioID  string
	Status      string
	Message     string
	Expected    string
	Actual      string
	EvaluatedAt time.Time
}

func (db *DB) SaveAssertionResult(result AssertionResult) error {
	evaluatedAt := result.EvaluatedAt
	if evaluatedAt.IsZero() {
		evaluatedAt = time.Now().UTC()
	}
	_, err := db.db.Exec(`
INSERT INTO assertion_results (assertion_id, scenario_id, evaluated_at, status, expected_json, actual_json, message)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(assertion_id) DO UPDATE SET
  scenario_id = excluded.scenario_id,
  evaluated_at = excluded.evaluated_at,
  status = excluded.status,
  expected_json = excluded.expected_json,
  actual_json = excluded.actual_json,
  message = excluded.message
`, result.AssertionID, result.ScenarioID, evaluatedAt.Format(time.RFC3339Nano), result.Status, result.Expected, nullableString(result.Actual), result.Message)
	return err
}

func (db *DB) AssertionResults() ([]AssertionResult, error) {
	rows, err := db.db.Query(`
SELECT assertion_id, scenario_id, evaluated_at, status, expected_json, actual_json, message
FROM assertion_results
ORDER BY evaluated_at, assertion_id
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []AssertionResult
	for rows.Next() {
		var result AssertionResult
		var evaluatedAt string
		var actual sql.NullString
		if err := rows.Scan(&result.AssertionID, &result.ScenarioID, &evaluatedAt, &result.Status, &result.Expected, &actual, &result.Message); err != nil {
			return nil, err
		}
		if parsed, err := time.Parse(time.RFC3339Nano, evaluatedAt); err == nil {
			result.EvaluatedAt = parsed
		}
		if actual.Valid {
			result.Actual = actual.String
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

func (db *DB) RecordTraceEntry(entry trace.Entry) error {
	return db.SaveTraceEntry(entry)
}

func (db *DB) SaveTraceEntry(entry trace.Entry) error {
	if err := db.saveGenericTraceEntry(entry); err != nil {
		return err
	}
	switch entry.Direction {
	case "in":
		return db.saveInteractionEntry(entry)
	case "out":
		return db.saveOutputEntry(entry)
	default:
		return nil
	}
}

func (db *DB) TraceEntries() ([]trace.Entry, error) {
	rows, err := db.db.Query(`
SELECT trace_json
FROM trace_journal
ORDER BY sequence, trace_id
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []trace.Entry
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var entry trace.Entry
		if err := json.Unmarshal([]byte(raw), &entry); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func (db *DB) saveGenericTraceEntry(entry trace.Entry) error {
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	_, err = db.db.Exec(`
INSERT INTO trace_journal (trace_id, sequence, observed_at, gateway_id, device_id, reason, message, direction, transport, topic, payload_digest, payload_bytes, trace_json)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(trace_id) DO UPDATE SET
  sequence = excluded.sequence,
  observed_at = excluded.observed_at,
  gateway_id = excluded.gateway_id,
  device_id = excluded.device_id,
  reason = excluded.reason,
  message = excluded.message,
  direction = excluded.direction,
  transport = excluded.transport,
  topic = excluded.topic,
  payload_digest = excluded.payload_digest,
  payload_bytes = excluded.payload_bytes,
  trace_json = excluded.trace_json
`, traceKey("trace", entry), entry.Sequence, observedAt(entry), nullableString(entry.GatewayID), nullableString(entry.DeviceID), entry.Reason, nullableString(entry.Message), nullableString(entry.Direction), nullableString(entry.Transport), nullableString(entry.Topic), nullableString(entry.PayloadDigest), entry.PayloadBytes, string(raw))
	return err
}

func (db *DB) saveInteractionEntry(entry trace.Entry) error {
	eventID := entry.EventID
	if eventID == "" {
		eventID = traceKey("trace", entry)
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	_, err = db.db.Exec(`
INSERT INTO interaction_journal (event_id, observed_at, gateway_id, device_id, direction, transport, topic, payload_digest, payload_preview, result, reason, event_json)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(event_id) DO UPDATE SET
  observed_at = excluded.observed_at,
  gateway_id = excluded.gateway_id,
  device_id = excluded.device_id,
  direction = excluded.direction,
  transport = excluded.transport,
  topic = excluded.topic,
  payload_digest = excluded.payload_digest,
  payload_preview = excluded.payload_preview,
  result = excluded.result,
  reason = excluded.reason,
  event_json = excluded.event_json
`, eventID, observedAt(entry), nullableString(entry.GatewayID), nullableString(entry.DeviceID), entry.Direction, entry.Transport, nullableString(entry.Topic), nullableString(entry.PayloadDigest), payloadPreview(entry), traceResult(entry), nullableString(entry.Reason), string(raw))
	return err
}

func (db *DB) saveOutputEntry(entry trace.Entry) error {
	outputID := traceKey("output", entry)
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	_, err = db.db.Exec(`
INSERT INTO output_journal (output_id, caused_by_event_id, emitted_at, gateway_id, device_id, transport, topic, payload_digest, payload_preview, output_json)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(output_id) DO UPDATE SET
  caused_by_event_id = excluded.caused_by_event_id,
  emitted_at = excluded.emitted_at,
  gateway_id = excluded.gateway_id,
  device_id = excluded.device_id,
  transport = excluded.transport,
  topic = excluded.topic,
  payload_digest = excluded.payload_digest,
  payload_preview = excluded.payload_preview,
  output_json = excluded.output_json
`, outputID, nullableString(entry.EventID), observedAt(entry), nullableString(entry.GatewayID), nullableString(entry.DeviceID), entry.Transport, nullableString(entry.Topic), nullableString(entry.PayloadDigest), payloadPreview(entry), string(raw))
	return err
}

func traceKey(prefix string, entry trace.Entry) string {
	hash := sha256.New()
	writeHashString(hash, entry.Time.UTC().Format(time.RFC3339Nano))
	writeHashString(hash, entry.GatewayID)
	writeHashString(hash, entry.DeviceID)
	writeHashString(hash, entry.EventID)
	writeHashString(hash, entry.Reason)
	writeHashString(hash, entry.Message)
	writeHashString(hash, entry.Direction)
	writeHashString(hash, entry.Transport)
	writeHashString(hash, entry.Topic)
	writeHashString(hash, entry.PayloadDigest)
	var payloadBytes [8]byte
	binary.BigEndian.PutUint64(payloadBytes[:], uint64(entry.PayloadBytes))
	_, _ = hash.Write(payloadBytes[:])
	sum := hash.Sum(nil)
	return fmt.Sprintf("%s-%020d-%s", prefix, entry.Sequence, hex.EncodeToString(sum[:8]))
}

func writeHashString(hash interface{ Write([]byte) (int, error) }, value string) {
	_, _ = hash.Write([]byte(value))
	_, _ = hash.Write([]byte{0})
}

func observedAt(entry trace.Entry) string {
	t := entry.Time
	if t.IsZero() {
		t = time.Now().UTC()
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func traceResult(entry trace.Entry) string {
	switch entry.Reason {
	case "mqtt_inbound_matched":
		return "matched"
	default:
		return "ignored"
	}
}

func payloadPreview(entry trace.Entry) any {
	if entry.PayloadBytes == 0 {
		return nil
	}
	return fmt.Sprintf("%d bytes", entry.PayloadBytes)
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
