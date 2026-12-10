#!/usr/bin/env bash
# Initializes the three independent Git repositories inside the shared tevvit/ workspace.
# Run once locally on your workstation (outside sandboxed environments).
# Does NOT create a fourth Git repo in the parent tevvit/ directory and does NOT push to remotes.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

for repo in tevvit-backend tevvit-web tevvit-mobile; do
  REPO_PATH="$ROOT_DIR/$repo"
  if [ -d "$REPO_PATH/.git" ]; then
    echo "[$repo] Git repository already initialized — skipping."
  else
    echo "[$repo] Initializing independent Git repository on branch main..."
    git -C "$REPO_PATH" init -b main
  fi
done

echo "Done. Remember to add private GitHub remotes under the Tevvit org when ready."
