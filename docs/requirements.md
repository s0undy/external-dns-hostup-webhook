# Requirements

## ExternalDNS

The webhook is built and tested against **ExternalDNS v0.24.0** (Helm chart
1.24.0), configured with the webhook provider. Examples are in
[Deployment](deployment.md).

## HostUp API key

Create an API key in HostUp's
[API Management](https://cloud.hostup.se/api-management). Only the account
owner can create keys.

- **Scopes:** `read:dns` and `write:dns` (`write:dns` covers `read:dns`).
- **DNS restriction (recommended):** limit the key to the zones the
  webhook should manage. The webhook only sees the zones the key allows.
- **IP restriction (optional):** limit the key to your cluster's egress
  addresses.
- **Expiry:** at most one year. Plan for rotating the key before it
  expires.

Use the key for the webhook only. HostUp allows 300 requests per 5 minutes
per key, and the webhook counts its own requests against that budget; other
users of the same key would make it run out unexpectedly. See
[Limitations](limitations.md#request-budget).
