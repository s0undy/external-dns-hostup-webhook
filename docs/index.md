# Home

[ExternalDNS](https://github.com/kubernetes-sigs/external-dns) is a Kubernetes
add-on that keeps DNS records in step with Kubernetes resources, using one of
many DNS providers. This webhook is such a provider for
[HostUp](https://hostup.se) DNS: it lets ExternalDNS manage the records of
your HostUp DNS zones from inside your cluster.

It runs as a sidecar next to ExternalDNS and talks to the
[HostUp API v2](https://developer.hostup.se/).

- [Requirements](requirements.md) lists what you need.
- [Deployment](deployment.md) shows how to install it with the ExternalDNS
  Helm chart, directly or through Flux.
- [Limitations](limitations.md) explains what HostUp's API allows and how
  the webhook deals with it. Read it before you deploy.
