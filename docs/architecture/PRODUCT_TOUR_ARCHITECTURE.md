# Product Tour & Coach Marks Architecture

## 1. Cross-Platform Architecture

```mermaid
flowchart LR
    subgraph Clients["Frontend Tour Registries (Zero Duplication)"]
        WEB["tevvit-web/packages/ui/src/product-tour<br/>(Shared React Spotlight + Tooltip + Provider)"]
        MOB["tevvit-mobile/lib/core/product_tour<br/>(Shared Flutter Spotlight + ProductTourCubit)"]
    end

    subgraph Backend["tevvit-backend/internal/modules/producttour"]
        API["GET /api/v1/product-tours/progress<br/>PUT /api/v1/product-tours/{tourId}/progress"]
    end

    subgraph DB["PostgreSQL 17"]
        TEN["tenant_<hex>.product_tour_progress"]
        PLT["platform.admin_product_tour_progress"]
    end

    WEB --> API
    MOB --> API
    API --> TEN
    API --> PLT
```

## 2. Design Decisions
- **Zero-Dependency Native Engines**:
  - **Web**: Pure React 19 + SVG cutout mask (`ProductTourSpotlight`, `ProductTourTooltip`, `ProductTourProvider`) inside `@tevvit/ui` instead of Driver.js — eliminates React 19 hydration friction and natively inherits `--brand-primary` CSS custom properties.
  - **Flutter**: Native `CustomPainter` (`PathOperation.difference`) + `TevvitTourTargetRegistry` (`GlobalKey`) + `ProductTourCubit` (`flutter_bloc`) instead of tightly coupling to `showcaseview` / `tutorial_coach_mark`. Zero per-frame BLoC emissions.
- **Semantic Target Identifiers**: Targets register stable semantic keys (`dashboard.overview`, `workorders.create`, `owner.branding`, `owner.whatsapp`) via `data-tour` (web) or `TevvitTourTarget` (Flutter) — never brittle CSS classes or hardcoded coordinates.
- **Tour Versioning**: Independent of API and mobile app versions (`shop.introduction` v1, `owner.introduction` v1). Missing targets on older mobile builds are safely skipped so users are never trapped.
- **Tenant & User Isolation**: Tenant tour progress lives in `tenant_<hex>.product_tour_progress`; Super Admin progress lives in `platform.admin_product_tour_progress`. Users can only read/update their own progress. Progress sync failure never blocks app access.
