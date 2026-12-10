---
trigger: model_decision
description: Enforce Flutter Clean Architecture, flutter_bloc, responsive_sizer, dirham_symbol, and secure storage standards whenever editing tevvit-mobile/.
---

# Tevvit Flutter Architecture Rule
- Follow `docs/engineering/FLUTTER_STANDARDS.md`: feature-first Clean Architecture + `flutter_bloc` (BLoC/Cubit) + `equatable` + `get_it` constructor DI.
- Use `responsive_sizer` paired with `LayoutBuilder`, `SafeArea`, and readable text scaling clamps.
- Use `dirham_symbol` exclusively for `AED` amounts; use `intl` `NumberFormat.currency` for all other currencies.
- Store auth tokens exclusively in `flutter_secure_storage`, never `shared_preferences`.
- Compare app versions using semantic version + build number logic, never raw string comparison.
