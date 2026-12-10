# Infrastructure Cost Control & AWS Sizing Evaluation

Tevvit is launching with its first UAE client, so Phase 1 prioritizes lean, predictable recurring infrastructure spend while preserving production security.

## 1. PostgreSQL Trade-Off (Decision Required Before Provisioning)

| Option | Estimated Monthly Cost (Approx. USD) | Pros | Cons |
| :--- | :--- | :--- | :--- |
| **Option A: AWS RDS PostgreSQL (`db.t4g.micro` / `small`)** | ~$15–$35/mo + storage | Automated backups, PITR, OS patching, easy scale-up | Higher fixed monthly baseline |
| **Option B: Self-Hosted PostgreSQL 17 on EC2 EBS + Encrypted S3 Backups** | Included in EC2 + ~$2–$5/mo EBS/S3 | Lowest Phase 1 cost | Manual OS/DB patching, must verify backup/WAL scripts rigorously |

## 2. Phase 1 Lean AWS Baseline Estimate (Informational — Verify Current Pricing Before Provisioning)
- **Compute**: 1x EC2 `t4g.medium` (2 vCPU, 4 GB RAM, ARM64) running Docker (`api`, `worker`, `shop-web`, `super-admin`, `nginx`): ~$25–$30/mo (lower with Savings Plan).
- **Database**: RDS `db.t4g.micro` (~$15–$20/mo) OR co-located/dedicated EBS Postgres (~$5/mo).
- **Private S3 + Backups**: ~$1–$5/mo initial usage.
- **SSM Parameter Store**: Standard parameters free; **startup-only loading** avoids KMS per-request charges.
- **SES & CloudWatch**: ~$1–$5/mo with 14–30 day log retention caps.

## 3. Cost Guardrails
- Set AWS Budgets alerts at \$25, \$50, and \$100/month before provisioning.
- Enforce per-tenant storage and monthly WhatsApp usage limits.
- Never fetch SSM `SecureString` per HTTP request.
- Enforce S3 lifecycle cleanup for orphaned uploads.
