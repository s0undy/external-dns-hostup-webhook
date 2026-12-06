# AGENTS.md

This file provides guidance to AI coding agents when working with code in
this repository.

ExternalDNS webhook provider for HostUp DNS (Go, GPL-3.0-or-later). The
design rationale, layout and request flow are documented in
`docs/development.md`; observed HostUp API behaviour (which overrides
HostUp's published docs) is in `docs/hostup-api-notes.md`. Read those
before changing provider or client behaviour, and update them when
behaviour changes.

## Commands

Go and goreleaser versions are pinned in `mise.toml`.

```shell
make static-analysis   # golangci-lint (gofumpt, lll 80, misspell) + go vet
make fmt               # gofumpt -w
make unit-test         # gotestsum, -race -short -cover, reports in build/
make license-check     # go-licenses, ignores licenses/ignore-list.txt
make build             # build/bin/external-dns-hostup-webhook
make release-check     # goreleaser snapshot, no publish
make generate-readme   # README.md from README.tmpl.md
```

Single test: `go test -race ./internal/hostup/provider -run TestName`.

Live API test (real zone, about 60 requests of the key budget):
`HOSTUP_TEST_ZONE=example.com go test -count=1 -run TestLiveRoundTrip
./internal/hostup/provider`; skipped with `-short` or without the zone.

CI (`.forgejo/workflows/ci.yml`) runs static-analysis, unit-test,
license-check and build; docs changes run `mkdocs build --strict`.

## Architecture

- `cmd/webhook/main.go` wires everything: socket options and provider
  config from the environment, the API client, metrics, and the webhook
  socket: the handlers of `webhookapi.WebhookServer` from
  `sigs.k8s.io/external-dns` on an own `http.Server`, so that a signal
  lets requests in progress finish (`SHUTDOWN_TIMEOUT`). A separate
  metrics socket serves health, readiness and Prometheus metrics.
- `internal/hostup/api`: HTTP client. GETs retry on 429/5xx; writes never
  retry. Every request first takes a slot from `Budget` (sliding window,
  `REQUEST_BUDGET` requests / 5 min, at most 300) and fails locally when
  none is left, because HostUp answers an exhausted key with an
  indistinguishable `500` and blocks it. A GET answered with
  `500 internal_error` is taken for that block: it is not retried and
  `Budget.Exhaust` pauses all requests for a window.
- `internal/hostup/provider`: the ExternalDNS provider.
  - `provider.go`: `Records` reads zones and records into a `snapshot`
    that `ApplyChanges` reuses for 30s (`snapshotTTL`) to save requests;
    `mu` serialises the two. `AdjustEndpoints` normalises desired
    endpoints (punycode, no trailing dots, unquoted TXT, clamped TTL) so
    plans contain only real differences.
  - `convert.go`: HostUp records to endpoints and back. HostUp stores one
    record per value, so records are grouped per name+type. ALIAS is read
    as CNAME (with the `alias` property outside the apex); apex CNAME and
    CNAME with `alias=true` are written as ALIAS.
  - `changes.go`: `ApplyChanges` converts all changes up front
    (`planOperations`), then executes deletes, creates, updates in that
    order and stops at the first error. Updates are minimal diffs that
    rewrite changed values in place.
  - Tests use `fakeClient` (`fake_test.go`), an in-memory HostUp that
    mimics observed quirks (duplicate create returns the existing record,
    an update colliding with another record deletes the edited one). Keep
    it in step with `docs/hostup-api-notes.md`.
- `internal/hostup/configuration.go`: env config via
  `codingconcepts/env`; variables are documented in
  `docs/environment-variables.md`.

## Conventions

- Lines max 80 columns (enforced by `lll`, tab width 4), gofumpt
  formatting. Go files start with the SPDX GPL-3.0-or-later header.
- `README.md` is generated: edit `README.tmpl.md` (`{{ .Version }}`
  placeholder) and run `make generate-readme`.
- Releases are amd64 and arm64, without QEMU: keep `RUN` steps out of
  the `Dockerfile`. To release: regenerate the README for the new
  version, commit, push a `v*` tag.
  goreleaser's precheck fails if `go mod tidy` or `make fmt` change
  anything.
- Manual API testing: `scripts/api-probe/hostup.sh METHOD PATH [BODY]`
  with `HOSTUP_API_KEY` from the gitignored `mise.local.toml`. Name probe
  records below `_edns-probe`; `scripts/api-probe/cleanup.sh ZONE_ID`
  removes them. The probes hit a real zone and count against the key
  budget.
- End-to-end test with kind: `test/e2e/README.md`.
