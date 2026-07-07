#!/usr/bin/env bash
# scripts/probe-neko.sh
set -euo pipefail
HOST="${1:-localhost:8080}"
USER_PASSWORD="${2:?usage: probe-neko.sh <host:port> <user-password>}"

echo "== POST /api/login =="
LOGIN_RESP=$(curl -sS -X POST "http://${HOST}/api/login" \
  -H 'Content-Type: application/json' \
  -d "{\"password\":\"${USER_PASSWORD}\"}")
echo "${LOGIN_RESP}"
echo "${LOGIN_RESP}" | grep -o '"token":"[^"]*"' || {
  echo "FAIL: no token field in login response — inspect actual shape and update docs/neko-protocol.md" >&2
  exit 1
}
