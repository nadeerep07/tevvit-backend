#!/usr/bin/env bash
# Reconstructs and synchronizes the shared parent tevvit/ Antigravity workspace
# from the canonical version-controlled sources inside tevvit-backend and tevvit-web.
#
# Run from either parent tevvit/ or directly via ./tevvit-backend/scripts/sync-workspace-docs.sh
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [ "$(basename "$(dirname "$SCRIPT_DIR")")" = "tevvit-backend" ]; then
  ROOT_DIR="$(cd "$SCRIPT_DIR/../.." && pwd)"
else
  ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
fi

echo "Syncing canonical docs (tevvit-backend/docs -> docs/)..."
mkdir -p "$ROOT_DIR/docs"
rsync -a --delete "$ROOT_DIR/tevvit-backend/docs/" "$ROOT_DIR/docs/"

echo "Syncing canonical Antigravity agents, rules & skills (tevvit-backend/.agents -> .agents/)..."
mkdir -p "$ROOT_DIR/.agents"
rsync -a --delete "$ROOT_DIR/tevvit-backend/.agents/" "$ROOT_DIR/.agents/"

echo "Syncing workspace root docs (AGENTS.md, README.md, PROJECT_CONTEXT.md, PROJECT_STATUS.md)..."
cp "$ROOT_DIR/tevvit-backend/docs/workspace/WORKSPACE_AGENTS.md" "$ROOT_DIR/AGENTS.md"
cp "$ROOT_DIR/tevvit-backend/docs/workspace/WORKSPACE_README.md" "$ROOT_DIR/README.md"
cp "$ROOT_DIR/tevvit-backend/PROJECT_CONTEXT.md" "$ROOT_DIR/PROJECT_CONTEXT.md"
cp "$ROOT_DIR/tevvit-backend/PROJECT_STATUS.md" "$ROOT_DIR/PROJECT_STATUS.md"

echo "Syncing workspace scripts (tevvit-backend/scripts -> scripts/)..."
mkdir -p "$ROOT_DIR/scripts"
rsync -a "$ROOT_DIR/tevvit-backend/scripts/" "$ROOT_DIR/scripts/"

if [ -d "$ROOT_DIR/tevvit-web/references/stitch-designs" ]; then
  echo "Syncing Stitch design references (tevvit-web/references -> references/)..."
  mkdir -p "$ROOT_DIR/references/stitch-designs"
  rsync -a "$ROOT_DIR/tevvit-web/references/stitch-designs/" "$ROOT_DIR/references/stitch-designs/"
fi

echo "Full workspace sync complete."
