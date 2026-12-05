# external-dns-hostup-webhook: development plan

An ExternalDNS webhook provider for HostUp DNS, with the same structure and
behaviour as [external-dns-hetzner-webhook][hetzner], minus the features
HostUp cannot support. Written from scratch, GPL-3.0.

[hetzner]: https://github.com/mconfalonieri/external-dns-hetzner-webhook

## Decisions

| Topic                | Decision                                            |
| -------------------- | --------------------------------------------------- |
| ExternalDNS          | Build against `sigs.k8s.io/external-dns` v0.24.0    |
| Go                   | 1.27.4, pinned in `mise.toml`                       |
| Module path          | see below                                           |
| Logging              | `log/slog`                                          |
| Record types         | A, AAAA, CNAME, SRV, TXT, NS, MX                    |
| Apex CNAME           | Written as ALIAS; apex ALIAS read back as CNAME     |
| Hetzner labels       | Dropped (HostUp records have no labels)             |
| `BULK_MODE`          | Dropped                                             |
| Refused change (4xx) | `ApplyChanges` fails; ExternalDNS retries next loop |
| TTL out of range     | Clamped to 60..86400 in `AdjustEndpoints`           |
| Mixed TTLs in a set  | Report the lowest; the next sync aligns them        |
| Rate-limit budget    | Fail fast when the local budget is used up          |
| Distribution         | Forgejo repo, Forgejo package registry, goreleaser  |
| Docs                 | mkdocs + generated README                           |
| Deployment           | Sidecar via the ExternalDNS chart; Flux example too |

Module path: `git.josefssonit.se/s0undy/external-dns-hostup-webhook`.

Expected scale: 1-3 zones, 100-300 records.

## HostUp API facts that shape the design

Base URL `https://cloud.hostup.se/api/v2`, `Authorization: Bearer sk_...`.
Scopes needed: `read:dns`, `write:dns`.

- `GET /dns-zones?limit&cursor`: zones, cursor paging (`hasMore`,
  `nextCursor`), limit 1-1000.
- `GET /dns-zones/{id}/records`: every record in one response, full
  names (IDN labels in Unicode), includes the SOA. SRV comes back as
  `priority` + `value` = `"weight port target"`.
- `POST /dns-zones/{id}/records`: one record per call, relative `name`
  (`@` for apex), separate `priority`/`weight`/`port`. Duplicate create
  returns the existing record (201).
- `PUT /dns-zones/{id}/records/{recordId}`: full replacement. Always send
  `name` and `ttl`. May return a different record ID (dedupe).
- `DELETE /dns-zones/{id}/records/{recordId}`: 204, even for unknown IDs.
- Errors are RFC 7807 Problem Details; branch on `code`.
- Key budget: 300 requests per 5 minutes. Over budget answers
  `500 internal_error` with no `Retry-After` (verified); wait five
  minutes. `X-RateLimit-*` headers track a per-IP limit, not the key.
- Only the first 200 customer records of a zone are published.

Consequences:

1. HostUp has one record per value; ExternalDNS has one endpoint per
   name+type with several targets. Records are grouped on read; updates
   are diffs (create added values, delete removed values, `PUT` kept
   values whose TTL changed; single-value types are changed with `PUT`).
2. Records fetched by `Records()` are reused by `ApplyChanges()` to save
   requests; a short TTL cache, invalidated after any write.
3. A local sliding-window request counter (300/5 min) refuses calls
   before HostUp would; its state is exported as metrics. A restart
   resets it, while HostUp's window carries on.
4. TXT ownership records double the record count. 300 records in one zone
   plus registry records exceed the 200-record live limit; the webhook
   warns and exports a metric. The first full sync of a large zone can
   need several 5-minute windows.

## Stages

Each stage ends with `make unit-test` and `make lint` passing.

### Stage 0: scaffolding ✅

- [x] `go.mod`, layout mirroring Hetzner's:
  `cmd/webhook`, `internal/hostup` (config), `internal/hostup/api`
  (client), `internal/hostup/provider`, `internal/server`,
  `internal/metrics`.
- [x] Makefile targets as in Hetzner (fmt, vet, lint, unit-test, build,
  docker-build, license-check), golangci-lint config, `.editorconfig`
  (tabs, width 4), GPL-3.0 `LICENSE`.

Exit: empty binary builds; CI-equivalent make targets run locally.

### Stage 1: API verification against the test zone ✅

Curl scripts in `scripts/api-probe/` (key from env, never committed).
Answer and record in `docs/hostup-api-notes.md`:

