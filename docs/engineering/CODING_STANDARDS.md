# Engineering & Coding Standards — Tevvit Platform

All code across Go, TypeScript/Next.js, and Dart/Flutter adheres to these foundational engineering standards:

1. **Pragmatic SOLID & Clean Architecture**: Separate transport/UI, application use cases, domain invariants, and infrastructure persistence. Never create empty boilerplate layers where a simple concrete implementation suffices.
2. **Fail-Fast Configuration**: Validate all required environment variables and configuration constraints at startup; refuse to boot with insecure defaults in staging/production.
3. **Explicit Transaction & Error Boundaries**: Always propagate `context.Context` (Go) / `AbortSignal` (Web) / `CancelToken` (Flutter). Wrap errors with actionable context without leaking secrets or SQL internals to API callers.
4. **Idempotency & Concurrency**: Mutating endpoints and background jobs must safely tolerate retries and concurrent callers via database transactions, row locks, optimistic version checks, and unique `idempotency_key` constraints.
5. **Observability**: Emit structured logs (`slog` JSON on backend) containing `request_id`, `organization_id` (UUID, not PII), `actor_id`, and `latency_ms`. Redact passwords, tokens, API keys, and presigned URLs.
6. **Zero Dead UI or Hardcoded Metrics**: Production screens must bind to real `/api/v1` responses. Mock data is restricted strictly to clearly scoped dev/test harnesses.
