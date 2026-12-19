#!/usr/bin/env bash
# Writes the runtime env files for the Tevvit stack into /run/tevvit (tmpfs, root-only) from
# SSM Parameter Store /tevvit/prod/*. Run by tevvit.service before `docker compose up`.
# Values are never printed. Optional parameters (WhatsApp, SMTP) are included when present.
set -euo pipefail
umask 077
OUT=/run/tevvit
REGION=ap-south-1
mkdir -p "$OUT"
chmod 700 "$OUT"

# Piped through cat: the snap-packaged AWS CLI writes nothing when stdout is redirected to a file.
aws ssm get-parameters-by-path --region "$REGION" --path /tevvit/prod --recursive \
  --with-decryption --output json | cat > "$OUT/.params.json"
[ -s "$OUT/.params.json" ] || { echo "could not read SSM parameters" >&2; exit 1; }
trap 'rm -f "$OUT/.params.json"' EXIT

python3 - "$OUT" <<'PY'
import json, os, sys
out = sys.argv[1]
params = {p["Name"].rsplit("/", 1)[1]: p["Value"] for p in json.load(open(os.path.join(out, ".params.json")))["Parameters"]}

def need(name):
    v = params.get(name, "").strip()
    if not v:
        sys.exit(f"missing required SSM parameter /tevvit/prod/{name}")
    return v

def opt(name):
    return params.get(name, "").strip()

for v in params.values():
    if "\n" in v:
        sys.exit("SSM parameter values must be single-line")

pg = need("POSTGRES_PASSWORD")
backend = {
    "APP_ENV": "production",
    "DATABASE_URL": f"postgres://tevvit:{pg}@postgres:5432/tevvit?sslmode=disable",
    "JWT_SECRET": need("JWT_SECRET"),
    "APPROVAL_NONCE_SECRET": need("APPROVAL_NONCE_SECRET"),
    "MFA_ENCRYPTION_KEY": need("MFA_ENCRYPTION_KEY"),
    "COOKIE_SECURE": "true",
    "CORS_ALLOWED_ORIGINS": "https://web.tevvit.com,https://business.tevvit.com,https://hq.tevvit.com",
    "TRUSTED_PROXIES": "172.16.0.0/12",
    "APP_PUBLIC_WEB_URL": "https://web.tevvit.com",
    "TRACKING_BASE_URL": "https://web.tevvit.com/t/",
    "STORAGE_PROVIDER": "cloudinary",
    "CLOUDINARY_CLOUD_NAME": need("CLOUDINARY_CLOUD_NAME"),
    "CLOUDINARY_API_KEY": need("CLOUDINARY_API_KEY"),
    "CLOUDINARY_API_SECRET": need("CLOUDINARY_API_SECRET"),
    "CLOUDINARY_UPLOAD_PRESET": opt("CLOUDINARY_UPLOAD_PRESET"),
    "WHATSAPP_PROVIDER": "meta",
    "WHATSAPP_ACCESS_TOKEN": opt("WHATSAPP_ACCESS_TOKEN"),
    "WHATSAPP_PHONE_NUMBER_ID": opt("WHATSAPP_PHONE_NUMBER_ID"),
    "WHATSAPP_APP_SECRET": opt("WHATSAPP_APP_SECRET"),
    "WHATSAPP_WEBHOOK_VERIFY_TOKEN": need("WHATSAPP_WEBHOOK_VERIFY_TOKEN"),
    "WEB_PUSH_PRIVATE_KEY": opt("WEB_PUSH_PRIVATE_KEY"),
}
if opt("SMTP_HOST"):
    backend.update({
        "EMAIL_PROVIDER": "smtp",
        "SMTP_HOST": opt("SMTP_HOST"),
        "SMTP_PORT": opt("SMTP_PORT") or "587",
        "SMTP_FROM": opt("SMTP_FROM") or "noreply@tevvit.com",
        "SMTP_USERNAME": opt("SMTP_USERNAME"),
        "SMTP_PASSWORD": opt("SMTP_PASSWORD"),
    })
else:
    backend["EMAIL_PROVIDER"] = "none"

def write(name, values):
    path = os.path.join(out, name)
    with open(path + ".tmp", "w") as f:
        for k, v in values.items():
            f.write(f"{k}={v}\n")
    os.replace(path + ".tmp", path)

write("backend.env", backend)
write("postgres.env", {"POSTGRES_USER": "postgres", "POSTGRES_PASSWORD": pg, "POSTGRES_DB": "postgres"})
write("web.env", {"NODE_ENV": "production", "HOSTNAME": "0.0.0.0", "NEXT_TELEMETRY_DISABLED": "1"})
print("wrote backend.env, postgres.env, web.env (values not shown); email:", backend["EMAIL_PROVIDER"],
      "whatsapp outbound:", "configured" if backend["WHATSAPP_ACCESS_TOKEN"] else "not configured",
      "phone alerts:", "configured" if backend["WEB_PUSH_PRIVATE_KEY"] else "not configured")
PY
