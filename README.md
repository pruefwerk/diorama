![Diorama banner](assets/banner.png)

# Diorama

Diorama creates programmable miniature worlds for testing gateway and device behavior. It lets you stage virtual gateways, devices, telemetry, commands, faults, and timing conditions before real hardware is involved.

Use it when you need repeatable connected-device scenarios that are easy to observe, distort, reset, and run in CI.

The v0.2 scenario contract is documented in [docs/configuration/v0.2.md](docs/configuration/v0.2.md). It defines the deterministic runtime plan format used by the scenario runtime kernel.

## Quickstart

Start an MQTT broker:

```bash
docker compose -f deployments/docker-compose/v01.yaml up -d
```

Run the public v0.1 scenario:

```bash
go run ./cmd/diorama run examples/house-and-factory.yaml
```

Override local demo endpoints without editing YAML:

```bash
go run ./cmd/diorama run --mqtt tcp://localhost:1883 --transcript ./out/demo.jsonl examples/house-and-factory.yaml
```

Diorama starts a miniature world with one gateway, one heat meter, one sensor, and one faulting industrial device. It publishes telemetry over MQTT, handles a command request, injects a warning state, recovers, and writes a transcript of the staged behavior.

Expected summary:

```text
Diorama staged "house-and-factory"
telemetry published: 213
command responses: 1
faults applied: 1
recoveries: 1
transcript: ./out/house-and-factory.transcript.jsonl
```

```bash
head -20 out/house-and-factory.transcript.jsonl
```

Validate a scenario without running it:

```bash
go run ./cmd/diorama validate examples/house-and-factory.yaml
```

Check the demo contract without a live broker:

```bash
make demo
```

## v0.2 Runtime Kernel

The v0.2 path runs a compiled scenario plan through Diorama's deterministic runtime kernel, publishes structured MQTT telemetry for staged gateway/device events, writes a JSONL transcript, and evaluates assertions over emitted runtime events. MQTT telemetry topics are configurable templates. It does not execute Modbus protocol behavior yet.

```bash
go run ./cmd/diorama run examples/modbus-factory.yaml --clock fast --transcript ./out/modbus-factory.jsonl
```

The transcript records runtime ticks, gateway online state, scheduled faults, recoveries, assertion results, and completion. The command exits nonzero if a configured assertion is not observed:

```bash
head -20 out/modbus-factory.jsonl
```

## v0.1 Scenario Format

The public proof path uses one YAML file with `version: diorama.v0.1`. The canonical example is [examples/house-and-factory.yaml](examples/house-and-factory.yaml).

| Section | Purpose |
| --- | --- |
| `simulation` | Names the miniature world and sets deterministic `duration` and `tick` values. |
| `mqtt` | Sets the broker URL and client ID used by the run. |
| `gateways` | Defines virtual gateway IDs, public gateway addresses, and initial online state. |
| `devices` | Attaches stateful devices to gateways and defines protocol, metrics, and simple value behavior. |
| `commands` | Scripts one command/request interaction during the run. |
| `faults` | Applies warning and recovery transitions at deterministic simulation times. |
| `transcript` | Sets the JSONL transcript output path. |

The example stages one gateway, two wMBus-like devices, one Modbus-like industrial device, a scripted device-list command, a warning fault at `30s`, and recovery at `60s`.

## MQTT Topics

Diorama publishes telemetry to protocol-specific gateway topics:

```text
gateway/{gatewayAddress}/{protocol}
```

For v0.1 command proof, Diorama subscribes to request topics and publishes a response:

```text
gateway/{gatewayAddress}/ssapi/{protocol}/request/{customName}
gateway/{gatewayAddress}/ssapi/{protocol}/response/{customName}
```

The current command response is intentionally narrow: it proves that a staged gateway can receive a request and produce a deterministic response for visible devices.

## Transcript

