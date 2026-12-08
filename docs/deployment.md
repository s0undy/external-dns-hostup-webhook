# Kubernetes deployment

The webhook is released as an OCI image in the Forgejo package registry:

```
git.josefssonit.se/s0undy/external-dns-hostup-webhook:{{ config.extra.image_tag }}
```

The same image is also published to GitHub, for when Forgejo is down:

```
ghcr.io/s0undy/external-dns-hostup-webhook:{{ config.extra.image_tag }}
```

It runs as a sidecar in the ExternalDNS pod. The examples below use the
official [ExternalDNS Helm chart][chart], either directly or through Flux.

[chart]: https://kubernetes-sigs.github.io/external-dns/

In both cases the HostUp API key is kept in a secret:

```shell
kubectl create namespace external-dns
kubectl create secret generic hostup-credentials \
  --from-literal=api-key='<HOSTUP_API_KEY>' -n external-dns
```

## Using the ExternalDNS chart

```shell
helm repo add external-dns https://kubernetes-sigs.github.io/external-dns/
helm repo update
```

Create a values file, for example `external-dns-hostup-values.yaml`:

```yaml
provider:
  name: webhook
  webhook:
    image:
      repository: git.josefssonit.se/s0undy/external-dns-hostup-webhook
      tag: "{{ config.extra.image_tag }}"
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

The chart's default webhook probes use `/healthz` on port 8080, which the
webhook serves; nothing else needs to be set for them.

```shell
helm install external-dns external-dns/external-dns \
  -f external-dns-hostup-values.yaml -n external-dns
```

## Using Flux

The same values in a Flux `HelmRelease`:

```yaml
---
apiVersion: source.toolkit.fluxcd.io/v1
kind: HelmRepository
metadata:
  name: external-dns
  namespace: flux-system
spec:
  interval: 1h
  url: https://kubernetes-sigs.github.io/external-dns/
---
apiVersion: helm.toolkit.fluxcd.io/v2
kind: HelmRelease
metadata:
  name: external-dns
  namespace: external-dns
spec:
  interval: 30m
  chart:
    spec:
      chart: external-dns
      version: 1.24.0
      sourceRef:
        kind: HelmRepository
        name: external-dns
        namespace: flux-system
  values:
    provider:
      name: webhook
      webhook:
        image:
          repository: git.josefssonit.se/s0undy/external-dns-hostup-webhook
          tag: "{{ config.extra.image_tag }}"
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

Keep the `hostup-credentials` secret out of Git in plain text, for example
with SOPS and Flux's decryption, or create it by hand as shown above.

## Notes

- **`policy: sync`** lets ExternalDNS delete records. With `upsert-only`,
  records are never deleted.
- **`txtPrefix: "reg-%{record_type}."`** keeps the TXT ownership records of
  different record types apart, including at the zone apex. Other prefixes
  run into ExternalDNS
  [issue 6125](https://github.com/kubernetes-sigs/external-dns/issues/6125)
  for apex records.
- **`--txt-wildcard-replacement=wildcard`** names the TXT ownership record
  of `*.example.com` `reg-a.wildcard.example.com`: HostUp refuses a `*`
  anywhere but as the first label. See
  [Limitations](limitations.md#wildcards).
- **Record types:** ExternalDNS manages A, AAAA and CNAME by default. To
  manage MX, SRV, NS, TXT or TLSA records too (for example from
  `DNSEndpoint` resources), list them in `managedRecordTypes`:

    ```yaml
    managedRecordTypes: [A, AAAA, CNAME, MX, SRV, NS, TXT, TLSA]
    ```

- **ALIAS records:** a CNAME with the annotation
  `external-dns.alpha.kubernetes.io/alias: "true"` (or every CNAME, with
  ExternalDNS's `--prefer-alias`) is stored as an ALIAS record; see
  [Limitations](limitations.md#cname-and-alias).

- **`--webhook-provider-write-timeout=55s`:** ExternalDNS gives a webhook
  call its read timeout plus its write timeout, 15 seconds by default.
  Each HostUp change takes about half a second, so a larger batch would
  time out and be retried on the next loop. 55 seconds plus the 5-second
  read timeout matches the webhook's own 60-second `WRITE_TIMEOUT`.
- **Interval:** the chart's default `interval: 1m` uses about one request
  per zone and minute while nothing changes, well inside the
  [request budget](limitations.md#request-budget).
