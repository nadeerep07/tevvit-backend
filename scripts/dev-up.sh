#!/usr/bin/env bash
# Starts the persistent local Tevvit backend stack:
# 1. Docker PostgreSQL 17 (tevvit-postgres on 127.0.0.1:5432/tevvit_dev)
# 2. Platform & fleet tenant migrations (cmd/migrate up)
# 3. Go API server (cmd/api on :8080) backed by real PostgreSQL (never in-memory)
# 4. Background notification worker (cmd/worker) backed by real PostgreSQL outbox
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKEND_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
DEV_DIR="$BACKEND_DIR/.dev"
mkdir -p "$DEV_DIR"
cd "$BACKEND_DIR"

if ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
  echo "ERROR: Docker Desktop / Docker Engine must be running." >&2
  exit 1
fi

if [ -f "$BACKEND_DIR/.env" ]; then
  set -a
  # shellcheck disable=SC1091
  source "$BACKEND_DIR/.env"
  set +a
fi

export APP_ENV="${APP_ENV:-local}"
export API_HOST="${API_HOST:-127.0.0.1}"
export API_PORT="${API_PORT:-8080}"
export CORS_ALLOWED_ORIGINS="${CORS_ALLOWED_ORIGINS:-http://localhost:3000,http://localhost:3001,http://localhost:3002}"
export PLATFORM_ADMIN_EMAILS="${PLATFORM_ADMIN_EMAILS:-admin@tevvit.local}"
export JWT_SECRET="${JWT_SECRET:-tevvit-local-dev-jwt-secret-change-in-production-32b}"

PG_PORT="${POSTGRES_PORT:-5432}"
PG_DB="${POSTGRES_DB:-tevvit_dev}"
PG_USER="${POSTGRES_ADMIN_USER:-tevvit_admin}"
PG_PASS="${POSTGRES_ADMIN_PASSWORD:-change_me_local_admin_only}"
export DATABASE_URL="${DATABASE_URL:-postgres://${PG_USER}:${PG_PASS}@127.0.0.1:${PG_PORT}/${PG_DB}?sslmode=disable}"

echo "[1/4] Starting local PostgreSQL 17 (tevvit-postgres)..."
docker compose up -d postgres

echo "[2/4] Waiting for tevvit-postgres to become healthy..."
for i in $(seq 1 30); do
  STATUS="$(docker inspect -f '{{.State.Health.Status}}' tevvit-postgres 2>/dev/null || echo "starting")"
  if [ "$STATUS" = "healthy" ]; then
    break
  fi
  if [ "$i" -eq 30 ]; then
    echo "ERROR: tevvit-postgres did not become healthy within 30s (status=$STATUS)." >&2
    exit 1
  fi
  sleep 1
done

echo "[3/4] Running platform & fleet tenant migrations..."
go run ./cmd/migrate up

echo "[4/4] Building and starting persistent Go API (:8080) & Worker..."
go build -o "$DEV_DIR/tevvit-api" ./cmd/api
go build -o "$DEV_DIR/tevvit-worker" ./cmd/worker

# Stop prior local processes cleanly if running
for svc in api worker; do
  if [ -f "$DEV_DIR/${svc}.pid" ]; then
    OLD_PID="$(cat "$DEV_DIR/${svc}.pid")"
    if kill -0 "$OLD_PID" 2>/dev/null; then
      kill "$OLD_PID" 2>/dev/null || true
      sleep 1
    fi
    rm -f "$DEV_DIR/${svc}.pid"
  fi
done

nohup "$DEV_DIR/tevvit-api" >"$DEV_DIR/api.log" 2>&1 &
echo $! >"$DEV_DIR/api.pid"

nohup "$DEV_DIR/tevvit-worker" >"$DEV_DIR/worker.log" 2>&1 &
echo $! >"$DEV_DIR/worker.pid"

for i in $(seq 1 20); do
  if curl -fsS "http://127.0.0.1:${API_PORT}/readyz" >/dev/null 2>&1; then
    echo "Tevvit local backend is UP and READY (PostgreSQL-backed)!"
    echo "  API:      http://localhost:${API_PORT}"
    echo "  Healthz:  http://localhost:${API_PORT}/healthz"
    echo "  Readyz:   http://localhost:${API_PORT}/readyz"
    echo "  Logs:     $DEV_DIR/api.log, $DEV_DIR/worker.log"
    exit 0
  fi
  sleep 0.5
done

echo "ERROR: API failed to become ready. Inspect $DEV_DIR/api.log" >&2
exit 1
