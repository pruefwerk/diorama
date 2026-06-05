package assertion

import (
	"testing"
	"time"

	"diorama/internal/scenario"
	"diorama/internal/transcript"
)

func TestEnginePassesObservedAssertion(t *testing.T) {
	at := 30 * time.Second
	engine := NewEngine([]scenario.AssertionPlan{
		{
			Name: "fault-is-applied",
			Expect: scenario.AssertionExpectPlan{
				Event:  "fault.applied",
				Target: "factory-controller",
				At:     &at,
			},
		},
	})

	engine.Observe(transcript.Event{
		SimulationTime: at,
		Type:           "fault.applied",
		Source:         "fault",
		Target:         "factory-controller",
	})

	results := engine.Results()
	if len(results) != 1 || !results[0].Passed {
		t.Fatalf("results = %+v, want passing assertion", results)
	}
}

func TestEngineReportsMissingAssertion(t *testing.T) {
	at := time.Minute
	engine := NewEngine([]scenario.AssertionPlan{
		{
			Name: "recovery-is-staged",
			Expect: scenario.AssertionExpectPlan{
				Event:  "fault.recovered",
				Target: "factory-controller",
				At:     &at,
			},
		},
	})

	results := engine.Results()
	if !results.HasFailures() {
		t.Fatalf("results = %+v, want failure", results)
	}
	if got := results.Error(); got != "recovery-is-staged: expected event was not observed" {
		t.Fatalf("error = %q", got)
	}
}
