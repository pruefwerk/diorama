# Diorama Helm Chart

This chart deploys the Virtual Diorama MVP.

The default chart expects an external MQTT broker at:

```text
tcp://emqx:1883
```

For development clusters, the chart can also deploy a simple EMQX pod by setting `emqx.enabled=true`.
The bundled EMQX pod disables MQTT listener authentication by default so simulator smoke tests can connect without broker credential setup. Use an external broker or override `emqx.env` for secured environments.
The bundled broker image defaults to `emqx:5.8.8`, which pins the chart to the latest EMQX open-source image line before the EMQX 5.9.0 licensing change. Review the upstream EMQX image license before changing this image.
When bundled EMQX is enabled and `mqtt.brokerUrl` remains at the default value, the chart points the simulator at the release-local EMQX Service automatically.
The simulator pod also waits for the bundled EMQX dashboard endpoint before starting, which avoids an avoidable startup crash while EMQX is still opening its MQTT listener.

## Render

```bash
helm template diorama deployments/helm
```

## Install With External MQTT Broker

```bash
helm upgrade --install diorama deployments/helm \
  --set image.repository=registry.example.com/diorama \
  --set image.tag=0.1.0 \
  --set mqtt.brokerUrl=tcp://emqx.default.svc.cluster.local:1883
```

## Install With Bundled EMQX For Development

```bash
helm upgrade --install diorama deployments/helm \
  --set image.repository=diorama \
  --set image.tag=local \
  --set emqx.enabled=true
```

## Check

```bash
kubectl port-forward svc/diorama 8080:8080
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8080/metrics
```

## Configuration

The chart stores the simulator config in a ConfigMap from `values.config`.
The chart also sets `DIORAMA_MQTT_BROKER_URL` and `DIORAMA_SQLITE_PATH` from values so deployments can change broker and state locations without replacing the full config document.
The simulator Deployment template includes a `checksum/config` pod annotation so ConfigMap changes roll pods during a Helm upgrade.
The simulator pod does not need Kubernetes API access, so `serviceAccount.automountToken` defaults to `false`.
Set `controlApi.bearerTokenSecretName` and `controlApi.bearerTokenSecretKey` to protect `/sim/*` endpoints with a bearer token from an existing Secret. For local-only runs, `controlApi.bearerToken` can set the token directly in rendered manifests. `/healthz`, `/readyz`, and `/metrics` remain unauthenticated for probes and scrapers.

Set `mqtt.existingSecretName` to read MQTT username/password from an existing Secret. Set `mqtt.tls.enabled=true` and use an `ssl://`, `tls://`, or `tcps://` broker URL to enable MQTT over TLS. For certificate material, prefer `mqtt.tls.existingSecretName`; the chart mounts that Secret at `/var/run/diorama/mqtt-tls` and points the simulator at the configured CA/client certificate keys.

Use an existing Secret for Control API bearer authentication:

```bash
kubectl create secret generic diorama-control --from-literal=token=change-me

helm upgrade --install diorama deployments/helm \
  --set controlApi.bearerTokenSecretName=diorama-control \
  --set controlApi.bearerTokenSecretKey=token
```

Use an existing Secret for secured MQTT:

```bash
kubectl create secret generic diorama-mqtt-auth \
  --from-literal=username=diorama \
  --from-literal=password=change-me

kubectl create secret generic diorama-mqtt-tls \
  --from-file=ca.crt=./ca.crt \
  --from-file=tls.crt=./client.crt \
  --from-file=tls.key=./client.key

helm upgrade --install diorama deployments/helm \
  --set mqtt.brokerUrl=ssl://broker.example:8883 \
  --set mqtt.existingSecretName=diorama-mqtt-auth \
  --set mqtt.tls.enabled=true \
  --set mqtt.tls.existingSecretName=diorama-mqtt-tls \
  --set mqtt.tls.certSecretKey=tls.crt \
  --set mqtt.tls.keySecretKey=tls.key \
  --set mqtt.tls.serverName=broker.example
```

Override the whole MVP config from a file:

```bash
helm upgrade --install diorama deployments/helm \
  --set-file config.mvp\\.yaml=./configs/mvp.yaml \
  --set mqtt.brokerUrl=tcp://emqx.default.svc.cluster.local:1883
```

## Persistence

The chart uses `emptyDir` by default for `/var/lib/diorama`.

Enable a PVC:

```bash
helm upgrade --install diorama deployments/helm \
  --set persistence.enabled=true \
  --set persistence.size=5Gi
```

The MVP still treats config as the startup source of truth unless a future explicit restore mode is added.

## Production Scheduling

The chart defaults to one simulator replica because the MVP does not implement
multi-replica gateway sharding. For production-like clusters, configure
standard Kubernetes scheduling and disruption controls explicitly:

```bash
helm upgrade --install diorama deployments/helm \
  --set priorityClassName=simulators \
  --set terminationGracePeriodSeconds=30 \
  --set podDisruptionBudget.enabled=true
```

Use `nodeSelector`, `tolerations`, `affinity`, and
`topologySpreadConstraints` when the simulator must run on a constrained node
pool or spread across topology domains. `probes.liveness` and
`probes.readiness` expose the HTTP probe timings used by the Deployment.

## KUTTL Test

The chart includes a KUTTL test that installs the simulator with bundled EMQX, asserts the rendered Kubernetes objects, and checks `/healthz`, `/readyz`, and `/sim/gateways` through the Kubernetes Service from temporary curl pods.
Each curl attempt uses a unique temporary pod name so retries do not depend on immediate pod deletion.

Prerequisites:

```text
kubectl
helm
kubectl-kuttl
curl
a Kubernetes cluster reachable through the current kubeconfig
a simulator image available to that cluster
```

Build the simulator image first:

```bash
make docker-build
```

For kind, load the image:

```bash
make kind-load
```

If the cluster is not named `kind`, pass the kind cluster name:

```bash
KIND_CLUSTER=diorama make kind-load
```

Run the test:

```bash
make kuttl-test
```

Override the simulator image used by the test:

```bash
IMAGE_REPOSITORY=registry.example.com/diorama \
IMAGE_TAG=0.1.0 \
IMAGE_PULL_POLICY=Always \
make kuttl-test
```

Override the curl image used by the health-check pod:

```bash
DIORAMA_CURL_IMAGE=registry.example.com/curl:8.10.1 \
make kuttl-test
```
