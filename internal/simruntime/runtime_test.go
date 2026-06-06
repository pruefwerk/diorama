package simruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"diorama/internal/scenario"
	"diorama/internal/transcript"
)

func TestRuntimeFixedTickEmitsGatewayFaultsAndCompletion(t *testing.T) {
	plan := testPlan()
	writer := &transcript.MemoryWriter{}
	rt := Runtime{
		Plan:       plan,
		Transcript: writer,
		Now:        fixedWallTime,
	}
	if err := rt.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	events := writer.Snapshot()
	assertEvent(t, events, EventTick, 0, "runtime", "")
	assertEvent(t, events, EventGatewayOnline, 0, "gateway", "gw-factory")
	assertEvent(t, events, EventFaultApplied, 30*time.Second, "fault", "factory-controller")
	assertEvent(t, events, EventFaultRecovered, time.Minute, "fault", "factory-controller")
	assertEvent(t, events, EventCompleted, 2*time.Minute, "runtime", "")
	if got := countEvents(events, EventTick); got != 121 {
		t.Fatalf("tick count = %d, want 121 for inclusive 0s..2m fixed tick", got)
	}
}

func TestRuntimeFastClockDoesNotSleep(t *testing.T) {
	plan := testPlan()
	plan.Runtime.Clock.Mode = scenario.ClockModeFast
	var sleeps []time.Duration
	rt := Runtime{
		Plan:       plan,
		Transcript: &transcript.MemoryWriter{},
		Now:        fixedWallTime,
		Sleep: func(d time.Duration) {
			sleeps = append(sleeps, d)
		},
	}
	if err := rt.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sleeps) != 0 {
		t.Fatalf("fast clock slept: %+v", sleeps)
	}
}

func TestRuntimeEmitsScheduledEventsBetweenTicks(t *testing.T) {
	plan := testPlan()
	plan.Runtime.Duration = 2 * time.Second
	plan.Faults = []scenario.FaultPlan{
		{At: 1500 * time.Millisecond, Target: "factory-controller", Kind: scenario.FaultKindWarning},
	}
	writer := &transcript.MemoryWriter{}
	rt := Runtime{
		Plan:       plan,
		Transcript: writer,
		Now:        fixedWallTime,
	}
	if err := rt.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	events := writer.Snapshot()
	assertEvent(t, events, EventFaultApplied, 1500*time.Millisecond, "fault", "factory-controller")
	if got := countEvents(events, EventTick); got != 3 {
		t.Fatalf("tick count = %d, want 3 for 0s, 1s, and 2s", got)
	}
}

func TestRuntimeRealTimeClockSleepsBetweenTicks(t *testing.T) {
	plan := testPlan()
	plan.Runtime.Duration = 2 * time.Second
	plan.Runtime.Clock.Mode = scenario.ClockModeRealTime
	var sleeps []time.Duration
	rt := Runtime{
		Plan:       plan,
		Transcript: &transcript.MemoryWriter{},
		Now:        fixedWallTime,
		Sleep: func(d time.Duration) {
			sleeps = append(sleeps, d)
		},
	}
	if err := rt.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sleeps) != 2 || sleeps[0] != time.Second || sleeps[1] != time.Second {
		t.Fatalf("real-time sleeps = %+v, want two 1s sleeps", sleeps)
	}
}

