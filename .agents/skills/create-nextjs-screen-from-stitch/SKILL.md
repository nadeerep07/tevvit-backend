---
name: create-nextjs-screen-from-stitch
description: >-
  Use this skill when implementing a new Next.js screen in apps/shop-web or
  apps/super-admin from approved Google Stitch exports and Tevvit design tokens.
---

# Create a Next.js Screen from Stitch

## Procedure
1. Inspect `docs/engineering/DESIGN_SYSTEM.md`, `docs/engineering/NEXTJS_STANDARDS.md`, and any matching export in `references/stitch-designs/`.
2. Verify the feature is in-scope for Phase 1 (`docs/product/PHASE_1_SCOPE.md`) — do not implement deferred Stitch elements unapproved for Phase 1.
3. Extract reusable tokens into `packages/design-tokens` and shared primitives into `packages/ui` rather than copying raw HTML.
4. Bind data via TanStack Query + `@tevvit/api-client` (keyed by `organizationId`), validate forms with React Hook Form + Zod, and implement loading skeletons, empty states, and error states.
5. Verify responsive layouts at `390px`, `768px`, `1280px`, and `1440px`, then run `pnpm typecheck`, `pnpm lint`, and `pnpm test`.
