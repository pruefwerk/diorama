package runtime

import (
	"encoding/json"
	"fmt"
	"sync"

	storesqlite "diorama/internal/store/sqlite"
)

type AssertionResult struct {
	AssertionID string         `json:"assertionId"`
	ScenarioID  string         `json:"scenarioId"`
	Status      string         `json:"status"`
	Expected    map[string]any `json:"expected,omitempty"`
	Actual      map[string]any `json:"actual,omitempty"`
	Message     string         `json:"message,omitempty"`
}

type assertionJournal struct {
	mu      sync.Mutex
	results []AssertionResult
}

func newAssertionJournal() *assertionJournal {
	return &assertionJournal{}
}

func (j *assertionJournal) append(result AssertionResult) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.results = append(j.results, result)
}

func (j *assertionJournal) entries() []AssertionResult {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]AssertionResult(nil), j.results...)
}

func (r *Runtime) RecordAssertion(result AssertionResult) {
	r.assertions.append(result)
	if r.store != nil {
		if err := r.store.SaveAssertionResult(storesqlite.AssertionResult{
			AssertionID: result.AssertionID,
			ScenarioID:  result.ScenarioID,
			Status:      result.Status,
			Message:     result.Message,
			Expected:    marshalAssertionValue(result.Expected),
			Actual:      marshalAssertionValue(result.Actual),
		}); err != nil {
			r.recordRuntimeError(fmt.Errorf("assertion store failed: %w", err))
		}
	}
}

func (r *Runtime) AssertionResults() []AssertionResult {
	if r.store != nil {
		results, err := r.store.AssertionResults()
		if err == nil {
			out := make([]AssertionResult, 0, len(results))
			for _, result := range results {
				out = append(out, AssertionResult{
					AssertionID: result.AssertionID,
					ScenarioID:  result.ScenarioID,
					Status:      result.Status,
					Expected:    unmarshalAssertionValue(result.Expected),
					Actual:      unmarshalAssertionValue(result.Actual),
					Message:     result.Message,
				})
			}
			return out
		}
		r.recordRuntimeError(fmt.Errorf("assertion store failed: %w", err))
	}
	return r.assertions.entries()
}

func unmarshalAssertionValue(value string) map[string]any {
	if value == "" {
		return nil
	}
	out := map[string]any{}
	if err := json.Unmarshal([]byte(value), &out); err != nil {
		return map[string]any{"raw": value}
	}
	return out
}
