#!/usr/bin/env bash
# Deletes every probe record (name containing an `_edns-probe` label) from
# a zone, plus any record IDs given as extra arguments.
# Usage: cleanup.sh ZONE_ID [RECORD_ID...]
set -euo pipefail

dir=$(dirname "$0")
zone="$1"
shift

ids=$("$dir/hostup.sh" GET "/dns-zones/$zone/records" 2>/dev/null \
	| jq -r '.records[]
		| select(.type != "SOA")
		| select(.name | test("(^|\\.)_edns-probe"))
		| .id')

for id in $ids "$@"; do
	"$dir/hostup.sh" DELETE "/dns-zones/$zone/records/$id"
done
