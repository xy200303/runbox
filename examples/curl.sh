#!/usr/bin/env bash
# Run from a trusted backend. This demo overwrites answer.py and answer.txt.
set -euo pipefail

: "${RUNBOX_URL:=http://127.0.0.1:8099}"
: "${RUNBOX_TOKEN:?set RUNBOX_TOKEN}"
: "${RUNBOX_IDENTITY:=runbox-demo}"

auth=(
  -H "Authorization: Bearer ${RUNBOX_TOKEN}"
  -H "X-Runbox-Identity: ${RUNBOX_IDENTITY}"
)
if [[ -n "${RUNBOX_NAMESPACE:-}" ]]; then
  auth+=(-H "X-Runbox-Namespace: ${RUNBOX_NAMESPACE}")
fi

curl -fsS "${auth[@]}" -X PUT -H 'Content-Type: text/plain' \
  --data-binary 'print(6 * 7)' "${RUNBOX_URL}/v1/text?path=answer.py" >/dev/null

curl -fsS "${auth[@]}" -H 'Content-Type: application/json' \
  -d '{"command":"python3 answer.py > answer.txt","timeout_seconds":30}' \
  "${RUNBOX_URL}/v1/exec" | python -c '
import json, sys
result = json.load(sys.stdin)
if result["exit_code"] != 0:
    sys.exit(result.get("stdout") or "answer.py failed")
'

curl -fsS "${auth[@]}" "${RUNBOX_URL}/v1/path?path=answer.txt"
