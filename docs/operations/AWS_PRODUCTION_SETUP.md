# AWS Production Setup (Implemented 2026-12-18)

This records what exists in AWS for Tevvit production, why, and how to operate it. No secret values are stored here.

## 1. Summary

| Item | Value |
| :--- | :--- |
| AWS account | `548545900127` (AWS India, Paid plan, USD 100 credit) |
| Region | Mumbai `ap-south-1` (UAE `me-central-1` still reported disrupted; see section 6) |
| Server | EC2 `t4g.small` (2 vCPU Arm, 2 GB RAM), Ubuntu 24.04, ID `i-0cdf310505801752e` |
| Public IP | `3.110.11.91` (Elastic IP `eipalloc-0791064b5eb229dbc`) |
| Monthly cost | About AED 59 including 18% GST; about AED 46 after a 1-year Compute Savings Plan |

## 2. What was created, step by step

### Step 1: Firewall (security group `sg-0e5f5a7950b399a28`, `tevvit-prod-web`)
- Inbound: TCP 80 and 443 from anywhere (IPv4 and IPv6). Nothing else.
- SSH (22) is **closed**. Administration uses AWS Systems Manager (step 6), which needs no open port and works from any network.

### Step 2: Backup storage (S3)
- `tevvit-prod-backups-548545900127-aps1` (Mumbai, primary) and `tevvit-prod-backups-548545900127-apse1` (Singapore, off-region copy).
- Both: public access blocked, encrypted (SSE-S3), HTTPS-only policy, versioning on, objects deleted after 35 days (old versions after 7).
- The backup script uploads to both buckets. S3 automatic replication was attempted but AWS rejected the role ("Invalid Role") on this new account, so it is not used.

### Step 3: Server permissions (IAM role and instance profile `tevvit-prod-server`)
The server gets temporary credentials from this role; no access key is stored on it. It can only:
- read Parameter Store values under `/tevvit/prod/*` (and decrypt them through SSM),
- read and write objects in the two backup buckets,
- connect to Systems Manager for remote administration.

Verified on the server: reading any other parameter returns `AccessDenied`.

### Step 4: Secrets (Parameter Store, SecureString, Standard tier, free)
Generated randomly and stored without being displayed:

| Name | Purpose |
| :--- | :--- |
| `/tevvit/prod/JWT_SECRET` | Signs login tokens |
| `/tevvit/prod/APPROVAL_NONCE_SECRET` | Signs customer approval links |
| `/tevvit/prod/POSTGRES_PASSWORD` | Database password |
| `/tevvit/prod/WHATSAPP_WEBHOOK_VERIFY_TOKEN` | Value to enter in Meta's "Verify token" field |

Still to be added by the founder in the AWS console (Systems Manager > Parameter Store > Create parameter, type SecureString):
`WHATSAPP_ACCESS_TOKEN`, `WHATSAPP_APP_SECRET`, `WHATSAPP_PHONE_NUMBER_ID`, `CLOUDINARY_CLOUD_NAME`, `CLOUDINARY_API_KEY`, `CLOUDINARY_API_SECRET`, `CLOUDINARY_UPLOAD_PRESET` (optional), `SMTP_HOST`, `SMTP_USERNAME`, `SMTP_PASSWORD`.

To see the generated verify token: open `/tevvit/prod/WHATSAPP_WEBHOOK_VERIFY_TOKEN` in the console and choose **Show decrypted value**.

### Step 5: Server (`i-0cdf310505801752e`)
- `t4g.small`, CPU credits in **standard** mode: the server slows down instead of billing extra if it runs hot for long.
- 20 GB gp3 disk, encrypted, kept if the server is deleted (`DeleteOnTermination=false`).
- Termination protection on; metadata service requires IMDSv2 with hop limit 1, so containers cannot read the server's credentials.
- First-boot setup installed: 2 GB swap (swappiness 10), Docker 29 with Compose, AWS CLI, PostgreSQL client; Docker logs capped at 3 x 10 MB per container.
- Elastic IP `3.110.11.91` attached.

### Step 6: Remote administration (Systems Manager)
Run a script on the server from your Mac (after `aws login`):

```
infrastructure/aws/ssm-run.sh path/to/script.sh
```

Interactive shell: install the Session Manager plugin (`brew install --cask session-manager-plugin`, needs your Mac password), then `aws ssm start-session --target i-0cdf310505801752e --region ap-south-1`.

### Step 7: Budget
- Budget `tevvit-monthly`: USD 16 per month (about AED 59), including tax, excluding credits, so it tracks real usage while credits pay.
- Email alerts to `aws.tevvit@gmail.com` at 80% and 100% of actual spend, and when the month's forecast passes 100%.

## 3. Deployed stack (2026-12-18)

| Address | Container | Notes |
| :--- | :--- | :--- |
| `api.tevvit.com` | `api` | Mobile app and Meta webhook |
| `web.tevvit.com` | `shop-web` | Tevvit Workspace; customer tracking at `/t/` |
| `business.tevvit.com` | `owner-admin` | Tevvit Business |
| `hq.tevvit.com` | `super-admin` | Tevvit HQ |

- Each web address also serves `/api/`, which Nginx forwards to the API. The apps are built with `NEXT_PUBLIC_API_BASE_URL=/api/v1`, so login and CSRF cookies belong to that app's own address. If the apps called `api.tevvit.com` directly, the CSRF cookie would be unreadable and every save would fail.
- Server layout:
  - `/opt/tevvit/deploy`: Compose file, scripts and systemd units.
  - `/opt/tevvit/nginx`: Nginx config.
  - Database in the Docker volume `tevvit_pgdata`.
