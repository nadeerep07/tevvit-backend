# System Architecture — Tevvit Platform

## 1. Architectural Style

Tevvit uses an **API-first, feature-first Modular Monolith** written in **Go**, backed by a single primary **PostgreSQL 17** deployment with **schema-per-tenant** isolation (proposed default; see [ADR-0007](../decisions/ADR-0007-schema-per-tenant-strategy.md)).

- **One Centralized Backend**: Separate deployable entrypoints (`cmd/api`, `cmd/worker`, `cmd/migrate`) sharing cleanly bounded internal modules.
- **Independent Frontend Applications**:
  - `apps/shop-web` (Next.js PWA — Shop Operations + role-gated Shop Owner Admin)
  - `apps/super-admin` (Next.js — Internal Tevvit Platform Administration)
  - `apps/mobile` (Flutter — Android & iOS operational app built in parallel)
- **No Premature Distributed Complexity**: Microservices, Kubernetes, Kafka, RabbitMQ, Elasticsearch, and Redis are explicitly excluded from Phase 1. Module boundaries are structured so high-scale modules (e.g., notifications/WhatsApp) can be extracted later without rewriting domain logic.

## 2. Overall System Architecture

```mermaid
flowchart LR
    subgraph Clients["Client Applications"]
        SW["Shop Web + Owner Admin<br/>(Next.js PWA — app.tevvit.com)"]
        SA["Tevvit Super Admin<br/>(Next.js — admin.tevvit.com)"]
        MOB["Mobile App<br/>(Flutter Android/iOS)"]
    end

    subgraph Edge["Edge / Reverse Proxy"]
        NGX["Nginx + TLS<br/>(api.tevvit.com)"]
    end

    subgraph Backend["Centralized Go Modular Monolith"]
        API["Go HTTP API Server<br/>(cmd/api — Chi + OpenAPI v1)"]
        WRK["Go Background Worker<br/>(cmd/worker — River Queue)"]
    end

    subgraph Data["Data & External Services"]
        PG["PostgreSQL 17<br/>(platform + jobs + tenant_* schemas)"]
        S3["Private AWS S3<br/>(Tenant-scoped uploads)"]
        META["Meta WhatsApp Cloud API"]
        SES["AWS SES / Email"]
        FCM["Firebase Cloud Messaging"]
    end

    SW --> NGX
    SA --> NGX
    MOB --> NGX
    NGX --> API
    API --> PG
    API --> S3
    WRK --> PG
    WRK --> META
    WRK --> SES
    WRK --> FCM
    META -- "Signed Webhooks" --> NGX
```

## 3. Protected API Request Lifecycle

```mermaid
flowchart TD
    R1["1. Request ID + Recovery + Structured Logging (slog)"] --> R2["2. Rate Limiting & Request Size Limit"]
    R2 --> R3["3. Authentication (JWT Verify / Cookie + CSRF)"]
    R3 --> R4["4. Server-Side Session Validation"]
    R4 --> R5["5. Tenant Resolution (Verified Membership -> Immutable Schema)"]
    R5 --> R6["6. Authorization (RBAC Permission + Object Scope)"]
    R6 --> R7["7. Subscription & Feature Entitlement Check"]
    R7 --> R8["8. Request Parse & Strict Input Validation"]
    R8 --> R9["9. Application Use Case + Domain Invariants"]
    R9 --> R10["10. Transaction-Scoped Tenant DB Commit (+ Atomic Job Enqueue)"]
    R10 --> R11["11. Versioned JSON Response (/api/v1)"]
```

## 4. Backend Module Structure

Each complex business module in `backend/internal/modules/<module>/` follows Clean Architecture pragmatically:
- `domain/` — Entities, value objects, state machines, domain errors, small consumer-side repository interfaces.
- `application/` — Use cases, transaction orchestration, authorization/entitlement coordination.
- `infrastructure/` — PostgreSQL (`sqlc`/`pgx`) repositories, external adapters.
- `transport/` — Thin HTTP handlers, DTO mapping, request validation.

Simple modules (e.g., `health`, `appconfig`) use a flat file layout without empty boilerplate directories.
