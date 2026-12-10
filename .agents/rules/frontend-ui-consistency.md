---
trigger: model_decision
description: Enforce Next.js TypeScript standards, Stitch design preservation, dynamic tenant branding, and PWA safety whenever editing apps/shop-web, apps/super-admin, or tevvit-web/packages/*.
---

# Tevvit Frontend UI Consistency Rule
- Follow `docs/engineering/NEXTJS_STANDARDS.md` and `docs/engineering/DESIGN_SYSTEM.md`.
- Preserve Stitch typography (`Wix Madefor Display`, `Instrument Sans`, `Red Hat Mono`) and tokens from `@tevvit/design-tokens`.
- Never recreate Tevvit logos with synthetic SVG paths; never use industry-specific illustrations for universal auth/splash screens.
- Separate server state (TanStack Query), forms (RHF + Zod), and local UI state (Zustand). Clear all query caches on logout or org switch.
- Never store refresh tokens in `localStorage` or cache authenticated `/api/v1/*` responses in the PWA service worker.
- Test responsive views at `390px`, `768px`, `1280px`, and `1440px` with zero dead buttons or fake metrics.
