# Runtime Kernel

The v0.2 runtime kernel is the internal spine that turns a compiled scenario into ordered transcript events.

```text
scenario.Plan -> simruntime.Runtime -> transcript.Event -> transcript.Writer
```

`internal/scenario` owns YAML loading, validation, normalization, and compilation. The runtime kernel consumes only `scenario.Plan`, so it does not need to interpret raw YAML fields or repeat schema validation.

`internal/simruntime` owns the simulation timeline. It builds a deterministic sequence from fixed tick boundaries plus scheduled plan events. This means a scheduled event at `1500ms` is still emitted even when the clock tick is `1s`.

`internal/transcript` owns event recording. The JSONL writer serializes each event with simulation time, wall time, event type, source, target, and optional payload.

## Event Ordering

For a given simulation timestamp, the runtime currently writes:

1. `runtime.tick`, when the timestamp is a clock tick.
2. Scheduled plan events at that timestamp, sorted by event type and target.

The run ends with `runtime.completed` at the configured scenario duration.

## Current Scope

This kernel currently emits:

- runtime ticks
- gateway online events
- scheduled fault and recovery events
- runtime completion

It deliberately does not execute MQTT, live requests, protocol behavior, assertions, or CLI integration yet. Those layers should consume the same event spine rather than adding side channels.
