# Infrastructure & Deployment Architecture

> **Authorization Gate**: No paid AWS resources, live DNS changes, or production deployments may be executed without explicit founder approval.

## 1. Domain & Internal Port Architecture (4 Production Domains)

| Domain | Target Container | Internal Port | Repository | Branding |
| :--- | :--- | :---: | :--- | :--- |
| `app.tevvit.com` | `shop-web` (Next.js PWA) | `3000` | `tevvit-web` | Tevvit pre-auth -> Dynamic Tenant |
| `owner.tevvit.com` | `owner-admin` (Next.js) | `3001` | `tevvit-web` | Tevvit pre-auth -> Dynamic Tenant |
| `admin.tevvit.com` | `super-admin` (Next.js) | `3002` | `tevvit-web` | Permanent Tevvit Branding |
| `api.tevvit.com` | `api` (Go REST API) | `8080` | `tevvit-backend` | N/A (Backend) |
| *(internal only)* | `worker` (Go River Worker) | — | `tevvit-backend` | N/A |
| `tevvit.com` | Company marketing site | — | Separate | Tevvit |

- PostgreSQL and internal application ports (`3000`, `3001`, `3002`, `8080`) remain strictly on private networking behind Nginx + TLS.
- Flutter mobile apps (`tevvit-mobile`) connect to `api.tevvit.com` and distribute via Google Play & Apple App Store (never deployed to EC2).

## 2. Production Orchestration
Authoritative production compose and Nginx templates live in `tevvit-backend/infrastructure/deploy/` and `tevvit-backend/infrastructure/nginx/`. Images are built independently in each repo's CI and pulled from GHCR or AWS ECR.

## 3. Cost-Conscious AWS Footprint (Pending Founder Evaluation — ADR-0011)
- **Region Candidate**: `me-central-1` (UAE).
- **Compute**: Sized EC2 ARM64 Graviton (`t4g.medium`) running Nginx + containers.
- **Database**: Evaluate AWS RDS PostgreSQL vs. self-hosted PostgreSQL 17 with encrypted S3 backups.
- **Storage & Secrets**: Private AWS S3 (`organizations/{org_uuid}/...`), AWS SSM Parameter Store loaded once at startup, AWS SES, Meta WhatsApp Cloud API, Firebase Messaging/Crashlytics.
