# ADR-0009: PostgreSQL-Backed Background Job Queue (River)

- **Decision ID**: ADR-0009
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Work order actions trigger asynchronous side effects (WhatsApp Cloud API templates, emails, push notifications, cleanup) that must not block HTTP requests and must not be lost if the process crashes.

## Options Considered
1. **River (`riverqueue/river`) on PostgreSQL 17**
2. Redis + Asynq / Machinery
3. RabbitMQ / Amazon SQS

## Selected Decision
Use **River** backed by PostgreSQL 17, executed by `backend/cmd/worker`.

## Justification
- Enables atomic transactional outbox: work order state update and job enqueue succeed or roll back in the exact same PostgreSQL transaction.
- Zero additional broker infrastructure cost or operational footprint in Phase 1.

## Consequences
- Worker load shares PostgreSQL IOPS; bounded concurrency prevents starving API traffic.

## Risks
- High future notification throughput could warrant extracting a dedicated worker DB/queue; River job handlers remain decoupled from domain logic.

## Follow-Up Requirements
- Configure River queues (`notifications`, `provisioning`, `maintenance`) in `backend/cmd/worker`.
