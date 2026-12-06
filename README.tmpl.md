# ExternalDNS - HostUp Webhook

> [!NOTE]
> The latest version is **{{ .Version }}**.

[ExternalDNS](https://github.com/kubernetes-sigs/external-dns) keeps DNS
records in step with Kubernetes resources. This webhook lets it manage
[HostUp](https://hostup.se) DNS zones.

The full documentation is published at
<https://pages.josefssonit.se/external-dns-hostup-webhook/>. Its source is in
[docs/](docs/index.md) and builds with `mkdocs build`.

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
      tag: "{{ .Version }}"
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

How the webhook works, how it is built, tested and released, and why it is
amd64 only: [Development](docs/development.md).

```shell
make static-analysis   # gofumpt, golangci-lint, go vet
make unit-test
make build
make release-check     # snapshot release, images included
```

`scripts/api-probe/` holds the scripts used to check the HostUp API; they
read `HOSTUP_API_KEY` from the environment (for example from a gitignored
`mise.local.toml`).

## License

GPL-3.0-or-later, see [LICENSE](LICENSE).
