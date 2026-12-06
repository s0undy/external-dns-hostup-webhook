# Environment variables

## HostUp API

| Variable         | Description                          | Default         |
| ---------------- | ------------------------------------ | --------------- |
| `HOSTUP_API_KEY` | HostUp API key                       | required        |
| `BATCH_SIZE`     | Zones fetched per request (1-1000)   | `1000`          |
| `MAX_FAIL_COUNT` | Failed reads in a row before exiting | `-1` (disabled) |
| `ZONE_CACHE_TTL` | Seconds the zone list is cached      | `0` (disabled)  |
| `REQUEST_BUDGET` | Requests per 5 minutes (1-300)       | `300`           |

`MAX_FAIL_COUNT` counts record reads that fail in a row; any successful
read resets it. When it reaches the limit, the process exits so that
Kubernetes restarts it.

`REQUEST_BUDGET` is the webhook's share of HostUp's 300 requests per 5
minutes per key; lower it when the key is used elsewhere too. See
[Limitations](limitations.md#request-budget).

## Test and debug

| Variable       | Description                          | Default |
| -------------- | ------------------------------------ | ------- |
| `DRY_RUN`      | Log changes instead of applying them | `false` |
| `HOSTUP_DEBUG` | Enable debug logging                 | `false` |

## Sockets

| Variable           | Description                      | Default     |
| ------------------ | -------------------------------- | ----------- |
| `WEBHOOK_HOST`     | Webhook address                  | `localhost` |
| `WEBHOOK_PORT`     | Webhook port                     | `8888`      |
| `METRICS_HOST`     | Metrics and health address       | `0.0.0.0`   |
| `METRICS_PORT`     | Metrics and health port          | `8080`      |
| `READ_TIMEOUT`     | Socket read timeout in ms        | `60000`     |
| `WRITE_TIMEOUT`    | Socket write timeout in ms       | `60000`     |
| `SHUTDOWN_TIMEOUT` | Time to finish requests, in ms   | `25000`     |

On SIGTERM, requests in progress get `SHUTDOWN_TIMEOUT` to finish. Keep it
below the pod's `terminationGracePeriodSeconds` (30 seconds unless set),
or Kubernetes kills the process first.

Keep `WEBHOOK_HOST` on `localhost`: the webhook socket has no
authentication and is meant only for the ExternalDNS container in the same
pod.

## Domain filter

| Variable                         | Description                  |
| -------------------------------- | ---------------------------- |
| `DOMAIN_FILTER`                  | Zones to manage (comma list) |
| `EXCLUDE_DOMAIN_FILTER`          | Zones to leave alone         |
| `REGEXP_DOMAIN_FILTER`           | Regexp of zones to manage    |
| `REGEXP_DOMAIN_FILTER_EXCLUSION` | Regexp of zones to leave     |

If `REGEXP_DOMAIN_FILTER` is set, the two regexp variables are used and
the other two are ignored. Without any filter, every zone the API key can
see is managed. Zones with non-ASCII names are matched in their punycode
form (`xn--...`).