Diorama writes newline-delimited JSON so each staged event can be inspected, diffed, or asserted in CI. The v0.1 transcript uses a small event vocabulary:

```text
gateway.online
telemetry.published
command.responded
fault.applied
fault.recovered
```

Example:

```json
{"time":"30s","type":"fault.applied","target":"factory-meter-1","kind":"warning","reason":"simulated-device-timeout"}
```

Common transcript fields:

| Field | Meaning |
| --- | --- |
| `time` | Deterministic simulation offset such as `10s` or `1m0s`. |
| `type` | Event type from the v0.1 vocabulary. |
| `gateway`, `address` | Gateway ID and public gateway address when relevant. |
| `device`, `protocol`, `metric`, `unit`, `value` | Telemetry context for published device values. |
| `target`, `kind`, `reason` | Fault and recovery context. |
| `topic`, `customName`, `payload` | MQTT command/response context. |

When a run completes, Diorama prints summary counts for telemetry, command responses, faults, recoveries, and the transcript path.

License: Internal Business Source Available License 1.0
(`LicenseRef-IBSA-Diorama-1.0`). This is not an open source license. Free
internal business use is permitted under the license terms. Commercial
redistribution, hosted services, product embedding, and similar external
offerings require a separate commercial license.

## Public Fixtures

The checked-in MVP configuration, golden transcripts, Helm values, and Docker Compose
config use synthetic identifiers and payloads. Keep public examples generic: do not add
non-public identifiers, captured payloads, private broker topics, credentials, or
organization-specific gateway profiles.

Diorama is an independent source-available simulator framework under
the `pruefwerk` organization. Its examples use synthetic data and generic
protocol surfaces.

## Current Usage

Run tests:

```bash
go test ./...
```

Run the local verification suite:

```bash
make verify
```

Run the public hygiene scan before publishing:

```bash
make public-scan
```

Validate the pinned bundled EMQX image:

```bash
make emqx-image
```

Run the EMQX-backed integration tests:

```bash
make integration
```

The tests cover the MVP scenarios against anonymous EMQX, authenticated EMQX, TLS-enabled EMQX, and authenticated TLS-enabled EMQX. They use `emqx:5.8.8` by default. This pins the bundled broker to the latest EMQX open-source image line before the EMQX 5.9.0 licensing change. Override the image when CI needs a different broker version:

```bash
DIORAMA_EMQX_IMAGE=emqx:5.8.8 \
make integration
```

Run the simulator with the included MVP config:

```bash
go run ./cmd/diorama
```

By default the binary loads:

```text
./configs/mvp.yaml
```

Override config directory or control API address:

```bash
DIORAMA_CONFIG_DIR=./configs \
DIORAMA_CONTROL_ADDR=:8080 \
go run ./cmd/diorama
```

Protect `/sim/*` endpoints with a bearer token:

```bash
DIORAMA_CONTROL_BEARER_TOKEN=change-me \
go run ./cmd/diorama
```

Override broker URL or SQLite state path without editing config:

```bash
DIORAMA_MQTT_BROKER_URL=tcp://localhost:1883 \
DIORAMA_SQLITE_PATH=/tmp/diorama/state.db \
go run ./cmd/diorama
```

Connect to a secured MQTT broker:

```bash
DIORAMA_MQTT_BROKER_URL=ssl://broker.example:8883 \
DIORAMA_MQTT_USERNAME=diorama \
DIORAMA_MQTT_PASSWORD=change-me \
DIORAMA_MQTT_TLS_ENABLED=true \
DIORAMA_MQTT_TLS_CA_FILE=/etc/diorama/mqtt/ca.crt \
DIORAMA_MQTT_TLS_SERVER_NAME=broker.example \
go run ./cmd/diorama
```

