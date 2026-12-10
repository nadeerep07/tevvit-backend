# ADR-0006: Flutter with `flutter_bloc` for Parallel Mobile App

- **Decision ID**: ADR-0006
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Tevvit requires a native Android and iOS application developed simultaneously with the web app, adapting dynamically to any authenticated organization without per-client app builds.

## Options Considered
1. **Flutter + `flutter_bloc` + `responsive_sizer` + `dirham_symbol`**
2. React Native
3. Separate native Swift/Kotlin apps

## Selected Decision
Use **Flutter** with **feature-first Clean Architecture**, **`flutter_bloc`** (BLoC/Cubit), **`responsive_sizer`**, and **`dirham_symbol`** (for AED).

## Justification
- Confirmed founder technology preference; predictable, testable state management with `bloc_test`; single codebase for Android and iOS; strong theming support via `ThemeExtension` for dynamic tenant branding.

## Consequences
- Requires FVM-pinned Flutter SDK and parallel API compatibility testing against `/api/v1`.

## Risks
- Over-scaling text via `responsive_sizer` hurting accessibility; mitigated by pairing with `LayoutBuilder` and clamped `textScaler`.

## Follow-Up Requirements
- Finalize Android `applicationId` and iOS `bundleIdentifier` (provisional: `com.tevvit.app`) before store submission.
