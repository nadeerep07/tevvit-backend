# Flutter & Dart Engineering Standards (`apps/mobile`)

1. **Architecture**: Feature-first Clean Architecture (`presentation/`, `domain/`, `data/`) with `get_it` constructor injection.
2. **State Management**: `flutter_bloc` (`Bloc` for multi-event workflows, `Cubit` for simple state) + `equatable`. Never put business logic or `Dio` calls directly in `Widget.build`.
3. **Responsive Layout**: Use `responsive_sizer` together with `LayoutBuilder`, `SafeArea`, and bounded `MediaQuery.textScaler` clamps. Never proportionally scale every widget blindly at the expense of readability.
4. **Currency & Localization**:
   - Render AED amounts using `dirham_symbol` via a centralized `TevvitMoneyText` widget.
   - Render all other currencies via `intl` `NumberFormat.currency`.
   - Never hardcode `AED`, `+971`, or `Asia/Dubai` in core business logic.
5. **Dynamic Theming**: Expose validated tenant colours via a `TevvitTenantTheme` `ThemeExtension`. Fall back to Tevvit Electric Indigo (`#4F46E5`) pre-auth.
6. **Credential Storage**: Store tokens exclusively in `flutter_secure_storage`. Use `shared_preferences` only for non-sensitive UI preferences (e.g., dark mode toggle).
7. **API Compatibility**: Tolerate unknown JSON fields and unknown enum values gracefully so older installed builds never crash after backend additive releases.
8. **Toolchain**: Pin Flutter & Dart stable version via FVM (`.fvmrc` when initialized on dev workstation) and enforce `flutter analyze` + `flutter test` in CI.
