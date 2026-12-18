#!/usr/bin/env bash
# Hourly PostgreSQL backup: custom-format pg_dump, uploaded to the Mumbai and Singapore buckets.
# S3 lifecycle rules delete backups after 35 days. Run by tevvit-backup.timer.
set -euo pipefail
ACCOUNT=548545900127
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
KEY="db/$(date -u +%Y/%m/%d)/tevvit-$STAMP.dump"
TMP=$(mktemp /var/tmp/tevvit-backup.XXXXXX)
trap 'rm -f "$TMP"' EXIT
cd /opt/tevvit/deploy
docker compose -p tevvit exec -T postgres pg_dump -U tevvit -d tevvit -Fc --no-owner > "$TMP"
[ -s "$TMP" ] || { echo "backup is empty" >&2; exit 1; }
aws s3 cp --only-show-errors "$TMP" "s3://tevvit-prod-backups-$ACCOUNT-aps1/$KEY" --region ap-south-1
aws s3 cp --only-show-errors "$TMP" "s3://tevvit-prod-backups-$ACCOUNT-apse1/$KEY" --region ap-southeast-1
echo "backup ok: $KEY ($(stat -c %s "$TMP") bytes)"
