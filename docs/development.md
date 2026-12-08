# Development

## Background

The webhook follows the structure and behaviour of
[external-dns-hetzner-webhook][hetzner], minus what HostUp cannot support
(Hetzner labels and the zone-file bulk mode). It is written from scratch and
licensed Apache-2.0. It is sized for a few zones with a few hundred
records: 1-3 zones and 100-300 records were the design target.

[hetzner]: https://github.com/mconfalonieri/external-dns-hetzner-webhook

Design decisions:

| Topic                | Decision                                            |
| -------------------- | --------------------------------------------------- |
| ExternalDNS          | Built against `sigs.k8s.io/external-dns` v0.24.0    |
| Logging              | `log/slog`, text format                             |
| Record types         | A, AAAA, CNAME, MX, NS, SRV, TXT, TLSA; no CAA      |
| Apex CNAME           | Written as ALIAS; apex ALIAS read back as CNAME     |
| Other ALIAS          | CNAME with the `alias` property, both ways          |
| Refused change (4xx) | `ApplyChanges` fails; ExternalDNS retries next loop |
| TTL out of range     | Clamped to 60..86400 in `AdjustEndpoints`           |
| Mixed TTLs in a set  | Report the lowest; the next update aligns them      |
| Request budget       | Refuse locally when used up (fail fast)             |
| Read answered `500`  | Taken for a used-up key: pause for one window       |
| Distribution         | Forgejo repo and package registry, goreleaser       |
| Docs                 | mkdocs, kept in the repository; generated README    |

## Layout

| Path                       | Contents                                      |
| -------------------------- | --------------------------------------------- |
| `cmd/webhook`              | `main`: sockets, signals, wiring              |
| `internal/hostup`          | Configuration from the environment            |
| `internal/hostup/api`      | HostUp API client, errors, request budget     |
| `internal/hostup/provider` | The ExternalDNS provider                      |
| `internal/server`          | Socket options, health and metrics socket     |
| `internal/metrics`         | Prometheus metrics                            |
| `scripts/api-probe`        | curl scripts for probing the HostUp API       |
| `test/e2e`                 | End-to-end test with kind and the chart       |

## How it works

**Reading.** `Records` lists the zones (cached for `ZONE_CACHE_TTL`
seconds if set), drops those the domain filter excludes, and reads every
record of each remaining zone. Records are grouped into one endpoint per
name and type, converted to ExternalDNS's formats (punycode names, MX as
`priority host`, SRV as `priority weight port target`, TLSA with
lower-case data, ALIAS as CNAME, with the `alias` property outside the
apex), and records the webhook does not manage are skipped.

**Adjusting.** `AdjustEndpoints` brings desired endpoints into the same
form: punycode names, no trailing dots, unquoted and joined TXT values,
canonical TLSA values, the `alias` property only where `Records` reports
it, and clamped TTLs, so the plan only contains real differences. Whether
a name is a zone apex comes from the zones `Records` read just before.

**Writing.** `ApplyChanges` reuses the records read by `Records` if they
are less than 30 seconds old (ExternalDNS calls it right after), and
otherwise reads them again. It matches each change to the zone with the
longest matching name, converts every change before calling the API, and
then runs all deletes, then all creates, then all updates, stopping at the
first error. Updates are diffs: kept values with a new TTL are updated,
removed values are rewritten in place into added ones, and the rest are
deleted or created. A CNAME endpoint covers both CNAME and ALIAS records
of its name, so a switch between the two is one in-place update. The
cached records are dropped after every apply.

