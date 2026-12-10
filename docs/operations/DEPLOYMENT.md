# Deployment Guide (AWS EC2 Multi-Repository Container Architecture)

> **Authorization Gate**: Do not provision paid AWS resources, modify live DNS, push production container images, or deploy to production without explicit founder approval.

## 1. Authoritative Production Orchestration

The single authoritative production orchestration lives in [`tevvit-backend/infrastructure/deploy/docker-compose.prod.yml`](../../infrastructure/deploy/docker-compose.prod.yml) alongside [`tevvit-backend/infrastructure/nginx/tevvit.conf.template`](../../infrastructure/nginx/tevvit.conf.template).

| Domain | Service | Internal Port | Source Repository | Container Image |
| :--- | :--- | :---: | :--- | :--- |
| `api.tevvit.com` | Go REST API | `8080` | `tevvit-backend` | `${REGISTRY}/tevvit-backend:<tag>` |
| *(internal)* | Go Background Worker | — | `tevvit-backend` | `${REGISTRY}/tevvit-backend:<tag>` |
| `app.tevvit.com` | Shop Web / PWA | `3000` | `tevvit-web` | `${REGISTRY}/tevvit-shop-web:<tag>` |
| `owner.tevvit.com` | Shop Owner Admin | `3001` | `tevvit-web` | `${REGISTRY}/tevvit-owner-admin:<tag>` |
| `admin.tevvit.com` | Tevvit Super Admin | `3002` | `tevvit-web` | `${REGISTRY}/tevvit-super-admin:<tag>` |

- **Container Registry**: GitHub Container Registry (`ghcr.io/tevvit`) or AWS ECR (final provider pending founder decision).
- **Zero Source Cloning on EC2**: Production EC2 pulls only immutable, versioned container images and environment files (populated from AWS SSM at startup).
- **Independent Service Rollout**: Deploying `shop-web` updates only `tevvit-shop-web` (`docker compose up -d --no-deps shop-web`), without restarting `api`, `worker`, `owner-admin`, or `super-admin`.
- **Native Mobile (`tevvit-mobile`)**: Distributed strictly via Google Play and Apple App Store — **never** deployed to EC2.

## 2. Backend & Migration Release Sequence
1. Verify fresh PostgreSQL backup.
2. Pull new `tevvit-backend:<tag>` image and run expand-safe migrations via `migrate` entrypoint.
3. Roll out `api` and `worker`; verify `GET /healthz` and `GET /readyz` return `200 OK`.
4. Roll back by re-pinning the previous immutable image tag (never run destructive down migrations).
