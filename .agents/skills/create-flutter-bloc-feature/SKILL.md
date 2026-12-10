---
name: create-flutter-bloc-feature
description: >-
  Use this skill when building a new feature in tevvit-mobile/ using Clean
  Architecture, flutter_bloc, responsive_sizer, and dirham_symbol.
---

# Create a Flutter BLoC Feature

## Procedure
1. Read `docs/engineering/FLUTTER_STANDARDS.md`, `docs/architecture/FLUTTER_ARCHITECTURE.md`, and `tevvit-backend/contracts/openapi/openapi.v1.yaml`.
2. Scaffold feature folders under `tevvit-mobile/lib/features/<feature>/`:
   - `domain/` (entities, repository interface, use cases)
   - `data/` (OpenAPI-aligned DTOs tolerating unknown fields/enums, Dio data source, repository impl)
   - `presentation/` (`bloc/` or `cubit/`, `pages/`, `widgets/`)
3. Register dependencies via constructor injection in `tevvit-mobile/lib/core/di/`.
4. Use `responsive_sizer` + `LayoutBuilder` + `SafeArea`, `TevvitMoneyText` (`dirham_symbol` for AED only), and dynamic `TevvitTenantTheme`.
5. Write `bloc_test` and widget tests under `tevvit-mobile/test/`, then run `cd apps/mobile && flutter analyze && flutter test`.
