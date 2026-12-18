# Deployment Guide (AWS EC2 Multi-Repository Container Architecture)

> **Authorization Gate**: Do not provision paid AWS resources, modify live DNS, push production container images, or deploy to production without explicit founder approval.

## 1. Authoritative Production Orchestration

The single authoritative production orchestration lives in [`tevvit-backend/infrastructure/deploy/docker-compose.prod.yml`](../../infrastructure/deploy/docker-compose.prod.yml) alongside [`tevvit-backend/infrastructure/nginx/tevvit.conf`](../../infrastructure/nginx/tevvit.conf).

| Domain | Service | Internal Port | Source Repository | Container Image |
| :--- | :--- | :---: | :--- | :--- |
| `api.tevvit.com` | Go REST API | `8080` | `tevvit-backend` | `${REGISTRY}/tevvit-backend:<tag>` |
| *(internal)* | Go Background Worker | — | `tevvit-backend` | `${REGISTRY}/tevvit-backend:<tag>` |
| `web.tevvit.com` | Shop Web / PWA | `3000` | `tevvit-web` | `${REGISTRY}/tevvit-shop-web:<tag>` |
| `business.tevvit.com` | Shop Owner Admin | `3001` | `tevvit-web` | `${REGISTRY}/tevvit-owner-admin:<tag>` |
| `hq.tevvit.com` | Tevvit Super Admin | `3002` | `tevvit-web` | `${REGISTRY}/tevvit-super-admin:<tag>` |

- **Container Registry**: GitHub Container Registry (`ghcr.io/tevvit`) or AWS ECR (final provider pending founder decision).
- **Zero Source Cloning on EC2**: Production EC2 pulls only immutable, versioned container images and environment files (populated from AWS SSM at startup).
- **Independent Service Rollout**: Deploying `shop-web` updates only `tevvit-shop-web` (`docker compose up -d --no-deps shop-web`), without restarting `api`, `worker`, `owner-admin`, or `super-admin`.
- **Native Mobile (`tevvit-mobile`)**: Distributed strictly via Google Play and Apple App Store — **never** deployed to EC2.

## 2. Backend & Migration Release Sequence
1. Verify fresh PostgreSQL backup.
2. Pull new `tevvit-backend:<tag>` image and run expand-safe migrations via `migrate` entrypoint.
3. Roll out `api` and `worker`; verify `GET /healthz` and `GET /readyz` return `200 OK`.
4. Roll back by re-pinning the previous immutable image tag (never run destructive down migrations).

## 3. First Production Deployment

1. Create DNS `A` records for `api`, `web`, `business` and `hq` pointing to the server's static IP.
2. On the server, issue one certificate covering all four names before starting Nginx (port 80 must be free):
   `certbot certonly --standalone --cert-name tevvit -d api.tevvit.com -d web.tevvit.com -d business.tevvit.com -d hq.tevvit.com`
   For renewals, switch to `--webroot -w /var/www/certbot` and reload Nginx afterwards.
3. Copy `infrastructure/deploy/env/backend.env.example` to `env/backend.env` and fill it in. Create `env/shop-web.env`, `env/owner-admin.env` and `env/super-admin.env` (they may be empty).
4. Run `docker compose -f docker-compose.prod.yml run --rm migrate`, then `docker compose -f docker-compose.prod.yml up -d`.

Build the images for the server's CPU architecture (`--platform linux/arm64` for Graviton). `NEXT_PUBLIC_API_BASE_URL` is fixed when a web image is built: pass it with `--build-arg` for any environment other than production.

## 4. Connect the Meta Webhook

Do this once `https://api.tevvit.com/healthz` returns `200` over HTTPS.

1. Set `WHATSAPP_APP_SECRET` (Meta App Dashboard > App settings > Basic) and `WHATSAPP_WEBHOOK_VERIFY_TOKEN` (a random value you generate) in `env/backend.env`, then recreate `api`.
2. In Meta > WhatsApp > Configuration, enter callback URL `https://api.tevvit.com/api/v1/webhooks/whatsapp` and the same verify token. Leave the client certificate off. Select **Verify and save**.
3. Subscribe to the `messages` webhook field. It carries both delivery statuses and button replies.
4. Publish the Meta app. Until then Meta delivers only dashboard test events.

A `403` during verification means the tokens differ. A `503` means the API is missing its webhook settings.
