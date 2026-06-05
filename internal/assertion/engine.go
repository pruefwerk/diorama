package assertion

import (
	"fmt"
	"strings"

	"diorama/internal/scenario"
	"diorama/internal/transcript"
)

type Engine struct {
	assertions []scenario.AssertionPlan
	observed   map[string]transcript.Event
}

type Result struct {
	Name    string
	Passed  bool
	Message string
}

type Results []Result

func NewEngine(assertions []scenario.AssertionPlan) *Engine {
	return &Engine{
		assertions: append([]scenario.AssertionPlan(nil), assertions...),
		observed:   map[string]transcript.Event{},
	}
}

func (e *Engine) Observe(event transcript.Event) {
	if e == nil {
		return
	}
	for _, assertion := range e.assertions {
		if _, ok := e.observed[assertion.Name]; ok {
			continue
		}
		if matches(assertion.Expect, event) {
			e.observed[assertion.Name] = event
		}
	}
}

func (e *Engine) Results() Results {
	if e == nil {
		return nil
	}
	results := make(Results, 0, len(e.assertions))
	for _, assertion := range e.assertions {
		if event, ok := e.observed[assertion.Name]; ok {
			results = append(results, Result{
				Name:    assertion.Name,
				Passed:  true,
				Message: fmt.Sprintf("observed %s at %s", event.Type, event.SimulationTime),
			})
			continue
		}
		results = append(results, Result{
			Name:    assertion.Name,
			Passed:  false,
			Message: "expected event was not observed",
		})
	}
	return results
}

func (r Results) HasFailures() bool {
	for _, result := range r {
		if !result.Passed {
			return true
		}
	}
	return false
}

func (r Results) Error() string {
	if !r.HasFailures() {
		return ""
	}
	var lines []string
	for _, result := range r {
		if result.Passed {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s: %s", result.Name, result.Message))
	}
	return strings.Join(lines, "\n")
}

func matches(expect scenario.AssertionExpectPlan, event transcript.Event) bool {
	if expect.Event != "" && event.Type != expect.Event {
		return false
	}
	if expect.Source != "" && event.Source != expect.Source {
		return false
	}
	if expect.Target != "" && event.Target != expect.Target {
		return false
	}
	if expect.At != nil && event.SimulationTime != *expect.At {
		return false
	}
	return true
}
