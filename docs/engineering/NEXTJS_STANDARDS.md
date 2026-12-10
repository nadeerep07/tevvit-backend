# Next.js & TypeScript Engineering Standards

Applies to `apps/shop-web`, `apps/super-admin`, and `packages/*`.

1. **TypeScript Strict Mode**: `strict: true`, `noUncheckedIndexedAccess: true`, zero `any` (use `unknown` + Zod narrowing).
2. **State Separation**:
   - Server state: TanStack Query (keyed with `organizationId` so switching orgs never shows stale tenant data).
   - Forms: React Hook Form + Zod.
   - Local UI state: Zustand (never store API entities or auth secrets in Zustand).
3. **Design Preservation**: Always consume tokens from `@tevvit/design-tokens` and primitives from `@tevvit/ui`. Never let raw shadcn/ui defaults override Stitch typography, spacing, or active navigation styles.
4. **Responsive & Accessible**: Verify layouts at `390px`, `768px`, `1280px`, and `1440px`. Include loading skeletons, empty states, actionable error states, disabled submit buttons during mutations, and confirmation dialogs for destructive transitions.
5. **Security**: Never store refresh tokens in `localStorage`. Never inject tenant-provided HTML/CSS (`dangerouslySetInnerHTML` forbidden). Clear query caches on logout and org switch.
6. **App Separation**: Shop Owner Admin lives inside `apps/shop-web` under role-gated `/owner/*` routes. Tevvit Super Admin lives in `apps/super-admin` with permanent Tevvit branding.
