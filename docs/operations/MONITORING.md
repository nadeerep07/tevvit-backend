# Monitoring & Observability

1. **Structured Logging**: Go `log/slog` JSON logs shipped to CloudWatch Logs (or host log rotation) with `request_id`, `organization_id`, `actor_id`, `route`, `status_code`, `duration_ms`. Sensitive fields redacted.
2. **Health Probes**:
   - `GET /healthz`: Fast process liveness check (no external deps).
   - `GET /readyz`: Verifies PostgreSQL connectivity and critical startup configuration.
3. **Key Operational Metrics & Alerts**:
   - HTTP 5xx rate (`> 1%` over 5m) and p95 latency (`> 500ms`).
   - PostgreSQL connection pool saturation (`> 80%`) and disk free space (`< 20%`).
   - River background queue depth, failed/dead-letter jobs, and WhatsApp webhook signature failure spikes.
   - Daily backup job success/failure heartbeat.
   - Mobile Crashlytics crash-free session rate (`< 99%`).