func TestRuntimeReturnsContextCancellation(t *testing.T) {
	plan := testPlan()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rt := Runtime{
		Plan:       plan,
		Transcript: &transcript.MemoryWriter{},
		Now:        fixedWallTime,
	}
	if err := rt.Run(ctx); err != context.Canceled {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

func TestRuntimePassesAssertions(t *testing.T) {
	plan := testPlan()
	at := 30 * time.Second
	plan.Assertions = []scenario.AssertionPlan{
		{
			Name: "fault-is-applied",
			Expect: scenario.AssertionExpectPlan{
				Event:  EventFaultApplied,
				Target: "factory-controller",
				At:     &at,
			},
		},
	}
	writer := &transcript.MemoryWriter{}
	rt := Runtime{
		Plan:       plan,
		Transcript: writer,
		Now:        fixedWallTime,
	}
	if err := rt.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertEvent(t, writer.Snapshot(), EventAssertionPassed, 2*time.Minute, "assertion", "fault-is-applied")
}

func TestRuntimeFailsMissingAssertions(t *testing.T) {
	plan := testPlan()
	at := 45 * time.Second
	plan.Assertions = []scenario.AssertionPlan{
		{
			Name: "missing-fault",
			Expect: scenario.AssertionExpectPlan{
				Event:  EventFaultApplied,
				Target: "factory-controller",
				At:     &at,
			},
		},
	}
	writer := &transcript.MemoryWriter{}
	rt := Runtime{
		Plan:       plan,
		Transcript: writer,
		Now:        fixedWallTime,
	}
	err := rt.Run(context.Background())
	if err == nil {
		t.Fatal("Run succeeded with missing assertion")
	}
	if !strings.Contains(err.Error(), "missing-fault") {
		t.Fatalf("Run error = %q, want assertion name", err)
	}
	assertEvent(t, writer.Snapshot(), EventAssertionFailed, 2*time.Minute, "assertion", "missing-fault")
}

func TestRuntimeSendsEventsToObservers(t *testing.T) {
	observer := &recordingObserver{}
	rt := Runtime{
		Plan:       testPlan(),
		Transcript: &transcript.MemoryWriter{},
		Observers:  []Observer{observer},
		Now:        fixedWallTime,
	}
	if err := rt.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertEvent(t, observer.events, EventGatewayOnline, 0, "gateway", "gw-factory")
	assertEvent(t, observer.events, EventFaultApplied, 30*time.Second, "fault", "factory-controller")
}

func TestRuntimeReturnsObserverErrors(t *testing.T) {
	observerErr := errors.New("publish failed")
	rt := Runtime{
		Plan:       testPlan(),
		Transcript: &transcript.MemoryWriter{},
		Observers:  []Observer{failingObserver{err: observerErr}},
		Now:        fixedWallTime,
	}
	if err := rt.Run(context.Background()); !errors.Is(err, observerErr) {
		t.Fatalf("Run error = %v, want %v", err, observerErr)
	}
}

func TestJSONLTranscriptWriter(t *testing.T) {
	var buf bytes.Buffer
	writer := transcript.NewJSONLWriter(&buf)
	if err := writer.Write(transcript.Event{
		SimulationTime: 30 * time.Second,
		WallTime:       fixedWallTime(),
		Type:           EventFaultApplied,
		Source:         "fault",
		Target:         "factory-controller",
		Payload:        map[string]any{"kind": "warning"},
	}); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &got); err != nil {
		t.Fatal(err)
	}
	if got["simTime"] != "30s" || got["type"] != EventFaultApplied || got["target"] != "factory-controller" {
		t.Fatalf("transcript record = %+v", got)
	}
}

type recordingObserver struct {
	events []Event
}

func (o *recordingObserver) Observe(_ context.Context, event Event) error {
	o.events = append(o.events, event)
	return nil
}

type failingObserver struct {
	err error
}

func (o failingObserver) Observe(context.Context, Event) error {
	return o.err
}

func assertEvent(t *testing.T, events []transcript.Event, eventType string, simTime time.Duration, source, target string) {
	t.Helper()
	for _, event := range events {
		if event.Type == eventType && event.SimulationTime == simTime && event.Source == source && event.Target == target {
			return
		}
	}
	t.Fatalf("missing event type=%s simTime=%s source=%s target=%s in %+v", eventType, simTime, source, target, events)
}

func countEvents(events []transcript.Event, eventType string) int {
	var count int
	for _, event := range events {
		if event.Type == eventType {
			count++
		}
	}
	return count
}

func fixedWallTime() time.Time {
	return time.Date(2026, 6, 6, 12, 0, 0, 0, time.UTC)
}

func testPlan() *scenario.Plan {
	return &scenario.Plan{
		Version: scenario.VersionV02,
		Runtime: scenario.RuntimePlan{
			Duration: 2 * time.Minute,
			Clock: scenario.ClockPlan{
				Mode: scenario.ClockModeFixedTick,
				Tick: time.Second,
			},
		},
		Gateways: map[scenario.GatewayID]scenario.GatewayPlan{
			"gw-factory": {
				ID:      "gw-factory",
				Address: "0200000140000119",
				Online:  true,
			},
		},
		Devices: map[scenario.DeviceID]scenario.DevicePlan{
			"factory-controller": {
				ID:       "factory-controller",
				Gateway:  "gw-factory",
				Protocol: scenario.ProtocolModbus,
			},
		},
		Faults: []scenario.FaultPlan{
			{At: 30 * time.Second, Target: "factory-controller", Kind: scenario.FaultKindWarning, Reason: "simulated-device-timeout"},
			{At: time.Minute, Target: "factory-controller", Kind: scenario.FaultKindRecover},
		},
	}
}
