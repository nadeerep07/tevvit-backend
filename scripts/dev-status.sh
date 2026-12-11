#!/usr/bin/env bash
# Reports live status of local Docker PostgreSQL, Go API, Worker, and health/readiness endpoints.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKEND_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
DEV_DIR="$BACKEND_DIR/.dev"
API_PORT="${API_PORT:-8080}"

PG_STATUS="$(docker inspect -f '{{.State.Health.Status}}' tevvit-postgres 2>/dev/null || echo "stopped/unavailable")"
echo "PostgreSQL (tevvit-postgres): ${PG_STATUS}"

for svc in api worker; do
  if [ -f "$DEV_DIR/${svc}.pid" ] && kill -0 "$(cat "$DEV_DIR/${svc}.pid")" 2>/dev/null; then
    echo "tevvit-${svc}: running (PID $(cat "$DEV_DIR/${svc}.pid"))"
  else
    echo "tevvit-${svc}: stopped"
  fi
done

if curl -fsS "http://127.0.0.1:${API_PORT}/healthz" >/dev/null 2>&1; then
  echo "GET /healthz: 200 OK"
else
  echo "GET /healthz: unreachable"
fi

if curl -fsS "http://127.0.0.1:${API_PORT}/readyz" >/dev/null 2>&1; then
  echo "GET /readyz:  200 OK (PostgreSQL reachable)"
else
  echo "GET /readyz:  not ready / unreachable"
fi