- [x] trailing dots in CNAME/MX/SRV/NS targets: accepted? returned?
- [x] TXT on read: quoted or not; how long values are split/joined;
  escaping of `"` and `\`
- [x] IDN names: accepted as punycode or Unicode; returned as?
- [x] `PUT` dedupe and the record ID it returns
- [x] ALIAS at apex: create, read back, replace with A
- [x] exact over-budget response (status, body, headers)
- [x] Problem Details shapes for 400/404/409

Exit: conversion rules for stages 4-5 are fixed by observed behaviour.
Result: [hostup-api-notes.md](hostup-api-notes.md).

### Stage 2: HostUp API client (`internal/hostup/api`) ✅

- [x] Typed zone/record structs, list zones (paging), list/create/update/
  delete records, `context` everywhere, request timeout.
- [x] Problem Details error type (`status`, `code`, `detail`, `requestId`).
- [x] Request budget counter; reads retried on 5xx/429 with backoff
  (honouring `Retry-After`), writes never retried.
- [x] Metrics hooks: calls by action and result, latency histogram.

Exit: unit tests against `httptest` cover every endpoint and error path.

### Stage 3: configuration, server, main ✅

- [x] Env configuration: `HOSTUP_API_KEY` (required), `HOSTUP_DEBUG`,
  `DRY_RUN`, `BATCH_SIZE` (zones per page, default 1000, max 1000),
  `MAX_FAIL_COUNT`, `ZONE_CACHE_TTL`, `DOMAIN_FILTER`,
  `EXCLUDE_DOMAIN_FILTER`, `REGEXP_DOMAIN_FILTER`,
  `REGEXP_DOMAIN_FILTER_EXCLUSION`, `WEBHOOK_HOST`/`PORT`,
  `METRICS_HOST`/`PORT`, `READ_TIMEOUT`, `WRITE_TIMEOUT`.
- [x] Metrics socket: `/health`, `/ready`, `/healthz`, `/metrics`.
- [x] Webhook socket via external-dns `api.StartHTTPApi`.
- [x] Graceful shutdown on SIGINT/SIGTERM.

Exit: binary starts, probes answer, negotiation returns the filter.

### Stage 4: read path ✅

- [x] `Zones()`: paging, domain filter, cache, `filtered_out_zones`.
- [x] `Records()`: group records into endpoints; convert names (full name),
  MX `priority host`, SRV `priority weight port target`, TXT quoting,
  apex ALIAS -> CNAME; skip unsupported types and apex NS/SOA
  (`skipped_records`); lowest TTL wins; 200-record-limit warning.
- [x] `AdjustEndpoints()`: IDN to ASCII, trailing-dot normalisation, TTL
  clamp.
- [x] `MAX_FAIL_COUNT` handling.

Exit: table-driven tests for every conversion, using a fake client.

### Stage 5: write path ✅

- [x] Map changes to zones (longest suffix), find matching record sets.
- [x] Build per-zone operations: creates, diffs for updates, deletes;
  apex CNAME -> ALIAS; MX/SRV field split; relative names.
- [x] Execute deletes, creates, updates (Hetzner order); stop on first
  error and return it; `DRY_RUN` logs only.
- [x] Invalidate the records cache after writes.

Exit: tests cover create/update/delete per type, multi-target diffs,
TTL-only changes, dedupe ID change, dry run, error propagation.
Also verified live against the test zone through the webhook socket:
create (A, TXT, MX, SRV), multi-value update with TTL change, apex CNAME
stored as ALIAS and read back as CNAME, and deletes.

### Stage 6: packaging and CI ✅

- [x] Distroless non-root `Dockerfile`, goreleaser (amd64 only since
  2026-12-05: the runner nodes lack binfmt_misc for QEMU), image and
  release on the Forgejo registry. `make release-check` builds the
  image locally; it was run and answered its probes.
- [x] Forgejo Actions: `ci.yml` (runner `docker`: static analysis, tests,
  license check, build) and `release.yml` (runner `dind`, on `v*` tags).
- [x] Forgejo Actions: `docs.yml` builds the site with `--strict`.
  CI and docs jobs were run locally in their pinned `node:24-trixie`
  container.
- [x] Renovate config.

Exit: a tag produces an amd64 image in the Forgejo registry.
- [x] `v0.1.0` released on 2026-12-05: CI, docs and release runs passed.
  The first attempt failed setting up QEMU (no binfmt_misc on the runner
  nodes); the tag was moved to the amd64-only fix.

### Stage 7: documentation ✅

- [x] mkdocs site mirroring Hetzner's pages: index, requirements,
  deployment (ExternalDNS chart sidecar values, rendered against chart
  1.24.0, and a Flux `HelmRelease` example), environment variables,
  endpoints, metrics, limitations (record types, 200-record limit, rate
  budget, apex ALIAS). `mkdocs build --strict` passes.
- [x] README generated from `README.tmpl.md` (`make generate-readme`).
- [x] Hosting: the docs live in the repository for now (decided
  2026-12-05); the site is only built by CI.

### Stage 8: end-to-end test ✅

kind cluster, ExternalDNS chart 1.24.0 with the sidecar, test zone,
records checked through the API. Manifests and steps: `test/e2e/`.

- [x] Create: A (two values), CNAME, MX, SRV, TXT, NS, with TXT registry
  records (`--txt-prefix=reg-%{record_type}.`).
- [x] Multi-target update and TTL update: values rewritten in place, one
  MX value added, the TXT record and its registry record deleted.
- [x] Apex CNAME stored as ALIAS, with its `reg-cname` registry record.
- [x] No churn: "All records are already up to date" after every sync and
  after a pod restart.
- [x] Budget exhaustion: with the key blocked by HostUp, ExternalDNS failed
  7 loops and recovered on its own, then applied pending deletes.
  (Refusing locally once the local budget is used up is unit-tested.)
- [x] Delete (`policy: sync`): the zone ended with only its SOA.

Findings, now in the docs: HostUp refuses SRV names whose third label
starts with `_`, and ExternalDNS's default 15-second webhook timeout is
too short for large batches (`--webhook-provider-write-timeout=55s`).

## Open items for HostUp support

- Records list includes `proxied` or not (pages disagree). Not needed by
  the webhook.
- Docs say apex NS records are listed and SRV `weight`/`port` are
  returned as fields; neither was observed.
