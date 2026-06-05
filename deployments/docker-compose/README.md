# Diorama Docker Compose

This Compose setup runs the MVP simulator with an EMQX broker for local development.

## Services

```text
emqx        MQTT broker, exposed on localhost:1883
diorama     Control API, exposed on localhost:8080
```

The simulator loads `./config/mvp.yaml` inside this directory. The Compose file also sets `DIORAMA_MQTT_BROKER_URL=tcp://emqx:1883` and `DIORAMA_SQLITE_PATH=/var/lib/diorama/state.db`, so the mounted config can be reused even if broker or state paths change later.
The bundled EMQX service disables MQTT listener authentication so local simulator scenarios can connect without broker credential setup.
It uses `emqx:5.8.8` by default, pinning the bundled broker to the latest EMQX open-source image line before the EMQX 5.9.0 licensing change.

## Start

From the repository root:

```bash
docker compose -f deployments/docker-compose/compose.yaml up --build
```

Validate the Compose file without starting containers:

```bash
make compose-config
```

Run in the background:

```bash
docker compose -f deployments/docker-compose/compose.yaml up --build -d
```

## Check

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8080/metrics
```

EMQX dashboard:

```text
http://localhost:18083
```

MQTT broker:

```text
tcp://localhost:1883
```

## Stop

```bash
docker compose -f deployments/docker-compose/compose.yaml down
```

Remove the simulator state volume as well:

```bash
docker compose -f deployments/docker-compose/compose.yaml down -v
```

## Overrides

```bash
DIORAMA_CONTROL_PORT=18080 \
DIORAMA_CONTROL_BEARER_TOKEN=change-me \
DIORAMA_MQTT_PORT=11883 \
DIORAMA_EMQX_DASHBOARD_PORT=28083 \
DIORAMA_SQLITE_PATH=/var/lib/diorama/custom-state.db \
docker compose -f deployments/docker-compose/compose.yaml up --build
```

Use a secured external MQTT broker:

```bash
DIORAMA_MQTT_BROKER_URL=ssl://broker.example:8883 \
DIORAMA_MQTT_USERNAME=diorama \
DIORAMA_MQTT_PASSWORD=change-me \
DIORAMA_MQTT_TLS_ENABLED=true \
DIORAMA_MQTT_TLS_CA_FILE=/config/ca.crt \
DIORAMA_MQTT_TLS_SERVER_NAME=broker.example \
docker compose -f deployments/docker-compose/compose.yaml up --build
```

When `DIORAMA_CONTROL_BEARER_TOKEN` is set, `/sim/*` endpoints require:

```bash
curl -H "Authorization: Bearer change-me" http://localhost:18080/sim/gateways
```

Override EMQX when CI or release validation requires a different broker version:

```bash
DIORAMA_EMQX_IMAGE=emqx:5.8.8 \
docker compose -f deployments/docker-compose/compose.yaml up --build
```