Check process and readiness:

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8080/metrics
```

`/readyz` returns `items.checks`. When readiness fails, the same envelope also
includes `activeServiceFailures` and structured `activeFailureDetails` entries.
`/metrics` returns Prometheus text metrics for readiness, configured gateways,
configured devices, active service failures, and per-gateway MQTT/device state.

Control API responses use this envelope:

```json
{
  "status": "ok",
  "items": {},
  "error": null
}
```

Useful local endpoints:

```bash
curl http://localhost:8080/sim/gateways
curl http://localhost:8080/sim/journal
curl http://localhost:8080/sim/assertions
curl -X POST http://localhost:8080/sim/reset
curl -X POST http://localhost:8080/sim/gateways/gw-alpha-001/remove
```

When `DIORAMA_CONTROL_BEARER_TOKEN` is set, include:

```bash
curl -H "Authorization: Bearer change-me" http://localhost:8080/sim/gateways
```

When SQLite is enabled, `/sim/journal` reads the durable trace journal.
Gateway snapshots include `gatewayId`, `identifier`, lifecycle and MQTT state,
connected device count, and grouped device summaries with `protocol`, `mode`,
`duplex`, and `count`.

Run with Docker Compose and EMQX:

```bash
docker compose -f deployments/docker-compose/compose.yaml up --build
```

See [deployments/docker-compose/README.md](deployments/docker-compose/README.md) for ports and overrides.

Build the deployment image and run the Helm/KUTTL smoke test against the current Kubernetes context:

```bash
make docker-build
make kuttl-test
```

`make docker-build` adds OCI image metadata. Override `IMAGE_VERSION` and
`IMAGE_REVISION` when building a tagged release image.

For kind clusters, load the local image first:

```bash
make kind-load
make kuttl-test
```

If the kind cluster is not named `kind`, pass the cluster name:

```bash
KIND_CLUSTER=diorama make kind-load
make kuttl-test
```

## Configuration Defaults

The validator fills these MVP defaults when fields are omitted:

| Field | Default |
| --- | --- |
| `runtime.lifecycle.rebootDisconnectDelay` | `1s` |
| `runtime.lifecycle.rebootDuration` | `10s` |
| `runtime.mailbox.gatewayCapacity` | `1024` |
| `runtime.mailbox.tellTimeout` | `5s` |
| `runtime.mailbox.overflowPolicy` | `traceAndDrop` |
| `gateways[].lifecycle.initialState` | `online` |
| `devices[].link.duplex` | `full` |
| `devices[].link.busyBehavior` | `traceAndDrop` |
| `templates.deviceListResponse.encoding` | `json` |
| `templates.deviceListResponse.content` | built-in generic device-list response |

## Status

The project currently provides:

```text
strict MVP config validation
YAML config loading
sample synthetic MVP config
gateway/device/topology runtime model
raw-replay stream parser
real MQTT client adapter
per-gateway MQTT sessions
device-list request handling
retained reboot command handling
raw-replay emission scheduler
half-duplex device link failure mode
SQLite state, assertion, trace journal, and MQTT projection persistence
Control API health/readiness/gateway/journal/assertion/reset endpoints
Control API bearer protection for simulator control endpoints
Prometheus text metrics endpoint
golden MQTT transcript runner
EMQX-backed end-to-end test
Docker Compose deployment
Helm chart and KUTTL deployment test
```

## Release Checklist

```bash
make release-check
```

`release-check` includes `govulncheck`; install it with:

```bash
go install golang.org/x/vuln/cmd/govulncheck@latest
```

`release-check` runs the local verification suite, public hygiene scan, Compose
validation, pinned EMQX image check, EMQX integration test, Docker image build,
and Helm/KUTTL deployment smoke test.

Tagged releases run the same gate in GitHub Actions and publish a container
image to GitHub Container Registry. Use semver-style tags:

```bash
git tag v0.1.0
git push origin v0.1.0
```

The published image uses OCI labels for version and revision. Locally, produce
the same metadata shape with:

```bash
IMAGE_VERSION=v0.1.0 IMAGE_REVISION="$(git rev-parse HEAD)" make docker-build
```
