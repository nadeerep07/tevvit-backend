---
name: manage-product-tour
description: >-
  Use this skill whenever adding, updating, renaming, or removing a user-facing
  feature to evaluate Product Tour impact, register semantic tour targets, and
  keep role-based walkthroughs accurate.
---

# Manage Product Tour Steps & Targets

## Procedure
1. Read `docs/product/PRODUCT_TOUR_REQUIREMENTS.md` and `docs/architecture/PRODUCT_TOUR_ARCHITECTURE.md`.
2. Evaluate the new or modified feature:
   - Does it warrant a coach mark (high-value workflow entry point, not minor utility buttons)?
   - Which permissions (`requiredPermissions`) and entitlements (`requiredFeatures`) gate it?
   - Does it belong to an existing intro tour or a separate versioned feature guide?
3. Register a stable semantic target ID (e.g., `workorders.create`, `owner.branding`):
   - **Web**: Wrap target with `<ProductTourTarget targetId="...">` (or `data-tour="..."`) and add the step to the app's `src/features/product-tour/tours/registry.ts`.
   - **Flutter**: Wrap target with `TevvitTourTarget(targetId: '...', registry: ...)` and register the `TourStep`.
4. Never register targets for unimplemented screens. If renaming or removing an existing target, update its tour definition and tests in the same PR.
5. Verify permission filtering, missing-target skipping, and zero unintended business mutations via automated tests.
