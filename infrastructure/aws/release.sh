#!/usr/bin/env bash
# Builds the four Tevvit images for Arm (the server is Graviton), uploads them with the deploy
# bundle to the Mumbai S3 bucket, then installs them on the server through Systems Manager.
# Usage (from tevvit-backend, after `aws login`): infrastructure/aws/release.sh [tag]
# CI runs the same script from .github/workflows/deploy.yml.
# Migrations run before the new containers start. Nothing is cloned onto the server.
set -euo pipefail
cd "$(dirname "$0")/../.."
BACKEND_DIR=$PWD
WEB_DIR=${TEVVIT_WEB_DIR:-$BACKEND_DIR/../tevvit-web}
TAG=${1:-$(date +%Y%m%d%H%M)}
BUCKET=s3://tevvit-prod-backups-548545900127-aps1
export AWS_REGION=ap-south-1
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

echo "== build $TAG (linux/arm64)"
docker build --platform linux/arm64 -q -t "tevvit/tevvit-backend:$TAG" "$BACKEND_DIR"
for app in shop-web owner-admin super-admin; do
  docker build --platform linux/arm64 -q -f "$WEB_DIR/apps/$app/Dockerfile" -t "tevvit/tevvit-$app:$TAG" "$WEB_DIR"
done

echo "== package"
docker save "tevvit/tevvit-backend:$TAG" "tevvit/tevvit-shop-web:$TAG" \
  "tevvit/tevvit-owner-admin:$TAG" "tevvit/tevvit-super-admin:$TAG" | gzip -1 > "$WORK/images.tar.gz"
COPYFILE_DISABLE=1 tar --no-xattrs -C "$BACKEND_DIR/infrastructure" -czf "$WORK/bundle.tar.gz" \
  deploy/docker-compose.prod.yml deploy/postgres deploy/scripts deploy/systemd nginx
ls -lh "$WORK"/*.tar.gz | awk '{print "   " $9 ": " $5}'

echo "== upload"
aws s3 cp --only-show-errors "$WORK/images.tar.gz" "$BUCKET/releases/$TAG/images.tar.gz"
aws s3 cp --only-show-errors "$WORK/bundle.tar.gz" "$BUCKET/releases/$TAG/bundle.tar.gz"

echo "== install on server"
sed "s/__TAG__/$TAG/g" "$BACKEND_DIR/infrastructure/aws/remote-install.sh" > "$WORK/install.sh"
"$BACKEND_DIR/infrastructure/aws/ssm-run.sh" "$WORK/install.sh"
