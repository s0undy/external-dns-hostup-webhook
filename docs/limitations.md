# Limitations

HostUp's API differs from what ExternalDNS expects in a few ways. This page
explains how the webhook deals with each. The observed API behaviour behind
it is recorded in [HostUp API notes](hostup-api-notes.md).

## Record types

The webhook manages **A, AAAA, CNAME, MX, NS, SRV, TXT and TLSA**
records, and ALIAS records as CNAMEs (see below). Other records in a zone
(CAA, the SOA and the apex NS records) are left alone and counted in
`skipped_records`. A change of any other type fails.

CAA is not supported because ExternalDNS cannot ask for it: it is not one
of its record types, and the `DNSEndpoint` resource refuses it.

TLSA values are written as `usage selector matching-type data`, for example
`3 1 1 0123...`. The data is compared in lower case and without spaces,
which is how HostUp stores it.

## SRV record names

HostUp refuses an SRV record whose name has a third label starting with an
underscore, such as `_sip._tcp._internal.example.com`. Names like
`_sip._tcp.example.com` and `_sip._tcp.host.example.com` work.

## CNAME and ALIAS

HostUp refuses a CNAME at the apex. An apex CNAME from ExternalDNS (for
example for a load balancer hostname) is stored as an **ALIAS** record, and
an apex ALIAS is reported back to ExternalDNS as a CNAME.

Elsewhere, a CNAME with ExternalDNS's `alias` property (the annotation
`external-dns.alpha.kubernetes.io/alias: "true"`, or `--prefer-alias` for
every CNAME) is stored as an ALIAS record, which unlike a CNAME can share
its name with other records. Such ALIAS records are reported back as
CNAMEs with the `alias` property. Adding or removing the property switches
the existing record between CNAME and ALIAS in place.

## One record per value

HostUp stores each value as its own record. The webhook groups records with
the same name and type into one ExternalDNS endpoint and turns updates into
the smallest set of calls: a changed value is rewritten in place, removed
values are deleted, new ones created.

If the records of one name and type have different TTLs (for example after a
manual edit), the lowest TTL is reported, and the next update of that name
sets the same TTL on all of them.

Deleting an endpoint deletes every record of that name and type, including
values added by hand.

## TTL

HostUp accepts TTLs from 60 to 86400 seconds. Values outside that range are
clamped. New records without a TTL get HostUp's default of 3600 seconds;
updated records without a TTL keep their current one.

## TXT values

HostUp removes surrounding quotes (`"abc"` is stored as `abc`) and joins
several quoted strings into one (`"v=DKIM1; p=abc" "def"` is stored as
`v=DKIM1; p=abcdef`). The webhook joins them the same way before
planning. HostUp refuses values with any other double quote, such as
`say "hi"`, so a change with such a value fails.

## Wildcards

Wildcard records such as `*.example.com` work. HostUp accepts `*` only as
the whole first label, though, and ExternalDNS's TXT ownership record for
a wildcard name puts it elsewhere (`reg-a.*.example.com`, or
`a-*.example.com` without a prefix). Set ExternalDNS's
`--txt-wildcard-replacement` to a label that is not otherwise used, as in
the [deployment](deployment.md) examples. Without it, a change for a
wildcard name fails.

## Errors

If HostUp refuses a change, the whole `ApplyChanges` call fails and
ExternalDNS retries on its next loop. Changes before the refused one stay
applied; all changes are converted and checked before the first API call,
so a change that cannot be converted applies nothing.

ExternalDNS also gives up on a webhook call after its read plus write
timeout; see [Deployment](deployment.md#notes) for the setting that leaves
room for larger batches. A call that times out stops after the change in
progress, and the next loop carries on from there.

## Request budget

HostUp allows **300 requests per 5 minutes per API key**. Over that, it
answers with a generic `500 internal_error` and the key is blocked until
the window ends.

The webhook counts its requests in a sliding 5-minute window and refuses a
request locally when the budget is used up; ExternalDNS then retries on its
next loop. The count restarts when the process restarts, while HostUp's
window carries on, and requests made with the same key elsewhere are not
counted. So when a read is answered with `500 internal_error`, the webhook
takes the budget as used up: it does not retry and sends no request for
the next 5 minutes. A real HostUp server error causes the same pause.

If the key is also used elsewhere, set `REQUEST_BUDGET` to the webhook's
share of the 300 requests.

In normal operation a sync costs one request for the zone list (or none,
with `ZONE_CACHE_TTL`) plus one per zone; records read by a sync are reused
when changes are applied. Each created, updated or deleted record costs one
request, so a first sync of a few hundred records (plus their TXT ownership
records) can take several windows.

## 200 records per zone

HostUp publishes at most 200 customer records per zone (SOA and NS not
counted). ExternalDNS adds a TXT ownership record per managed name and
type, so a zone with more than about 100 managed records goes over the
limit. The webhook logs a warning and exports `zone_records` and
`zone_record_limit` so you can alert on it.

## Not supported

- Hetzner-style labels: HostUp records have no labels or comments.
- A bulk mode: HostUp's bulk DNS endpoint could only be used for creates
  (its update and delete cannot target single records) and only in
  `linked` zones. Its jobs run asynchronously, about 50 seconds for a full
  zone of 200 records, close to the webhook timeout, and a create sent
  again after a timeout makes a duplicate record. With at most 200 records
  per zone, the first sync of one zone already fits in the request
  budget, so the webhook writes record by record.
- HostUp's CDN proxying (`proxied`) is not managed.
