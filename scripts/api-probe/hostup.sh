#!/usr/bin/env bash
# Thin curl wrapper for probing the HostUp API.
# Usage: hostup.sh METHOD PATH [JSON_BODY]
# Needs HOSTUP_API_KEY in the environment (e.g. via `mise exec --`).
set -euo pipefail

base="${HOSTUP_API_BASE:-https://cloud.hostup.se/api/v2}"
method="$1"
path="$2"
body="${3:-}"

: "${HOSTUP_API_KEY:?HOSTUP_API_KEY is not set}"

hdr=$(mktemp)
trap 'rm -f "$hdr"' EXIT

args=(-sS -X "$method" -D "$hdr" -o /dev/stdout
	-H "Authorization: Bearer $HOSTUP_API_KEY"
	-H "Accept: application/json")
if [[ "$method" != GET && "$method" != DELETE ]] || [[ -n "$body" ]]; then
	args+=(-H "Content-Type: application/json")
fi
if [[ -n "$body" ]]; then
	args+=(--data-binary "$body")
fi

out=$(curl "${args[@]}" "$base$path")
status=$(head -1 "$hdr" | tr -d '\r')
echo "### $method $path -> $status" >&2
grep -iE '^(content-type|retry-after|x-ratelimit-[a-z]+):' "$hdr" \
	| tr -d '\r' | sed 's/^/### /' >&2 || true
if [[ -n "$out" ]]; then
	printf '%s' "$out" | jq . 2>/dev/null || printf '%s\n' "$out"
fi
