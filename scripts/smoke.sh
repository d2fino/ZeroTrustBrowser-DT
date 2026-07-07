#!/usr/bin/env bash
# scripts/smoke.sh
set -euo pipefail
NAMESPACE="zerotrust-rbi"

echo "== port-forwarding broker =="
kubectl -n "$NAMESPACE" port-forward svc/broker 8090:8090 >/tmp/broker-pf.log 2>&1 &
PF_PID=$!
trap 'kill $PF_PID 2>/dev/null || true' EXIT
sleep 2

echo "== login =="
TOKEN=$(curl -sS -X POST http://localhost:8090/auth/login \
  -H 'Content-Type: application/json' -d '{"subject":"smoke-test-user"}' | \
  python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
[ -n "$TOKEN" ] || { echo "FAIL: no token"; exit 1; }

echo "== create session =="
CREATE_RESP=$(curl -sS -X POST http://localhost:8090/sessions -H "Authorization: Bearer $TOKEN")
echo "$CREATE_RESP"
SESSION_ID=$(echo "$CREATE_RESP" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
[ -n "$SESSION_ID" ] || { echo "FAIL: no session id"; exit 1; }

echo "== verify a pod is labeled with the session =="
kubectl -n "$NAMESPACE" get pods -l "session=$SESSION_ID" --no-headers | grep -q . || {
  echo "FAIL: no pod labeled session=$SESSION_ID"; exit 1;
}

echo "== get session =="
curl -sS -o /dev/null -w '%{http_code}\n' http://localhost:8090/sessions/$SESSION_ID \
  -H "Authorization: Bearer $TOKEN" | grep -q '^200$' || { echo "FAIL: get session"; exit 1; }

echo "== delete session =="
curl -sS -o /dev/null -w '%{http_code}\n' -X DELETE http://localhost:8090/sessions/$SESSION_ID \
  -H "Authorization: Bearer $TOKEN" | grep -q '^204$' || { echo "FAIL: delete session"; exit 1; }

echo "== verify warm pool replenished back to 2 =="
sleep 3
READY_WARM=$(kubectl -n "$NAMESPACE" get pods -l "app=neko,pool=warm" --no-headers | grep -c Running || true)
[ "$READY_WARM" -eq 2 ] || { echo "FAIL: expected 2 warm pods, got $READY_WARM"; exit 1; }

echo "SMOKE TEST PASSED"
