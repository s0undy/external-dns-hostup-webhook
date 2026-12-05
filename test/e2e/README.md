# End-to-end test

Runs ExternalDNS (chart 1.24.0) with the webhook as a sidecar in a kind
cluster against a real HostUp zone. Every test record is named below
`_edns-probe-e2e`, so `scripts/api-probe/cleanup.sh` removes leftovers; the
apex test (`apex.yaml`) creates an ALIAS and a `reg-cname` TXT record at the
apex, which `policy: sync` deletes again with the `DNSEndpoint`.

Use a separate kubeconfig so no other cluster is touched:

```shell
export KUBECONFIG=$PWD/build/e2e.kubeconfig ZONE=example.com
make build-amd64
docker build --build-arg TARGETARCH=amd64 -f localbuild.Dockerfile \
  -t edns-hostup:e2e .
kind create cluster --name edns-e2e --kubeconfig $KUBECONFIG
kind load docker-image edns-hostup:e2e --name edns-e2e
kubectl create namespace external-dns
kubectl create secret generic hostup-credentials -n external-dns \
  --from-literal=api-key="$HOSTUP_API_KEY"
sed "s/\${ZONE}/$ZONE/g" test/e2e/values.yaml > build/e2e-values.yaml
helm install external-dns external-dns/external-dns --version 1.24.0 \
  -n external-dns -f build/e2e-values.yaml --wait
```

Then apply the manifests in order, checking the zone through the API after
each (`scripts/api-probe/hostup.sh GET /dns-zones/<id>/records`):

1. `endpoints.yaml`: creates A, CNAME, MX, SRV, TXT and NS records.
2. `endpoints-updated.yaml`: rewrites values in place, changes a TTL, adds
   an MX value, removes the TXT record.
3. `apex.yaml`: an apex CNAME, stored as ALIAS.
4. `features.yaml`: TLSA (stored in lower case, in one piece), a non-apex
   ALIAS, a multi-string TXT value (stored joined) and a wildcard, whose
   ownership record is `reg-a.wildcard._edns-probe-e2e`.
5. `kubectl rollout restart deploy/external-dns`: the old webhook logs
   `shutting down`, and the logs must show no record changes afterwards.
6. Delete all three `DNSEndpoint` resources: every test record is removed.

Apply a manifest with
`sed "s/\${ZONE}/$ZONE/g" test/e2e/<file> | kubectl apply -n external-dns -f -`,
and remove the cluster with `kind delete cluster --name edns-e2e`.
