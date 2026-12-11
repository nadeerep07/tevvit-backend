#!/usr/bin/env bash
# Repeatable local PostgreSQL 17 integration test runner for Tevvit Backend.
# - Verifies Docker is available and tevvit-postgres is healthy
# - Derives local credentials from .env / docker-compose.yml defaults (never prints credentials)
# - Refuses to run against non-local / production database hosts
# - Executes the full //go:build integration suite with -race and exits non-zero on failure
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKEND_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$BACKEND_DIR"

# 1. Verify Docker is available
if ! command -v docker >/dev/null 2>&1; then
  echo "ERROR: docker CLI not found. Install Docker Desktop / Docker Engine first." >&2
  exit 1
fi
if ! docker info >/dev/null 2>&1; then
  echo "ERROR: Docker daemon is not running. Start Docker Desktop and retry." >&2
  exit 1
fi

# 2. Load local .env if present (without echoing values)
if [ -f "$BACKEND_DIR/.env" ]; then
  set -a
  # shellcheck disable=SC1091
  source "$BACKEND_DIR/.env"
  set +a
fi

# 3. Derive local Docker Compose settings (matching docker-compose.yml defaults)
PG_HOST="127.0.0.1"
PG_PORT="${POSTGRES_PORT:-5432}"
PG_DB="${POSTGRES_DB:-tevvit_dev}"
PG_USER="${POSTGRES_ADMIN_USER:-tevvit_admin}"
PG_PASS="${POSTGRES_ADMIN_PASSWORD:-change_me_local_admin_only}"

# 4. Guard against accidental execution against non-local / production databases
if [ -n "${APP_ENV:-}" ] && [ "$APP_ENV" = "production" ]; then
  echo "ERROR: Refusing to run local integration tests when APP_ENV=production." >&2
  exit 1
fi

if [ -n "${TEVVIT_TEST_DATABASE_URL:-}" ]; then
  case "$TEVVIT_TEST_DATABASE_URL" in
    *"@127.0.0.1:"*|*"@localhost:"*)
      ;;
    *)
      echo "ERROR: Refusing to run integration tests against a non-local TEVVIT_TEST_DATABASE_URL host." >&2
      exit 1
      ;;
  esac
else
  # Construct DSN strictly for local 127.0.0.1 (avoids IPv6 localhost issues on macOS)
  TEVVIT_TEST_DATABASE_URL="postgres://${PG_USER}:${PG_PASS}@${PG_HOST}:${PG_PORT}/${PG_DB}?sslmode=disable"
fi

# 5. Verify tevvit-postgres container is running and healthy
CONTAINER_STATUS="$(docker inspect -f '{{.State.Health.Status}}' tevvit-postgres 2>/dev/null || echo "missing")"
if [ "$CONTAINER_STATUS" != "healthy" ]; then
  echo "ERROR: Container 'tevvit-postgres' status is '${CONTAINER_STATUS}' (expected 'healthy')." >&2
  echo "Start local PostgreSQL 17 first: cd tevvit-backend && docker compose up -d postgres" >&2
  exit 1
fi

echo "Running Tevvit live PostgreSQL 17 integration suite against ${PG_HOST}:${PG_PORT}/${PG_DB} (credentials redacted)..."
export TEVVIT_TEST_DATABASE_URL
go test -tags=integration -race -count=1 -v ./tests/...
