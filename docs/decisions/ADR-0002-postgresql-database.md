# ADR-0002: PostgreSQL as Primary Authoritative Database

- **Decision ID**: ADR-0002
- **Date**: 2026-12-10
- **Status**: Accepted

## Context
Tevvit manages strongly relational, transactional data (work orders, atomic sequence counters, versioned quotations, financial payments, audit logs) plus industry-extensible custom fields and background job queues.

## Options Considered
1. **PostgreSQL 17**
2. MySQL 8
3. MongoDB

## Selected Decision
Use **PostgreSQL 17** as the single authoritative database.

## Justification
- Superior transactional DDL (safe migrations), native schema-per-tenant support, `JSONB` with indexing for extensible custom fields, `SELECT ... FOR UPDATE`, and native support for River background queues.

## Consequences
- Eliminates need for separate NoSQL stores or job brokers in Phase 1.

## Risks
- Connection pool exhaustion if unmanaged; mitigated via `pgxpool` sizing and query timeouts.

## Follow-Up Requirements
- Establish separate least-privilege PostgreSQL roles (`tevvit_owner`, `tevvit_app`, `tevvit_worker`, `tevvit_backup`).
