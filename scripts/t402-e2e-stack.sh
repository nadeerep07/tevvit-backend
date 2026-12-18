#!/usr/bin/env bash
# Isolated, disposable T-402 browser-test stack. It never attaches to tevvit-postgres
# and stores all test data inside a throwaway PostgreSQL container (no host volume).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKEND_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
DEV_DIR="$BACKEND_DIR/.dev/t402-e2e"
CONTAINER="tevvit-t402-e2e-postgres"
DB_NAME="tevvit_t402"
DB_USER="t402_e2e"
DB_PASSWORD="t402-disposable-only-2026"
DB_PORT="55432"
ADMIN_EMAIL="admin@t402.local"
ADMIN_PASSWORD="T402-Disposable-Admin-2026!"
JWT_SECRET="t402-disposable-local-jwt-secret-not-for-any-other-use-2026"

db_url="postgres://${DB_USER}:${DB_PASSWORD}@127.0.0.1:${DB_PORT}/${DB_NAME}?sslmode=disable"

container_is_ours() {
  [ "$(docker inspect -f '{{ index .Config.Labels "tevvit.t402.e2e" }}' "$CONTAINER" 2>/dev/null || true)" = "true" ]
}

case "${1:-status}" in
  up)
    if ! docker info >/dev/null 2>&1; then
      echo "Docker Desktop must be running to start the isolated T-402 database." >&2
      exit 1
    fi
    mkdir -p "$DEV_DIR"
    if docker inspect "$CONTAINER" >/dev/null 2>&1; then
      if ! container_is_ours; then
        echo "Refusing to use existing container '$CONTAINER' without the T-402 isolation label." >&2
        exit 1
      fi
      echo "An isolated T-402 database container already exists; refusing to reuse possibly stale test data." >&2
      echo "Run '$0 down' to remove only that labeled throwaway container, then retry." >&2
      exit 1
    fi
    docker run -d --rm \
      --name "$CONTAINER" \
      --label tevvit.t402.e2e=true \
      -e "POSTGRES_DB=$DB_NAME" \
      -e "POSTGRES_USER=$DB_USER" \
      -e "POSTGRES_PASSWORD=$DB_PASSWORD" \
      -p "127.0.0.1:${DB_PORT}:5432" \
      postgres:17-alpine >/dev/null
    ready=false
    for _ in $(seq 1 45); do
      if docker exec "$CONTAINER" pg_isready -U "$DB_USER" -d "$DB_NAME" >/dev/null 2>&1; then
        ready=true
        break
      fi
      sleep 1
    done
    if [ "$ready" != true ]; then
      echo "Isolated PostgreSQL did not become ready. Run '$0 down' to remove its labeled container." >&2
      exit 1
    fi
    cd "$BACKEND_DIR"
    export APP_ENV=local API_HOST=127.0.0.1 API_PORT=8080
    export DATABASE_URL="$db_url" JWT_SECRET="$JWT_SECRET"
    export PLATFORM_ADMIN_EMAILS="$ADMIN_EMAIL"
    export CORS_ALLOWED_ORIGINS="http://localhost:3000,http://localhost:3001,http://localhost:3002,http://127.0.0.1:3000,http://127.0.0.1:3001,http://127.0.0.1:3002"
    export WHATSAPP_PROVIDER=mock EMAIL_PROVIDER=mock STORAGE_PROVIDER=mock
    go run ./cmd/migrate up
    TEVVIT_BOOTSTRAP_ADMIN_EMAIL="$ADMIN_EMAIL" \
      TEVVIT_BOOTSTRAP_ADMIN_PASSWORD="$ADMIN_PASSWORD" \
      TEVVIT_BOOTSTRAP_ADMIN_NAME="T-402 Disposable E2E Admin" \
      go run ./cmd/bootstrap-admin
    go build -o "$DEV_DIR/api" ./cmd/api
    nohup env APP_ENV="$APP_ENV" API_HOST="$API_HOST" API_PORT="$API_PORT" \
      DATABASE_URL="$DATABASE_URL" JWT_SECRET="$JWT_SECRET" \
      PLATFORM_ADMIN_EMAILS="$PLATFORM_ADMIN_EMAILS" \
      CORS_ALLOWED_ORIGINS="$CORS_ALLOWED_ORIGINS" \
      WHATSAPP_PROVIDER=mock EMAIL_PROVIDER=mock STORAGE_PROVIDER=mock \
      "$DEV_DIR/api" >"$DEV_DIR/api.log" 2>&1 &
    echo $! >"$DEV_DIR/api.pid"
    for _ in $(seq 1 40); do
      if curl -fsS http://127.0.0.1:8080/readyz >/dev/null 2>&1; then
        echo "Disposable T-402 stack ready: DB=${DB_NAME} on 127.0.0.1:${DB_PORT}, API on :8080."
        echo "Local-only HQ login: ${ADMIN_EMAIL} (password is stored in this script; do not reuse it)."
        exit 0
      fi
      sleep 0.5
    done
    echo "API readiness failed; inspect $DEV_DIR/api.log. Run '$0 down' to discard the isolated DB." >&2
    exit 1
    ;;
  down)
    if [ -f "$DEV_DIR/api.pid" ]; then
      api_pid="$(cat "$DEV_DIR/api.pid")"
      api_command="$(ps -p "$api_pid" -o command= 2>/dev/null || true)"
      case "$api_command" in
        *"$DEV_DIR/api"*) kill "$api_pid" 2>/dev/null || true ;;
      esac
      rm -f "$DEV_DIR/api.pid"
    fi
    if docker inspect "$CONTAINER" >/dev/null 2>&1; then
      if ! container_is_ours; then
        echo "Refusing to remove '$CONTAINER': the required T-402 isolation label is missing." >&2
        exit 1
      fi
      docker stop "$CONTAINER" >/dev/null
      echo "Removed only the isolated T-402 PostgreSQL container and its temporary database."
    else
      echo "No isolated T-402 PostgreSQL container exists."
    fi
    ;;
  status)
    if container_is_ours && docker exec "$CONTAINER" pg_isready -U "$DB_USER" -d "$DB_NAME" >/dev/null 2>&1; then
      echo "Disposable PostgreSQL: ready (${DB_NAME}, 127.0.0.1:${DB_PORT})"
    else
      echo "Disposable PostgreSQL: stopped"
    fi
    if curl -fsS http://127.0.0.1:8080/readyz >/dev/null 2>&1; then
      echo "T-402 API: ready (127.0.0.1:8080)"
    else
      echo "T-402 API: stopped"
    fi
    ;;
  *)
    echo "Usage: $0 {up|status|down}" >&2
    exit 2
    ;;
esac