**API client.** GET requests are retried twice on 429 and 5xx answers,
with a growing pause and honouring `Retry-After` up to 30 seconds. Writes
are never retried, since a failed change may still have been applied.
Every request first takes a slot from a sliding 5-minute window of
`REQUEST_BUDGET` requests (300 by default, HostUp's limit); when none is
left, the request fails without reaching HostUp. A GET answered with
`500 internal_error` is not retried: HostUp answers a used-up key that
way, so all requests pause for one whole window, the shortest pause known
to cover HostUp's window. This also covers a restart, when the count
starts again at zero while HostUp's window carries on.

**Shutdown.** On SIGINT or SIGTERM the health and readiness probes start
failing and the webhook socket stops accepting connections. Requests in
progress, such as an `ApplyChanges` halfway through its API calls, get
`SHUTDOWN_TIMEOUT` to finish before the process exits. The webhook socket
is served with the handlers of ExternalDNS's `StartHTTPApi`, but by the
webhook's own `http.Server`, because `StartHTTPApi` has no way to stop
it.

## Tooling

Go and goreleaser are pinned in `mise.toml`. Put a HostUp API key for
manual tests in a gitignored `mise.local.toml`:

```toml
[env]
HOSTUP_API_KEY = "sk_live_..."
```

| Target                 | Does                                           |
| ---------------------- | ---------------------------------------------- |
| `make static-analysis` | golangci-lint (gofumpt, lll at 80) and go vet  |
| `make unit-test`       | Unit tests with the race detector              |
| `make license-check`   | Dependency licenses                            |
| `make build`           | Binary in `build/bin/`                         |
| `make docker-build`    | Images from `localbuild.Dockerfile`; see below |
| `make release-check`   | Snapshot release, image included, no publish   |

`make docker-build` builds amd64 and arm64, which needs a buildx builder
with the `docker-container` driver or the containerd image store. For one
local image: `make docker-build PLATFORMS=linux/amd64 BUILD_FLAGS=--load`.

The documentation site is built from `docs/` with `mkdocs build`, which
needs `mkdocs-material` and `mkdocs-macros-plugin`.

## Tests

- **Unit tests** cover the API client against `httptest` servers and the
  provider against an in-memory fake of the observed HostUp behaviour.
- **API probes**: `scripts/api-probe/hostup.sh METHOD PATH [BODY]` calls
  the API with the key from the environment. Name test records below an
  `_edns-probe` label; `scripts/api-probe/cleanup.sh ZONE_ID` deletes all
  of them. What the probes found is in
  [HostUp API notes](hostup-api-notes.md).
- **Live API test**: `TestLiveRoundTrip` runs the provider against a real
  zone: it creates records of every supported type below
  `_edns-probe-live` (SRV, multi-string TXT, IDN names and targets, a
  wildcard, a non-apex ALIAS, and an apex ALIAS unless the apex has one),
  updates some of them and deletes them all, and checks after each step
  that the records read back match the adjusted endpoints. It catches
  HostUp changing its answers, such as SRV `weight` and `port` moving out
  of `value`. It is skipped with `-short` (as in `make unit-test`) and
  unless `HOSTUP_API_KEY` and `HOSTUP_TEST_ZONE` are set, and costs about
  60 requests of the key's budget. Run it with
  `HOSTUP_TEST_ZONE=example.com go test -count=1 -run TestLiveRoundTrip
  ./internal/hostup/provider`.
- **End-to-end**: `test/e2e/README.md` runs ExternalDNS with the webhook in
  kind against a real zone. Last run for v0.2.0: create, update, apex,
  TLSA, non-apex ALIAS, multi-string TXT, wildcard, restart without
  changes (with a graceful shutdown), and delete. Recovery after the key
  was blocked was last run for v0.1.0.

## CI and releases

Forgejo Actions run on the runner labels `docker` and `dind`:

- `ci.yml` (push to `main`, pull requests; `docker`, in a pinned `node`
  image): static analysis, unit tests, license check, build.
- `docs.yml` (docs changes, tags `v*`; `docker`, in a pinned `node`
  image): `mkdocs build --strict`, with the latest `v*` tag as the image
  tag in the examples. Pushes to `main`, tags and manual runs publish the
  site to <https://pages.josefssonit.se/external-dns-hostup-webhook/> with
  `git-pages-cli`; pull requests only build it.
- `release.yml` (tags `v*`; `dind`): goreleaser builds the binary and the
  image, pushes it to `git.josefssonit.se/s0undy/external-dns-hostup-webhook`
  and `ghcr.io/s0undy/external-dns-hostup-webhook`, and creates the
  Forgejo release. It needs two Actions secrets: `RELEASE_TOKEN`, a
  Forgejo access token with `write:package` and `write:repository`, and
  `GHCR_TOKEN`, a GitHub classic token with `write:packages` (GHCR does
  not accept fine-grained tokens).

To release, set the new version in `README.md` (the note and the image
tag in the example), commit, and push a `v*` tag. goreleaser's precheck
(`scripts/release_precheck.sh`) fails if `go mod tidy` or `make fmt`
change anything.

Releases are built for amd64 and arm64. The runner nodes (Talos) have no
`binfmt_misc`, so QEMU cannot be set up, and none is needed: goreleaser
cross-compiles the binary and the `Dockerfile` only copies it into the
base image. A `RUN` step in the `Dockerfile` would need emulation for
arm64 and fail.

Renovate keeps dependencies current (`renovate.json`).
