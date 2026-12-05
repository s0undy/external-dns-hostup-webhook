# Exposed endpoints

The process listens on two sockets:

| Socket  | Address                       |
| ------- | ----------------------------- |
| Webhook | `WEBHOOK_HOST`:`WEBHOOK_PORT` |
| Metrics | `METRICS_HOST`:`METRICS_PORT` |

## Webhook socket

These endpoints are [required by ExternalDNS][webhook-provider].

[webhook-provider]: https://kubernetes-sigs.github.io/external-dns/v0.24.0/docs/tutorials/webhook-provider/

| Endpoint                | Purpose                                   |
| ----------------------- | ----------------------------------------- |
| `GET /`                 | Negotiation; returns the domain filter    |
| `GET /records`          | Current records                           |
| `POST /records`         | Apply changes                             |
| `POST /adjustendpoints` | Normalise desired records before planning |

## Metrics socket

| Endpoint   | Purpose                                       |
| ---------- | --------------------------------------------- |
| `/health`  | Liveness: the process is up                   |
| `/ready`   | Readiness: the webhook socket is listening    |
| `/healthz` | Both of the above; used by the chart's probes |
| `/metrics` | Prometheus metrics, see [Metrics](metrics.md) |
