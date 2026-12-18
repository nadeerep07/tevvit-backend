#!/usr/bin/env bash
# Proves the latest backup restores: loads it into a scratch database, counts tables, drops it.
set -euo pipefail
BUCKET=s3://tevvit-prod-backups-548545900127-aps1
LATEST=$(aws s3 ls "$BUCKET/db/" --recursive --region ap-south-1 | sort | tail -1 | awk '{print $4}')
[ -n "$LATEST" ] || { echo "no backups found" >&2; exit 1; }
TMP=$(mktemp /var/tmp/tevvit-restore.XXXXXX)
trap 'rm -f "$TMP"; cd /opt/tevvit/deploy && docker compose -p tevvit exec -T postgres dropdb -U postgres --if-exists tevvit_restore_test' EXIT
aws s3 cp --only-show-errors "$BUCKET/$LATEST" "$TMP" --region ap-south-1
cd /opt/tevvit/deploy
docker compose -p tevvit exec -T postgres dropdb -U postgres --if-exists tevvit_restore_test
docker compose -p tevvit exec -T postgres createdb -U postgres tevvit_restore_test
docker compose -p tevvit exec -T postgres pg_restore -U postgres -d tevvit_restore_test --no-owner < "$TMP"
SRC=$(docker compose -p tevvit exec -T postgres psql -U postgres -d tevvit -Atc "select count(*) from information_schema.tables where table_schema not in ('pg_catalog','information_schema')")
DST=$(docker compose -p tevvit exec -T postgres psql -U postgres -d tevvit_restore_test -Atc "select count(*) from information_schema.tables where table_schema not in ('pg_catalog','information_schema')")
echo "restore of $LATEST: $DST tables (live database: $SRC)"
[ "$SRC" = "$DST" ]
