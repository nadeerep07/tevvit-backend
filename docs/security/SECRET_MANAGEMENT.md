# Secret Management Policy

1. **Zero Secrets in Git**: Only `.env.example` with obvious placeholders may be committed. Git secret scanning runs on every push/PR.
2. **Startup-Loaded Cloud Configuration**: In staging/production, AWS SSM Parameter Store (`SecureString`) values are fetched **once at process startup** (via IAM instance role — no static AWS access keys). Never query SSM/KMS inside HTTP handlers or per-job loops.
3. **Per-Tenant Integration Credentials**: Tenant WhatsApp Cloud API access tokens and app secrets are encrypted at rest in `platform.whatsapp_integrations` using authenticated AES-256-GCM keyed by `CREDENTIALS_ENCRYPTION_KEY` (rotated via versioned key IDs).
4. **Credential Rotation Procedure**:
   - JWT signing keys: Support `kid` (Key ID) dual-validation window (`old` + `new` key active for `>= JWT_ACCESS_TTL` = 15m) before retiring old key.
   - Database passwords: Dual-role or scheduled maintenance rotation via SSM + service restart.
   - Tenant WhatsApp tokens: Super Admin / Owner updates token -> immediately re-encrypted and cached entries invalidated.
5. **Local Development Isolation**: Production credentials and real customer data must **never** be used on developer laptops or CI runners.
