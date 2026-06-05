package sqlite

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"diorama/internal/trace"
)

func TestMigrateCreatesMVPTables(t *testing.T) {
	db := openTestDB(t)

	for _, table := range []string{
		"gateway_state",
		"binding_state",
		"trace_journal",
		"interaction_journal",
		"output_journal",
		"assertion_results",
	} {
		var name string
		err := db.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
		if err != nil {
			t.Fatalf("table %s was not created: %v", table, err)
		}
	}
}

func TestMigrateDoesNotCreateReplayCursorStorage(t *testing.T) {
	db := openTestDB(t)

	rows, err := db.db.Query(`
SELECT m.name, p.name
FROM sqlite_master AS m
LEFT JOIN pragma_table_info(m.name) AS p
WHERE m.type = 'table'
`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	for rows.Next() {
		var tableName string
		var columnName sql.NullString
		if err := rows.Scan(&tableName, &columnName); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{tableName, columnName.String} {
			if strings.Contains(strings.ToLower(name), "cursor") {
				t.Fatalf("schema stores replay cursor state through %q; cursor state must remain in memory", name)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestSaveAssertionResultUpsertsAndReads(t *testing.T) {
	db := openTestDB(t)

	if err := db.SaveAssertionResult(AssertionResult{
		AssertionID: "assertion-1",
		ScenarioID:  "mvp",
		Status:      "failed",
		Expected:    `{"status":"ok"}`,
		Actual:      `{"status":"error"}`,
		Message:     "initial result",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAssertionResult(AssertionResult{
		AssertionID: "assertion-1",
		ScenarioID:  "mvp",
		Status:      "passed",
		Expected:    `{"status":"ok"}`,
		Actual:      `{"status":"ok"}`,
		Message:     "updated result",
	}); err != nil {
		t.Fatal(err)
	}

	results, err := db.AssertionResults()
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results len = %d, want 1", len(results))
	}
	if results[0].Status != "passed" || results[0].Message != "updated result" {
		t.Fatalf("result = %+v, want updated passed result", results[0])
	}
}

func TestClearRuntimeStateKeepsJournalEvidence(t *testing.T) {
	db := openTestDB(t)

	if err := db.SaveGatewayState(GatewayState{GatewayID: "gw-1", LifecycleState: "online", MQTTConnected: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveBindingState(BindingState{BindingID: "binding-1", GatewayID: "gw-1", DeviceID: "device-1", Protocol: "meter-radio", Active: true, VisibleIn: []string{"device-list"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAssertionResult(AssertionResult{AssertionID: "assertion-1", ScenarioID: "mvp", Status: "passed", Expected: `{}`, Message: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveTraceEntry(trace.Entry{
		Sequence:  1,
		GatewayID: "gw-1",
		EventID:   "event-1",
		Reason:    "mqtt_inbound_matched",
		Direction: "in",
		Transport: "mqtt",
		Topic:     "gateway/gw-1/commands/reboot",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveTraceEntry(trace.Entry{
		Sequence:  2,
		GatewayID: "gw-1",
		Reason:    "mqtt_output",
		Direction: "out",
		Transport: "mqtt",
		Topic:     "gateway/gw-1/commands/reboot",
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.ClearRuntimeState(); err != nil {
		t.Fatal(err)
	}

	assertEmptyTable(t, db.db, "gateway_state")
	assertEmptyTable(t, db.db, "binding_state")
	assertTableCount(t, db.db, "trace_journal", 2)
	assertTableCount(t, db.db, "interaction_journal", 1)
	assertTableCount(t, db.db, "output_journal", 1)
	results, err := db.AssertionResults()
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("assertion results len = %d, want 1", len(results))
	}
}

func TestSaveTraceEntryPersistsMQTTInteractionAndOutput(t *testing.T) {
	db := openTestDB(t)

	if err := db.SaveTraceEntry(trace.Entry{
		Sequence:      1,
		Time:          time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC),
		GatewayID:     "gw-1",
		EventID:       "event-1",
		Reason:        "mqtt_inbound_matched",
		Direction:     "in",
		Transport:     "mqtt",
		Topic:         "gateway/gw-1/commands/reboot",
		PayloadDigest: "sha256:abc",
		PayloadBytes:  2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveTraceEntry(trace.Entry{
		Sequence:      2,
		Time:          time.Date(2026, 5, 29, 12, 0, 1, 0, time.UTC),
		GatewayID:     "gw-1",
		Reason:        "mqtt_output",
		Direction:     "out",
		Transport:     "mqtt",
		Topic:         "gateway/gw-1/commands/reboot",
		PayloadDigest: "sha256:def",
		PayloadBytes:  2,
	}); err != nil {
		t.Fatal(err)
	}

	var result string
	if err := db.db.QueryRow(`SELECT result FROM interaction_journal WHERE event_id = ?`, "event-1").Scan(&result); err != nil {
		t.Fatal(err)
	}
	if result != "matched" {
		t.Fatalf("interaction result = %q, want matched", result)
	}

	var outputTopic string
	if err := db.db.QueryRow(`SELECT topic FROM output_journal WHERE output_id LIKE ?`, "output-00000000000000000002-%").Scan(&outputTopic); err != nil {
		t.Fatal(err)
	}
	if outputTopic != "gateway/gw-1/commands/reboot" {
		t.Fatalf("output topic = %q, want reboot topic", outputTopic)
	}
}

func TestSaveTraceEntryPersistsGenericRuntimeEvidence(t *testing.T) {
	db := openTestDB(t)

	if err := db.SaveTraceEntry(trace.Entry{
		Sequence:  7,
		Time:      time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC),
		GatewayID: "gw-1",
		Reason:    "gateway_lifecycle_changed",
		Message:   "offline",
	}); err != nil {
		t.Fatal(err)
	}

	var reason, message string
	var payloadBytes int
	if err := db.db.QueryRow(`SELECT reason, message, payload_bytes FROM trace_journal WHERE trace_id LIKE ?`, "trace-00000000000000000007-%").Scan(&reason, &message, &payloadBytes); err != nil {
		t.Fatal(err)
	}
	if reason != "gateway_lifecycle_changed" || message != "offline" || payloadBytes != 0 {
		t.Fatalf("trace row reason=%q message=%q payloadBytes=%d, want lifecycle evidence", reason, message, payloadBytes)
	}
	assertTableCount(t, db.db, "interaction_journal", 0)
	assertTableCount(t, db.db, "output_journal", 0)
}

func TestSaveTraceEntryDoesNotOverwriteRestartedSequences(t *testing.T) {
	db := openTestDB(t)

	for _, entry := range []trace.Entry{
		{Sequence: 1, Time: time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC), GatewayID: "gw-1", Reason: "gateway_lifecycle_changed", Message: "offline"},
		{Sequence: 1, Time: time.Date(2026, 5, 29, 12, 1, 0, 0, time.UTC), GatewayID: "gw-1", Reason: "gateway_lifecycle_changed", Message: "online"},
	} {
		if err := db.SaveTraceEntry(entry); err != nil {
			t.Fatal(err)
		}
	}

	assertTableCount(t, db.db, "trace_journal", 2)
}

func TestTraceEntriesReadsPersistedGenericJournal(t *testing.T) {
	db := openTestDB(t)

	for _, entry := range []trace.Entry{
		{Sequence: 2, GatewayID: "gw-2", Reason: "mqtt_output", Direction: "out", Transport: "mqtt", Topic: "gateway/gw-2/events/meter-readings"},
		{Sequence: 1, GatewayID: "gw-1", Reason: "gateway_lifecycle_changed", Message: "offline"},
	} {
		if err := db.SaveTraceEntry(entry); err != nil {
			t.Fatal(err)
		}
	}

	entries, err := db.TraceEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries len = %d, want 2", len(entries))
	}
	if entries[0].Sequence != 1 || entries[0].Reason != "gateway_lifecycle_changed" {
		t.Fatalf("first persisted entry = %+v, want sequence-ordered lifecycle entry", entries[0])
	}
	if entries[1].Sequence != 2 || entries[1].Topic != "gateway/gw-2/events/meter-readings" {
		t.Fatalf("second persisted entry = %+v, want MQTT output entry", entries[1])
	}
}

func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	return db
}

func assertEmptyTable(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	assertTableCount(t, db, table, 0)
}

func assertTableCount(t *testing.T, db *sql.DB, table string, want int) {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("%s count = %d, want %d", table, count, want)
	}
}
