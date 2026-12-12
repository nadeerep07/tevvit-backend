# Progressive Web App (PWA) Architecture (`apps/shop-web`)

`apps/shop-web` is installable on Android Chrome and iOS Safari as a standalone application for shop staff.

## 1. Core PWA Components

- **Web App Manifest** (`apps/shop-web/public/manifest.webmanifest`):
  - `display: "standalone"`, `start_url: "/"`, `scope: "/"`
  - Official Tevvit theme colour (`#4F46E5`) and background colour (`#F8FAFC`)
  - Official Tevvit icons (`192x192`, `512x512`, maskable `512x512`, Apple touch icon — using provisional assets derived from approved 4-layer SVG geometry until founder signs off on final `assets/brand/` files).
- **Controlled Service Worker**:
  - Caches **only** immutable static assets (hashed JS/CSS bundles, fonts, static icons, `/offline`).
  - **NEVER** caches authenticated `/api/v1/*` JSON responses, `/t/*` tracking pages, auth cookies, or private Cloudinary media URLs.
  - On logout or organization switch, explicitly clears any runtime caches and TanStack Query memory cache so data never leaks across users or tenants.
- **Update Flow**: Detects new service worker version and shows a non-intrusive "Update available — Reload" banner.
- **Offline Handling (Phase 1)**: Displays a clear offline banner and disables mutating actions rather than falsely reporting success. Full offline work order queuing is deferred to a future phase.
- **Mobile Safe Areas**: Uses `viewport-fit=cover` and `env(safe-area-inset-*)` padding for bottom navigation bars and sticky primary buttons on notched iOS/Android devices.
