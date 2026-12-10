# ADR-0011: Cost-Conscious AWS Infrastructure Direction

- **Decision ID**: ADR-0011
- **Date**: 2026-12-10
- **Status**: **Proposed** *(Pending founder approval of AWS region and RDS vs. self-hosted PostgreSQL cost trade-off)*

## Context
Tevvit is launching commercially with its first UAE customer and requires production-grade reliability, private object storage, automated backups, and strict cost discipline.

## Options Considered
1. **AWS EC2 (ARM64 Graviton) + Docker + Nginx + Private S3 + SSM + SES + PostgreSQL (RDS vs. dedicated EBS)**
2. AWS ECS Fargate / EKS Kubernetes cluster
3. Multi-cloud PaaS (Vercel + Render + Managed Postgres)

## Selected Decision
Use **AWS** as the primary cloud provider with a lean Docker-on-EC2 + Private S3 + SSM Parameter Store + SES footprint, evaluating **RDS PostgreSQL** vs **self-hosted PostgreSQL with automated encrypted S3 backups** prior to provisioning.

## Justification
- Predictable, low baseline monthly cost while maintaining full AWS IAM, VPC, private S3, and UAE region (`me-central-1`) options.

## Consequences
- No paid AWS resources or DNS records may be created until founder approves the cost estimate and region.

## Risks
- Self-hosted PostgreSQL increases DBA/backup maintenance burden compared to RDS; documented in [`COST_CONTROL.md`](../operations/COST_CONTROL.md).

## Follow-Up Requirements
- Founder sign-off on region (`me-central-1` candidate) and managed vs. self-hosted PostgreSQL before staging/production provisioning.
