# Local Development Setup Guide (Three-Repository Workspace)

## 1. Shared Local Services (Start Once in `tevvit-backend`)

To avoid conflicting PostgreSQL containers, `tevvit-backend/docker-compose.yml` owns the single shared local infrastructure stack (bound to `127.0.0.1` only):
- **PostgreSQL 17**: `localhost:5432`
- **MinIO (S3 Mock)**: `localhost:9000` (Console `localhost:9001`)
- **Mailpit (Email Mock)**: SMTP `localhost:1025`, UI `localhost:8025`

```bash
cd tevvit-backend
cp .env.example .env
make up
make migrate-up
```

## 2. Running Only the Application You Need

### Backend API & Worker (`tevvit-backend`)
```bash
cd tevvit-backend
make api      # http://localhost:8080/healthz
make worker   # separate terminal (optional unless testing async jobs)
```

### Web Applications (`tevvit-web`)
```bash
cd tevvit-web
cp .env.example .env.local
pnpm install

# Run only the app you are working on:
pnpm dev:shop   # Shop Web / PWA   -> http://localhost:3000
pnpm dev:owner  # Owner Admin      -> http://localhost:3001
pnpm dev:admin  # Super Admin      -> http://localhost:3002
```

### Flutter Mobile App (`tevvit-mobile`)
```bash
cd tevvit-mobile
flutter pub get
flutter run --dart-define=API_BASE_URL=http://localhost:8080/api/v1
# Android emulator: --dart-define=API_BASE_URL=http://10.0.2.2:8080/api/v1
```

## 3. Keeping Workspace Docs Synchronized
Always edit cross-project documentation inside `tevvit-backend/docs/` (canonical), then run from parent `tevvit/`:
```bash
./scripts/sync-workspace-docs.sh
```
