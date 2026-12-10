---
trigger: model_decision
description: Enforce PostgreSQL schema-per-tenant isolation, atomic reference IDs, and migration safety whenever touching database schemas, migrations, or tenant queries.
---

# Tevvit Database & Tenant Security Rule
- Never derive tenant schema names from user input or HTTP headers; validate immutable `tenant_<hex>` names strictly.
- All tenant queries must execute inside `tenant.WithTenantTx` using transaction-local `SET LOCAL search_path`. Never use session-level `SET search_path` on pooled connections.
- Never pass raw `*pgxpool.Pool` into tenant repositories.
- Generate reference IDs atomically inside transactions (`INSERT ... ON CONFLICT DO UPDATE ... RETURNING`); never use `SELECT MAX(id) + 1`.
- Use expand-and-contract migrations; never run destructive production migrations without explicit founder approval.
