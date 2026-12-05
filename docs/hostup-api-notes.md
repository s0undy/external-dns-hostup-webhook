# HostUp API notes

Observed behaviour of the HostUp API v2, probed on 2026-12-05 against a
real zone with the scripts in `scripts/api-probe/`. Where this differs from
the [published docs](https://developer.hostup.se/endpoints/domain-services/),
the observed behaviour wins and is what the webhook implements.

## Endpoints used

Base URL `https://cloud.hostup.se/api/v2`, authenticated with
`Authorization: Bearer <key>`. The key needs `read:dns` and `write:dns`.

| Call                                        | Use                       |
| ------------------------------------------- | ------------------------- |
| `GET /dns-zones?limit&cursor`               | List zones, cursor paging |
| `GET /dns-zones/{id}/records`               | All records, no paging    |
| `POST /dns-zones/{id}/records`              | Create one record         |
| `PUT /dns-zones/{id}/records/{recordId}`    | Replace one record        |
| `DELETE /dns-zones/{id}/records/{recordId}` | Delete one record         |

`POST`, `PUT` and `PATCH` need `Content-Type: application/json`.

## Zones

- `GET /dns-zones` returns `{data, hasMore, nextCursor}`. Zone objects have
  `id`, `name`, `status`, `kind`, `isDnsOnly`. `recordCount` is **not**
  returned, although the docs list it.
- A fresh zone's record list holds only the SOA. No apex NS records were
  returned, although the docs say they are.

## Record names

- Responses always use the full name without a trailing dot
  (`www.example.com`, apex `example.com`).
- Requests accept a relative name (`www`, `@`), a full name
  (`www.example.com`, the zone suffix is removed) and a trailing dot
  (`www.`). The webhook sends relative names.
- IDN: Unicode (`ö.x`) and punycode (`xn--nda.x`) are both accepted on
  write; responses always use **Unicode**. The same holds for host
  targets (a CNAME to `xn--nda.example.com` reads back as
  `ö.example.com`). The webhook converts names and targets to punycode on
  read.
- Wildcards: `*` as the whole first label (`*.x`) is accepted and read
  back unchanged. A `*` anywhere else is refused with a generic 400: in a
  label (`a-*.x`) or as a later label (`reg-a.*.x`).

## Record values

- A: `value` is the address, on write and read.
- CNAME, NS: `value` is the host. A trailing dot is stripped on write;
  reads have no trailing dot.
- MX: `value` is the host, `priority` is required. Reads return the same
  two fields.
- SRV: write `value` (target), `priority`, `weight` and `port`. Reads
  return `priority` and `value` = `"weight port target"`; `weight` and
  `port` are null.
- TXT: `value` is the text, see below.
- TLSA: `value` is `usage selector matching-type data`. The data is
  stored in lower case, and data split by spaces is joined. A usage over
  3, non-hex data, or data of the wrong length for the matching type is
  refused with a generic 400.
- CAA: `value` is `flags tag "value"`; the value must be quoted
  (`0 issue letsencrypt.org` is refused with a generic 400) and is stored
  and read back with the quotes.

TXT details:

- One pair of surrounding quotes is removed: `"abc"` is stored as `abc`.
- Several quoted strings are joined: `"one" "two"` is stored as `onetwo`,
  and so are `"one""two"`. Spaces inside the strings are kept, those
  between them dropped: `"one two"   "three"` is stored as
  `one twothree`.
- A value with an embedded `"` is refused with a generic 400.
- Backslashes, `;` and spaces are kept as sent.
- Values over 255 characters are accepted and read back in one piece.

ExternalDNS ownership TXT records parse without quotes
(`endpoint.NewLabelsFromStringPlain` trims them), so unquoted reads are fine.

## Record sets

- One record per value. Several records with the same name and type may
  have **different TTLs**.
- Creating a record identical in type, name and value returns the existing
  record with 201 (same ID).
- Creating a second A, AAAA or MX at a name returns 201 with a `warnings`
  entry (`same_name_address_records`, `same_name_mx_records`).

## SRV names

An SRV name whose third label starts with an underscore is refused with a
generic 400 (`_sip._tcp._x`), while `_sip._tcp`, `_sip._tcp.x` and
`_x._tcp` are accepted.

## Apex

- CNAME at the apex: always `409 dns_conflict`, even when only the SOA
  exists.
- ALIAS at the apex: accepted; several ALIAS values are accepted; an A
  record can coexist with ALIAS records.
- ALIAS is also accepted on non-apex names. A trailing dot in its target
  is stripped; an IP address as target is refused with a generic 400.
- An ALIAS and a CNAME cannot share a name: either order answers
  `409 dns_conflict`. A TXT record can share a name with an ALIAS.

## Updates and deletes

- `PUT` replaces the whole record: a missing `ttl` becomes 3600 and a
  missing `name` moves the record to the apex, so both are always sent.
  Changing TTL, value, priority, weight or port in place keeps the ID, and
  so does changing the type (CNAME to ALIAS was probed).
- `PUT` that makes the record equal to another one (type, name, value)
  deletes the edited record and returns the other record with **its** ID;
  a later `PUT` on the old ID answers `404 dns_record_not_found`.
- `DELETE` on an unknown record ID answers 204.

## Errors

All errors seen were `application/problem+json`:

```json
{
  "type": "https://developer.hostup.se/errors/dns_zone_not_found",
  "title": "DNS zone not found",
  "status": 404,
  "detail": "The requested DNS zone could not be found.",
  "instance": "/api/v2/dns-zones/zone_doesnotexist/records",
  "code": "dns_zone_not_found",
  "requestId": "aafcbb3d-fb75-40f5-8522-450c575c2529",
  "timestamp": "2026-12-05T14:21:27.710Z"
}
```

| Case                        | Status | `code`                 | `errors[]`  |
| --------------------------- | ------ | ---------------------- | ----------- |
| TTL 30                      | 400    | `invalid_request`      | `/ttl`      |
| MX without priority         | 400    | `invalid_request`      | `/priority` |
| TXT with embedded `"`       | 400    | `invalid_request`      | none        |
| CNAME next to an A, or apex | 409    | `dns_conflict`         | none        |
| CNAME and ALIAS at one name | 409    | `dns_conflict`         | none        |
| Invalid TLSA or bare CAA    | 400    | `invalid_request`      | none        |
| `*` not the first label     | 400    | `invalid_request`      | none        |
| Unknown zone                | 404    | `dns_zone_not_found`   | none        |
| Unknown record on `PUT`     | 404    | `dns_record_not_found` | none        |
| Key budget used up          | 500    | `internal_error`       | none        |

## Rate limits

- The key budget is 300 requests per 5 minutes. When it is used up, the API
  answers **`500 internal_error`** (detail: "An unexpected error occurred
  while loading DNS zones.") with **no `Retry-After`**. It cannot be told
  apart from a real server error.
- `X-RateLimit-Limit: 300`, `X-RateLimit-Remaining` and `X-RateLimit-Reset`
  (ISO 8601) are sent on every response, but they track a per-IP rolling
  limit, not the key budget: `Remaining` stayed above 140 while the key
  budget ran out. The webhook does not use them.

## Bulk DNS endpoint (not used)

`POST /api/v2/domains/bulk/dns` was evaluated for a bulk mode and left out;
see [Limitations](limitations.md#not-supported). Observed on 2026-12-05,
on a `linked` zone:

- The call answers `202` with a `dbj_` job, polled at `GET /api/jobs/{id}`
  (outside `/api/v2`). `data.status` goes `running`, then `completed`.
- `add` with 4 records in one zone finished within 4 seconds, with 40
  records in about 10 seconds: roughly 0.25 seconds per record.
- `add` of a record identical (type, name, value) to an existing one
  creates a **second** record and reports it as added, unlike
  `POST /dns-zones/{id}/records`.
- Relative names (`b1._edns-probe`) landed below the zone as expected, and
  TXT and MX values read back as with the per-record endpoint.

Documented but not probed: only `linked` zones are accepted, not
`dns_only`; `update` matches stored full names while `name` takes a
label, so it adds instead of replacing; `delete` works by whole name, type
or value; jobs are not atomic per zone; bulk calls are limited to 20 per
minute per IP, and each poll counts against the key budget.

## Open questions for HostUp

The published docs disagree with themselves or with what was observed:

- Whether record lists include `proxied` (the records-list and zone pages
  disagree). The webhook does not use it.
- Apex NS records are documented as listed, and SRV `weight` and `port` as
  separate fields; neither was observed.
- `recordCount` is documented on the zone list but not returned.
