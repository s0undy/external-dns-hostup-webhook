<div align="center">

<img src="docs/assets/logo.png" align="center" width="200px" height="200px"/>

# ExternalDNS - HostUp Webhook

[![CI][ci-badge]][ci]
[![Documentation][docs-badge]][docs]
[![License: Apache-2.0][license-badge]](LICENSE)

</div>

[ci-badge]: https://git.josefssonit.se/s0undy/external-dns-hostup-webhook/actions/workflows/ci.yml/badge.svg?branch=main
[ci]: https://git.josefssonit.se/s0undy/external-dns-hostup-webhook/actions?workflow=ci.yml
[docs-badge]: https://img.shields.io/badge/docs-pages-blue
[docs]: https://pages.josefssonit.se/external-dns-hostup-webhook/
[license-badge]: https://img.shields.io/badge/license-Apache--2.0-blue

> [!NOTE]
> The latest version is **v0.3.1**.

> [!IMPORTANT]
> This is an independent community project. Neither the project nor its
> author is affiliated with, endorsed by, or sponsored by HostUp.

[ExternalDNS](https://github.com/kubernetes-sigs/external-dns) keeps DNS
records in step with Kubernetes resources. This webhook lets it manage
[HostUp](https://hostup.se) DNS zones.

## Quickstart

### 1. Create a HostUp API key

In HostUp's [API Management](https://cloud.hostup.se/api-management), create
a key with the `read:dns` and `write:dns` scopes, ideally limited to the
zones ExternalDNS should manage.

### 2. Store it in a secret

```shell
kubectl create namespace external-dns
kubectl create secret generic hostup-credentials \
  --from-literal=api-key='<HOSTUP_API_KEY>' -n external-dns
```

### 3. Deploy ExternalDNS with the webhook

`external-dns-hostup-values.yaml`:

```yaml
provider:
  name: webhook
  webhook:
    image:
      repository: git.josefssonit.se/s0undy/external-dns-hostup-webhook
      tag: "v0.3.1"
    env:
      - name: HOSTUP_API_KEY
        valueFrom:
          secretKeyRef:
            name: hostup-credentials
            key: api-key
      - name: DOMAIN_FILTER
        value: example.com

policy: sync
domainFilters:
  - example.com
txtOwnerId: my-cluster
txtPrefix: "reg-%{record_type}."
extraArgs:
  - --webhook-provider-write-timeout=55s
  - --txt-wildcard-replacement=wildcard
```

```shell
helm repo add external-dns https://kubernetes-sigs.github.io/external-dns/
helm install external-dns external-dns/external-dns \
  -f external-dns-hostup-values.yaml -n external-dns
```

A Flux `HelmRelease` example is in [Deployment](docs/deployment.md).

## Before you deploy

Read [Limitations](docs/limitations.md): HostUp allows 300 API requests per
5 minutes per key and publishes at most 200 records per zone, and an apex
CNAME is stored as an ALIAS record.

## Development

How the webhook works and how it is built, tested and released:
[Development](docs/development.md).

```shell
make static-analysis   # gofumpt, golangci-lint, go vet
make unit-test
make build
make release-check     # snapshot release, images included
```

## License

Apache-2.0, see [LICENSE](LICENSE).
