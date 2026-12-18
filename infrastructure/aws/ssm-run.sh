#!/usr/bin/env bash
# Run a local shell script on the Tevvit production server through AWS Systems Manager.
# No SSH port is open; this needs only `aws login` on your machine.
# Usage: infrastructure/aws/ssm-run.sh path/to/script.sh
set -euo pipefail
INSTANCE_ID="${TEVVIT_INSTANCE_ID:-i-0cdf310505801752e}"
export AWS_REGION="${AWS_REGION:-ap-south-1}"
[ -f "${1:-}" ] || { echo "usage: $0 <script-file>" >&2; exit 2; }
params=$(python3 -c 'import json,sys;print(json.dumps({"commands":open(sys.argv[1]).read().splitlines(),"executionTimeout":["1800"]}))' "$1")
cmd=$(aws ssm send-command --instance-ids "$INSTANCE_ID" --document-name AWS-RunShellScript \
  --parameters "$params" --timeout-seconds 600 --query Command.CommandId --output text)
while :; do
  status=$(aws ssm get-command-invocation --command-id "$cmd" --instance-id "$INSTANCE_ID" --query Status --output text 2>/dev/null || true)
  case "$status" in Success|Failed|Cancelled|TimedOut) break;; esac
  sleep 4
done
aws ssm get-command-invocation --command-id "$cmd" --instance-id "$INSTANCE_ID" \
  --query '[StandardOutputContent,StandardErrorContent]' --output text
echo "[status: $status]"
[ "$status" = Success ]
