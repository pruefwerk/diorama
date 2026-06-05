# Scenario Compatibility

Diorama scenario versions are explicit compatibility boundaries.

- Unknown scenario versions are refused.
- Unsupported fields are refused unless documented otherwise.
- `diorama.v0.2` is not backwards-compatible with the internal v0.1 proof config.
- Additive fields require documented defaults before they are accepted.
- Semantic changes require a new scenario version.
- Stable diagnostic codes and field paths should not change within a scenario version.

The runtime should eventually consume compiled `scenario.Plan` values, not raw YAML structs. This keeps parsing compatibility separate from execution behavior.
