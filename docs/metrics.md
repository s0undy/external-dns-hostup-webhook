# Metrics

`/metrics` on the metrics socket exposes these metrics, plus the standard Go
runtime and process metrics.

## API calls

| Name                         | Type      | Labels   | Description            |
| ---------------------------- | --------- | -------- | ---------------------- |
| `successful_api_calls_total` | Counter   | `action` | Successful API calls   |
| `failed_api_calls_total`     | Counter   | `action` | Failed API calls       |
| `api_delay_hist`             | Histogram | `action` | API call duration (ms) |

`action` is one of `get_zones`, `get_records`, `create_record`,
`update_record` and `delete_record`.

## Zones and records

| Name                 | Type  | Labels | Description                         |
| -------------------- | ----- | ------ | ----------------------------------- |
| `filtered_out_zones` | Gauge | none   | Zones excluded by the domain filter |
| `skipped_records`    | Gauge | `zone` | Records not returned to ExternalDNS |
| `zone_records`       | Gauge | `zone` | Customer records in the zone        |
| `zone_record_limit`  | Gauge | `zone` | Records HostUp serves per zone      |

Records are skipped when ExternalDNS cannot manage them: the SOA, apex NS
records, record types other than A, AAAA, CNAME, MX, NS, SRV and TXT, and
records whose value cannot be read. When `zone_records` goes above
`zone_record_limit`, some records of the zone are not served; see
[Limitations](limitations.md#200-records-per-zone).

## Request budget

| Name                      | Type  | Description                          |
| ------------------------- | ----- | ------------------------------------ |
| `ratelimit_limit`         | Gauge | Requests allowed per 5 minutes       |
| `ratelimit_remaining`     | Gauge | Requests left in the window          |
| `ratelimit_reset_seconds` | Gauge | UNIX time the oldest request expires |

These are the webhook's own count, not values reported by HostUp; see
[Limitations](limitations.md#request-budget).
