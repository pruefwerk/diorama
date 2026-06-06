package simruntime

import (
	"context"
	"errors"
	"sort"
	"time"

	"diorama/internal/assertion"
	"diorama/internal/scenario"
	"diorama/internal/transcript"
)

const (
	EventGatewayOnline   = "gateway.online"
	EventFaultApplied    = "fault.applied"
	EventFaultRecovered  = "fault.recovered"
	EventTick            = "runtime.tick"
	EventCompleted       = "runtime.completed"
	EventAssertionPassed = "assertion.passed"
	EventAssertionFailed = "assertion.failed"
)

var ErrPlanRequired = errors.New("scenario plan is required")

type Runtime struct {
	Plan       *scenario.Plan
	Transcript transcript.Writer
	Assertions *assertion.Engine
	Observers  []Observer
	Now        func() time.Time
	Sleep      func(time.Duration)
}

type Event = transcript.Event

type Observer interface {
	Observe(context.Context, Event) error
}

func (r *Runtime) Run(ctx context.Context) error {
	if r.Plan == nil {
		return ErrPlanRequired
	}
	writer := r.Transcript
	if writer == nil {
		writer = &transcript.MemoryWriter{}
	}
	now := r.Now
	if now == nil {
		now = time.Now
	}
	sleep := r.Sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	assertions := r.Assertions
	if assertions == nil {
		assertions = assertion.NewEngine(r.Plan.Assertions)
	}

	schedule := compileSchedule(r.Plan)
	tick := r.Plan.Runtime.Clock.Tick
	if tick <= 0 {
		tick = r.Plan.Runtime.Duration
	}
	timeline, tickTimes := buildTimeline(r.Plan.Runtime.Duration, tick, schedule)
	for i, simTime := range timeline {
		if err := ctx.Err(); err != nil {
			return err
		}
		if tickTimes[simTime] {
			if err := r.emit(ctx, writer, assertions, Event{SimulationTime: simTime, WallTime: now(), Type: EventTick, Source: "runtime"}); err != nil {
				return err
			}
		}
		for _, event := range schedule[simTime] {
			event.WallTime = now()
			if err := r.emit(ctx, writer, assertions, event); err != nil {
				return err
			}
		}
		if r.Plan.Runtime.Clock.Mode == scenario.ClockModeRealTime && i < len(timeline)-1 {
			sleep(timeline[i+1] - simTime)
		}
	}
	if err := r.emit(ctx, writer, assertions, Event{SimulationTime: r.Plan.Runtime.Duration, WallTime: now(), Type: EventCompleted, Source: "runtime"}); err != nil {
		return err
	}
	results := assertions.Results()
	for _, result := range results {
		eventType := EventAssertionPassed
		if !result.Passed {
			eventType = EventAssertionFailed
		}
		if err := r.emit(ctx, writer, nil, Event{
			SimulationTime: r.Plan.Runtime.Duration,
			WallTime:       now(),
			Type:           eventType,
			Source:         "assertion",
			Target:         result.Name,
			Payload: map[string]any{
				"message": result.Message,
			},
		}); err != nil {
			return err
		}
	}
	if results.HasFailures() {
		return results
	}
	return nil
}

func (r *Runtime) emit(ctx context.Context, writer transcript.Writer, assertions *assertion.Engine, event Event) error {
	if err := writer.Write(event); err != nil {
		return err
	}
	if assertions != nil {
		assertions.Observe(event)
	}
	for _, observer := range r.Observers {
		if observer == nil {
			continue
		}
		if err := observer.Observe(ctx, event); err != nil {
			return err
		}
	}
	return nil
}

func compileSchedule(plan *scenario.Plan) map[time.Duration][]Event {
	schedule := map[time.Duration][]Event{}
	for _, gateway := range sortedGateways(plan.Gateways) {
		if gateway.Online {
			schedule[0] = append(schedule[0], Event{
				SimulationTime: 0,
				Type:           EventGatewayOnline,
				Source:         "gateway",
				Target:         string(gateway.ID),
				Payload: map[string]any{
					"address": string(gateway.Address),
				},
			})
		}
	}
	for _, fault := range plan.Faults {
		eventType := EventFaultApplied
		if fault.Kind == scenario.FaultKindRecover {
			eventType = EventFaultRecovered
		}
		schedule[fault.At] = append(schedule[fault.At], Event{
			SimulationTime: fault.At,
			Type:           eventType,
			Source:         "fault",
			Target:         string(fault.Target),
			Payload: map[string]any{
				"kind":   string(fault.Kind),
				"reason": fault.Reason,
			},
		})
	}
	for simTime := range schedule {
		sort.SliceStable(schedule[simTime], func(i, j int) bool {
			if schedule[simTime][i].Type == schedule[simTime][j].Type {
				return schedule[simTime][i].Target < schedule[simTime][j].Target
			}
			return schedule[simTime][i].Type < schedule[simTime][j].Type
		})
	}
	return schedule
}

func buildTimeline(duration, tick time.Duration, schedule map[time.Duration][]Event) ([]time.Duration, map[time.Duration]bool) {
	times := map[time.Duration]struct{}{
		duration: {},
	}
	tickTimes := map[time.Duration]bool{}
	for simTime := time.Duration(0); simTime <= duration; simTime += tick {
		times[simTime] = struct{}{}
		tickTimes[simTime] = true
	}
	for simTime := range schedule {
		if simTime >= 0 && simTime <= duration {
			times[simTime] = struct{}{}
		}
	}
	out := make([]time.Duration, 0, len(times))
	for simTime := range times {
		out = append(out, simTime)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, tickTimes
}

func sortedGateways(gateways map[scenario.GatewayID]scenario.GatewayPlan) []scenario.GatewayPlan {
	out := make([]scenario.GatewayPlan, 0, len(gateways))
	for _, gateway := range gateways {
		out = append(out, gateway)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