- `tevvit.service` runs at boot. It loads secrets from Parameter Store into `/run/tevvit` (memory only, root-only), then starts the stack. After changing a parameter, run `systemctl reload tevvit`.
- Database: user `tevvit` owns database `tevvit` and is not a superuser. Roles `tevvit_app` and `tevvit_worker` receive tenant schema grants.
- Backups:
  - `tevvit-backup.timer` dumps the database every hour to both buckets (`db/YYYY/MM/DD/`).
  - `scripts/restore-test.sh` restores the latest dump into a scratch database and compares table counts. It passed on 2026-12-18.
- TLS: one Let's Encrypt certificate, `tevvit`, covers all four names. `tevvit-certbot.timer` renews it twice a day and reloads Nginx.
- Email is off (`EMAIL_PROVIDER=none`) until `SMTP_HOST`, `SMTP_USERNAME`, `SMTP_PASSWORD` (and optionally `SMTP_FROM`, `SMTP_PORT`) are added to Parameter Store.
- WhatsApp sending is off until `WHATSAPP_ACCESS_TOKEN`, `WHATSAPP_PHONE_NUMBER_ID` and `WHATSAPP_APP_SECRET` are added.

## 4. Releasing

- **From this Mac** (after `aws login`): run `infrastructure/aws/release.sh`. It:
  1. builds the four Arm images;
  2. uploads them and the config bundle to `s3://…-aps1/releases/<tag>/`;
  3. on the server, loads them, runs migrations and restarts the stack.
- **Roll back:** `infrastructure/aws/rollback.sh <tag>`. Database migrations are not reversed.
- **From GitHub** (`.github/workflows/deploy.yml`; **not active yet**): merging to `main` runs CI, waits for approval in the `production` environment, releases, then smoke-tests all four addresses. A manual run can roll back to a tag. To activate it:
  1. Run `infrastructure/aws/setup-github-deploy-role.sh` once. It creates the free OIDC role; no AWS keys go into GitHub.
  2. In GitHub, create the `production` environment with yourself as required reviewer.
  3. Add a repository secret `TEVVIT_WEB_READ_TOKEN`: a fine-grained token with read-only Contents access to `tevvit-web`.


> **If web hosts answer 502 right after a release:** Nginx is still pointing at the old containers. Since 2026-12-18 `remote-install.sh` restarts Nginx automatically; to do it by hand, run a script through `infrastructure/aws/ssm-run.sh` containing `cd /opt/tevvit/deploy && docker compose -p tevvit -f docker-compose.prod.yml restart nginx`.

## 5. Security measures

| Layer | Measure |
| :--- | :--- |
| Network | Only 80 and 443 are open. No SSH: administration goes through Systems Manager. Database and app containers are reachable only on the Docker network. |
| Nginx | Requests to the bare IP or unknown hostnames are dropped, and so are TLS handshakes without a known name. |
| Nginx | Scanner paths (`.env`, `.git`, `wp-*`, `*.php`, …) and scanner user agents are dropped (444). |
| Nginx | Per-IP limits: 20 req/s for pages, 10 req/s for the API, 10/min for login, forgot and reset password, 60/min for public tracking, 30–40 open connections. |
| Nginx | Slow-request timeouts and a 2 MB body limit. Server version hidden. `X-Forwarded-For` is overwritten, so client IPs cannot be spoofed. |
| Browser | HSTS, a CSP (self plus Cloudinary only), `frame-ancestors 'none'`, a Permissions-Policy (camera only), and `noindex` on every host. |
| App | Account lockout: 5 wrong passwords per email, or 20 per IP, within 15 minutes locks for 15 minutes. This sits on top of the existing per-IP and per-email rate limits. |
| App | Repair photos are private: signed `type=authenticated` URLs. Uploads are verified with Cloudinary's response signature. |
| Server | Ubuntu unattended security upgrades are on. IMDSv2 hop limit 1 blocks containers from the server's credentials. The server role can read only `/tevvit/prod/*`. |
| AWS alarms (SNS `tevvit-prod-alerts` → aws.tevvit@gmail.com) | `system-check-recover` moves the server to healthy hardware. `instance-check-reboot` reboots an unresponsive server. `cpu-credits-low` warns of sustained load or an attack. |

Not used because of cost: AWS WAF (about AED 20+ per month) and GuardDuty. Revisit when revenue allows.

## 6. Not done yet

1. Create the first HQ admin: `bootstrap-admin --first-admin` (in the backend image) runs only while no HQ admin exists.
2. Activate GitHub deploys (section 4).
3. Connect the Meta webhook (see `DEPLOYMENT.md` section 4).
4. Confirm the SNS email subscription sent to aws.tevvit@gmail.com.

## 7. Cost (Mumbai, December 2026, including 18% GST)

| Item | AED per month |
| :--- | ---: |
| `t4g.small` server | 35.4 |
| 20 GB disk | 7.9 |
| Public IP | 15.8 |
| Backups (S3, two regions) | ~1 |
| **Total** | **~59** |

Buy a 1-year **Compute Savings Plan** (not a reserved instance) after the free credit is nearly used. It applies in any region, so a later move to the UAE keeps the discount.

## 8. Recovery notes
- Server lost: launch a new `t4g.small` with role `tevvit-prod-server` and the same user data, move the Elastic IP, deploy, restore the latest backup.
- Mumbai lost: same steps in another region, restoring from the Singapore bucket, then update DNS.

## 9. Region decision
UAE (`me-central-1`) was rejected on 2026-12-18: AWS status feeds still showed a "Service disruption" for EC2, RDS and S3 dated 2026-09-15, only two zones offered `t4g.small`, and cost was about AED 89 per month. Re-evaluate when AWS reports full recovery or a customer requires UAE data residency.
