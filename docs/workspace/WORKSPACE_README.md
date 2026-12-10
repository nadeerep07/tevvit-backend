# Tevvit Platform — Multi-Repository Local Workspace

> **Make better happen.**

This directory (`tevvit/`) is the shared local Antigravity engineering workspace coordinating **three independent private Git repositories** (see [ADR-0017](docs/decisions/ADR-0017-three-independent-repositories.md) & [ADR-0018](docs/decisions/ADR-0018-independent-owner-admin-app.md)):

| Repository | Stack | Responsibility | Ports / Distribution |
| :--- | :--- | :--- | :--- |
| [`tevvit-backend/`](tevvit-backend/) | Go, PostgreSQL 17, OpenAPI v1 | Centralized API, worker, migrations, canonical contracts, production EC2 deploy orchestration, canonical `docs/` | `api.tevvit.com` (`:8080`) |
| [`tevvit-web/`](tevvit-web/) | Next.js, pnpm, Turborepo, Tailwind | `apps/shop-web` (PWA), `apps/owner-admin`, `apps/super-admin`, 7 shared `packages/*` | `app.tevvit.com` (`:3000`), `owner.tevvit.com` (`:3001`), `admin.tevvit.com` (`:3002`) |
| [`tevvit-mobile/`](tevvit-mobile/) | Flutter, Dart, `flutter_bloc` | Native Android & iOS operational mobile app (built in parallel) | Google Play & Apple App Store (never deployed to EC2) |

## Quick Workspace Bootstrap

1. **Initialize the 3 independent Git repositories** (run once locally):
   ```bash
   ./scripts/init-git-repos.sh
   ```
2. **Start shared local database & mock services** (from `tevvit-backend` only — avoids conflicting Postgres containers):
   ```bash
   cd tevvit-backend && cp .env.example .env && make up && make api
   ```
3. **Run any web app you are working on** (from `tevvit-web`):
   ```bash
   cd tevvit-web && cp .env.example .env.local && pnpm install
   pnpm dev:shop    # :3000
   pnpm dev:owner   # :3001
   pnpm dev:admin   # :3002
   ```
4. **Run Flutter mobile app** (from `tevvit-mobile`):
   ```bash
   cd tevvit-mobile && flutter pub get && flutter run
   ```
5. **Sync canonical docs** after editing `tevvit-backend/docs/`:
   ```bash
   ./scripts/sync-workspace-docs.sh
   ```

See [`docs/operations/LOCAL_SETUP.md`](docs/operations/LOCAL_SETUP.md) and [`PROJECT_STATUS.md`](PROJECT_STATUS.md) for full details.
