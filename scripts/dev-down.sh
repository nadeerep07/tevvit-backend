#!/usr/bin/env bash
# Cleanly stops local Tevvit Go API, Worker, and Docker PostgreSQL (preserving data volume).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACKEND_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
DEV_DIR="$BACKEND_DIR/.dev"
cd "$BACKEND_DIR"

for svc in api worker; do
  if [ -f "$DEV_DIR/${svc}.pid" ]; then
    PID="$(cat "$DEV_DIR/${svc}.pid")"
    if kill -0 "$PID" 2>/dev/null; then
      echo "Stopping tevvit-${svc} (PID ${PID})..."
      kill "$PID" 2>/dev/null || true
    fi
    rm -f "$DEV_DIR/${svc}.pid"
  fi
done

if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  echo "Stopping Docker PostgreSQL (preserving tevvit_pgdata volume)..."
  docker compose stop postgres
fi

echo "Tevvit local backend stopped."
