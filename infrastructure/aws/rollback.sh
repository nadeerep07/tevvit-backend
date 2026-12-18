#!/usr/bin/env bash
# Re-installs an earlier release that is still in S3 (releases are kept 35 days).
# Usage: infrastructure/aws/rollback.sh <tag>   (tags: aws s3 ls s3://tevvit-prod-backups-548545900127-aps1/releases/)
# Migrations are not reversed: roll back only to a release whose code works with the current schema.
set -euo pipefail
TAG=${1:?usage: rollback.sh <tag>}
cd "$(dirname "$0")"
WORK=$(mktemp -d); trap 'rm -rf "$WORK"' EXIT
aws s3 ls "s3://tevvit-prod-backups-548545900127-aps1/releases/$TAG/images.tar.gz" --region ap-south-1 >/dev/null \
  || { echo "release $TAG not found in S3" >&2; exit 1; }
sed "s/__TAG__/$TAG/g" remote-install.sh > "$WORK/install.sh"
./ssm-run.sh "$WORK/install.sh"
