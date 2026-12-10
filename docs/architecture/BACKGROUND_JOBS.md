# Background Jobs Architecture

Tevvit uses **River** (`riverqueue/river`) backed by the same **PostgreSQL 17** database (see [ADR-0009](../decisions/ADR-0009-postgres-background-jobs.md)).

## 1. Why PostgreSQL-Backed Jobs (River)

- **Atomic Outbox Guarantee**: Work order updates and outbound notification jobs commit in the **exact same SQL transaction**, eliminating dual-write drift between Postgres and Redis/RabbitMQ.
- **Zero Extra Infrastructure**: No separate broker to secure, patch, back up, or pay for in Phase 1.
- **Clean Process Separation**: `cmd/worker` runs independently from `cmd/api` so slow external API calls never starve HTTP worker threads.

## 2. Job Queues & Policies

| Queue | Job Types | Concurrency | Retry Policy |
| :--- | :--- | :---: | :--- |
| `notifications` | `whatsapp.send_template`, `email.send_transactional`, `push.send_fcm` | Bounded (e.g., 10) | Max 5 attempts, exponential backoff; non-retryable 4xx fails immediately |
| `provisioning` | `tenant.provision_schema`, `tenant.migrate_schema` | Serialized / low (2) | Max 3 attempts; idempotent step tracking |
| `maintenance` | `storage.cleanup_orphans`, `quotations.expire_stale`, `sessions.purge_expired` | Low (2) | Periodic cron via River PeriodicJobs |

## 3. Idempotency & Ambiguous Failure Handling

- Every job payload carries `organization_id` (UUID) and an explicit `idempotency_key`.
- Workers re-verify organization status and entitlements before executing side effects.
- For WhatsApp HTTP timeouts where Meta may have already accepted the request, jobs record `ambiguous_timeout` and avoid blind immediate resends that could double-message customers.
