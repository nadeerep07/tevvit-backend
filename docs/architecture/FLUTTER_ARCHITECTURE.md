# Flutter Mobile Architecture (`apps/mobile`)

The Flutter application (Android & iOS) is developed **in parallel** with the web application against the same `/api/v1` Go backend. One shared binary dynamically adapts to any authenticated tenant.

## 1. Feature-First Clean Architecture

```text
apps/mobile/lib/
├── core/
│   ├── config/          # Env config, app version checker, provisional IDs
│   ├── di/              # get_it composition root (constructor DI)
│   ├── network/         # Dio client, auth refresh interceptor, error mapper
│   ├── router/          # go_router with auth & role guards
│   ├── storage/         # flutter_secure_storage wrapper (tokens only)
│   ├── theme/           # TevvitTheme + DynamicTenantTheme (ThemeExtension)
│   └── widgets/         # Shared adaptive widgets, CurrencyText (dirham_symbol)
└── features/
    ├── auth/            # data / domain / presentation (bloc)
    ├── branding/        # Tenant theme & org switcher cubit
    ├── work_orders/     # data / domain / presentation (bloc)
    ├── customers/       # data / domain / presentation (bloc)
    ├── quotations/      # data / domain / presentation (bloc)
    ├── payments/        # data / domain / presentation (bloc)
    └── dashboard/       # Operational & owner overview
```

## 2. Mandatory Mobile Standards

- **State Management**: `flutter_bloc` (`Bloc` for event-driven workflows like work order lifecycle; `Cubit` for simpler state like theme or filter selection) with `equatable`.
- **Responsive Layout**: `responsive_sizer` combined with `LayoutBuilder`, `SafeArea`, and bounded `textScaler` clamps so text remains readable on small phones and tablets without grotesque proportional scaling.
- **Currency Formatting**: Use `dirham_symbol` **only** when `currency == "AED"`. Other currencies (`INR`, `USD`, etc.) use `intl` `NumberFormat.currency`.
- **Security**: Access & refresh tokens live exclusively in `flutter_secure_storage`. Logout clears secure storage, Dio interceptors, and resets all tenant-scoped BLoCs.
- **Version Management**: Startup calls `GET /api/v1/app-config?platform=android|ios&version=...`. Uses semantic version + build-number comparison (never string comparison) with safe fallback if offline so users are never trapped in update loops.
- **Provisional App Identifiers**: `com.tevvit.app` (Android `applicationId` & iOS `CFBundleIdentifier`) — **provisional until founder approves final commercial sub-brand**.
