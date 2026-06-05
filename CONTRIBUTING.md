# Contributing

Thank you for considering a contribution.

## Ground Rules

- Keep examples synthetic. Do not contribute non-public identifiers, captured
  payloads, private broker topics, credentials, or organization-specific platform
  names.
- Keep gateway-visible behavior deterministic and covered by tests.
- Prefer small, focused changes.
- Discuss major protocol, config, or architecture changes in an issue first.

## Development

Run the default verification suite:

```bash
make verify
```

Run the public hygiene scan before publishing or opening a release PR:

```bash
make public-scan
```

Run the Go vulnerability check before publishing or opening a release PR:

```bash
go install golang.org/x/vuln/cmd/govulncheck@latest
make vulncheck
```

Validate Docker Compose changes when touching deployment files:

```bash
make compose-config
```

Validate the pinned bundled EMQX image before changing integration defaults:

```bash
make emqx-image
```

Run the EMQX-backed integration tests when Docker is available. They cover the
MVP scenarios with anonymous, authenticated, TLS-enabled, and authenticated
TLS-enabled MQTT broker access:

```bash
make integration
```

If your Docker daemon is not reachable through the default socket, set
`DOCKER_HOST` before running the integration test.

Run individual checks:

```bash
go test ./...
go vet ./...
```

Run the Helm/KUTTL deployment smoke test when a Kubernetes test cluster is
available:

```bash
make docker-build
make kind-load
make kuttl-test
```

Run the full release gate when Docker and a Kubernetes test cluster are
available:

```bash
make release-check
```

## License

Unless explicitly stated otherwise, contributions are submitted under the
Internal Business Source Available License 1.0
(`LicenseRef-IBSA-Diorama-1.0`) and the contribution terms in
[LICENSE](LICENSE).
