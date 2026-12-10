---
trigger: model_decision
description: Enforce Flutter Clean Architecture, flutter_bloc, responsive_sizer, dirham_symbol, and secure storage standards whenever editing tevvit-mobile/.
---

# Tevvit Flutter Architecture Rule
- Follow `docs/engineering/FLUTTER_STANDARDS.md`: feature-first Clean Architecture + `flutter_bloc` (BLoC/Cubit) + `equatable` + `get_it` constructor DI.
- Use `responsive_sizer` paired with `LayoutBuilder`, `SafeArea`, and readable text scaling clamps.
- Use `dirham_symbol` exclusively for `AED` amounts; use `intl` `NumberFormat.currency` for all other currencies.
- Store auth tokens exclusively in `flutter_secure_storage`, never `shared_preferences`.
- Use `TevvitSymbolAnimation` (`AnimationController`, never per-frame BLoC states) and `lib/core/widgets/brand/*` for splash (1650ms) and looping loader (2200ms); respect `MediaQuery.disableAnimationsOf(context)`.
- For every new user-facing mobile feature, evaluate Product Tour impact: register stable semantic `TevvitTourTarget` IDs and update `ProductTourCubit` tour definitions when targets change; never emit per-frame BLoC states for spotlight animations.
- Compare app versions using semantic version + build number logic, never raw string comparison.
