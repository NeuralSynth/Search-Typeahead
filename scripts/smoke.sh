#!/usr/bin/env bash
# Smoke test against a running stack (make demo / docker compose up + seed).
# Usage: scripts/smoke.sh [base_url]
set -euo pipefail

BASE="${1:-http://localhost:8080}"

for i in $(seq 1 30); do
  curl -fsS "$BASE/suggest?q=ip" >/dev/null 2>&1 && break
  [ "$i" = 30 ] && { echo "server never became ready at $BASE" >&2; exit 1; }
  sleep 1
done

body=$(curl -fsS "$BASE/suggest?q=iph")
echo "/suggest?q=iph -> $body"
echo "$body" | grep -qi '"iphone"' || { echo "FAIL: expected 'iphone' in suggestions" >&2; exit 1; }

# Highest-scored match must come first.
first=$(echo "$body" | grep -o '"Query":"[^"]*"' | head -1)
[ "$first" = '"Query":"iphone"' ] || { echo "FAIL: ranking order, first was $first" >&2; exit 1; }

# A genuine miss returns an empty array, not an error.
miss=$(curl -fsS "$BASE/suggest?q=zzzzqqqq")
[ "$miss" = "[]" ] || { echo "FAIL: miss should be [] but got $miss" >&2; exit 1; }

curl -fsS -X POST -d 'q=iphone' "$BASE/search" | grep -q Searched || { echo "FAIL: /search" >&2; exit 1; }
curl -fsS "$BASE/debug?q=iphone" | grep -q '"node"' || { echo "FAIL: /debug" >&2; exit 1; }

echo "smoke OK"
