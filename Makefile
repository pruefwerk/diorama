GO ?= go
GOCACHE ?= $(CURDIR)/.cache/go-build
GOVULNCHECK ?= $(shell $(GO) env GOPATH)/bin/govulncheck
HELM ?= helm
DOCKER ?= docker
KIND ?= kind
KUTTL ?= kubectl kuttl
EMQX_IMAGE ?= emqx:5.8.8
IMAGE_REPOSITORY ?= diorama
IMAGE_TAG ?= local
IMAGE_PULL_POLICY ?= IfNotPresent
IMAGE_VERSION ?= dev
IMAGE_REVISION ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
KIND_CLUSTER ?= kind

.PHONY: demo scenario runtime-kernel test vet race integration mqtt-telemetry-integration emqx-image helm-template helm-lint compose-config docker-build kind-load kuttl-test public-scan vulncheck verify release-check

demo:
	$(GO) run ./cmd/diorama validate examples/house-and-factory.yaml
	env GOCACHE=$(GOCACHE) $(GO) test ./internal/v01

scenario:
	env GOCACHE=$(GOCACHE) $(GO) test ./internal/scenario/...

runtime-kernel:
	env GOCACHE=$(GOCACHE) $(GO) test ./internal/simruntime/... ./internal/transcript/...

test:
	env GOCACHE=$(GOCACHE) $(GO) test ./...

vet:
	env GOCACHE=$(GOCACHE) $(GO) vet ./...

race:
	env GOCACHE=$(GOCACHE) $(GO) test -race ./internal/runtime

integration:
	env GOCACHE=$(GOCACHE) CGO_ENABLED=0 $(GO) test -tags integration ./internal/runtime -run TestMVPGatewayScenariosWith -count=1 -v

mqtt-telemetry-integration:
	env GOCACHE=$(GOCACHE) CGO_ENABLED=0 $(GO) test -tags integration ./internal/mqtttelemetry -run TestPublisherPublishesTelemetryToMosquitto -count=1 -v

emqx-image:
	$(DOCKER) manifest inspect $(EMQX_IMAGE) >/dev/null

helm-template:
	$(HELM) template diorama deployments/helm >/dev/null
	$(HELM) template diorama deployments/helm --set emqx.enabled=true >/dev/null
	$(HELM) template diorama deployments/helm | grep -q 'checksum/config:'
	$(HELM) template diorama deployments/helm --set-string 'podAnnotations.example\.com/foo=bar' | grep -q 'example.com/foo: bar'
	$(HELM) template diorama deployments/helm | grep -q 'automountServiceAccountToken: false'
	$(HELM) template diorama deployments/helm | grep -q 'terminationGracePeriodSeconds: 30'
	$(HELM) template diorama deployments/helm --set podDisruptionBudget.enabled=true | grep -q 'kind: PodDisruptionBudget'
	$(HELM) template diorama deployments/helm --set-string priorityClassName=simulators | grep -q 'priorityClassName: "simulators"'
	$(HELM) template diorama deployments/helm --set-string controlApi.bearerToken=secret | grep -q 'name: DIORAMA_CONTROL_BEARER_TOKEN'
	$(HELM) template diorama deployments/helm --set-string controlApi.bearerTokenSecretName=diorama-control --set-string controlApi.bearerTokenSecretKey=token | grep -q 'secretKeyRef:'
	$(HELM) template diorama deployments/helm --set-string mqtt.brokerUrl=ssl://broker.example:8883 --set-string mqtt.existingSecretName=diorama-mqtt-auth --set mqtt.tls.enabled=true --set-string mqtt.tls.existingSecretName=diorama-mqtt-tls --set-string mqtt.tls.certSecretKey=tls.crt --set-string mqtt.tls.keySecretKey=tls.key --set-string mqtt.tls.serverName=broker.example | grep -q 'name: DIORAMA_MQTT_USERNAME'
	$(HELM) template diorama deployments/helm --set-string mqtt.brokerUrl=ssl://broker.example:8883 --set-string mqtt.existingSecretName=diorama-mqtt-auth --set mqtt.tls.enabled=true --set-string mqtt.tls.existingSecretName=diorama-mqtt-tls --set-string mqtt.tls.certSecretKey=tls.crt --set-string mqtt.tls.keySecretKey=tls.key --set-string mqtt.tls.serverName=broker.example | grep -q 'name: mqtt-tls'
	! $(HELM) template diorama deployments/helm --set-string mqtt.tls.certFile=/cert.pem 2>/dev/null
	! $(HELM) template diorama deployments/helm --set-string mqtt.tls.existingSecretName=diorama-mqtt-tls --set-string mqtt.tls.certSecretKey=tls.crt 2>/dev/null

helm-lint:
	$(HELM) lint deployments/helm

compose-config:
	$(DOCKER) compose -f deployments/docker-compose/compose.yaml config >/dev/null
	$(DOCKER) compose -f deployments/docker-compose/v01.yaml config >/dev/null

docker-build:
	$(DOCKER) build \
		--build-arg IMAGE_VERSION=$(IMAGE_VERSION) \
		--build-arg IMAGE_REVISION=$(IMAGE_REVISION) \
		-f deployments/docker-compose/Dockerfile \
		-t $(IMAGE_REPOSITORY):$(IMAGE_TAG) .

kind-load:
	$(KIND) load docker-image --name $(KIND_CLUSTER) $(IMAGE_REPOSITORY):$(IMAGE_TAG)

kuttl-test:
	cd deployments/helm/tests/kuttl && \
	DIORAMA_IMAGE_REPOSITORY=$(IMAGE_REPOSITORY) \
	DIORAMA_IMAGE_TAG=$(IMAGE_TAG) \
	DIORAMA_IMAGE_PULL_POLICY=$(IMAGE_PULL_POLICY) \
	$(KUTTL) test

public-scan:
	! rg -n "ErrConfigLoadingNotImplement[e]d|not implemented ye[t]|SYSTEM_REBOO[T]|wm/de[v]|v[o]dafone|m[c]as\\.ms|github\\.com\\.m[c]as\\.ms|smart[s]amm|020000010000BE7[5]|2130692[2]|Apache-2\\.0|Apache License|independent open-source simulator framework" . --hidden --glob '!.git/**' --glob '!.direnv/**' --glob '!.cache/**' --glob '!LICENSE' --glob '!SECURITY.md' --glob '!Makefile'

vulncheck:
	env GOCACHE=$(GOCACHE) $(GOVULNCHECK) ./...

verify: test vet race helm-template helm-lint

release-check: verify public-scan vulncheck compose-config emqx-image integration docker-build kind-load kuttl-test
