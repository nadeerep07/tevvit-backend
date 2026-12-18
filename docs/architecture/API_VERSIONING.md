# API Versioning & Backward Compatibility Policy

Installed Flutter mobile applications cannot be updated instantaneously across all user devices. API compatibility is therefore a first-class engineering invariant.

The additive contract published on 2026-12-13 is OpenAPI contract version `1.3.0` under the unchanged `/api/v1` major path. Both web and Flutter consumer `contracts.lock.json` pins track this contract version; contract versioning does not replace API major versioning.

## 1. Version Separation

- **API Major Version** (`/api/v1`, `/api/v2`): Governs wire contract compatibility.
- **Backend Release Version** (`v1.4.2`): Deployed continuously without bumping `/api/v1`.
- **Native App Version** (`1.2.0+15`): Managed independently per platform (Android / iOS) via `GET /api/v1/app-config`.

## 2. Backward-Compatible vs. Breaking Changes

| Allowed in `/api/v1` (Non-Breaking) | Forbidden in `/api/v1` (Requires `/api/v2`) |
| :--- | :--- |
| Adding new endpoints | Removing or renaming response fields |
| Adding optional response fields | Changing a field's data type or nullability |
| Adding optional request query/body fields | Making an optional request field required |
| Adding new enum values (clients must tolerate unknown enums) | Changing state machine semantics in a way older clients break on |

## 3. Compatibility Architecture

```mermaid
flowchart LR
    C1["Flutter 1.0 (Older)"] --> V1["Transport Adapter /api/v1"]
    C2["Shop Web (Latest)"] --> V1
    C3["Future Client"] --> V2["Transport Adapter /api/v2"]
    V1 --> UC["Shared Application Use Cases & Domain Logic"]
    V2 --> UC
```

- When `/api/v2` is eventually needed, version-specific transport adapters map to the **same shared application/domain layer** — never duplicate the backend.
- Database changes follow **expand-and-contract**: add new column -> deploy dual-read/write backend -> backfill -> ship updated mobile apps -> remove old column only after old app versions are retired.

## 4. Compatibility Matrix

| API Version | Min Android | Min iOS | Web Compatibility | Status | Sunset Date |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `/api/v1` | `1.0.0+1` | `1.0.0+1` | `shop-web 0.1+`, `super-admin 0.1+` | Active | None |

## 5. Deprecation Policy

- Minimum **90-day** deprecation window for major API versions with `Deprecation` and `Sunset` HTTP headers, except for documented security-critical emergency patches.
- Mobile force-updates are **never** activated until the target build is live and downloadable in Google Play / Apple App Store.
