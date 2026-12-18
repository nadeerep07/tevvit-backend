#!/usr/bin/env bash
# Runs ON the server (via release.sh / ssm-run.sh). __TAG__ is replaced with the release tag.
set -euo pipefail
TAG=__TAG__
BUCKET=s3://tevvit-prod-backups-548545900127-aps1
export AWS_REGION=ap-south-1
WORK=$(mktemp -d /var/tmp/tevvit-release.XXXXXX)
trap 'rm -rf "$WORK"' EXIT

aws s3 cp --only-show-errors "$BUCKET/releases/$TAG/images.tar.gz" "$WORK/"
aws s3 cp --only-show-errors "$BUCKET/releases/$TAG/bundle.tar.gz" "$WORK/"
gunzip -c "$WORK/images.tar.gz" | docker load | tail -4
mkdir -p /opt/tevvit
tar -C /opt/tevvit -xzf "$WORK/bundle.tar.gz"
chown -R root:root /opt/tevvit
printf 'BACKEND_IMAGE_TAG=%s\nWEB_IMAGE_TAG=%s\n' "$TAG" "$TAG" > /opt/tevvit/deploy/.env
cp /opt/tevvit/deploy/systemd/*.service /opt/tevvit/deploy/systemd/*.timer /etc/systemd/system/
systemctl daemon-reload

cd /opt/tevvit/deploy
/opt/tevvit/deploy/scripts/load-secrets.sh
docker compose -p tevvit -f docker-compose.prod.yml up -d postgres
for i in $(seq 1 60); do
  [ "$(docker inspect -f '{{.State.Health.Status}}' "$(docker compose -p tevvit ps -q postgres)")" = healthy ] && break
  sleep 2
done
docker compose -p tevvit -f docker-compose.prod.yml run --rm migrate >/var/tmp/tevvit-migrate.log 2>&1 \
  || { tail -20 /var/tmp/tevvit-migrate.log; exit 1; }
echo "migrations ok"

if [ -f /etc/letsencrypt/live/tevvit/fullchain.pem ]; then
  systemctl enable --now tevvit.service tevvit-backup.timer tevvit-certbot.timer
  systemctl reload tevvit.service
  # Nginx caches upstream container addresses and reads its config only at start: the app
  # containers were just recreated (new IPs) and the config may have changed, so restart it
  # after checking the config. Without this every web host answers 502 until a manual restart.
  docker compose -p tevvit -f docker-compose.prod.yml exec -T nginx nginx -t
  docker compose -p tevvit -f docker-compose.prod.yml restart nginx
  sleep 20
  docker compose -p tevvit ps --format '{{.Service}}: {{.Status}}'
else
  echo "no TLS certificate yet: app containers not started (run the certificate step next)"
fi
docker image prune -f >/dev/null
