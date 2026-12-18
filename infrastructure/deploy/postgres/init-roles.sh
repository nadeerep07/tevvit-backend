#!/bin/sh
# Runs once, when the data volume is first created. Creates the non-superuser database owner
# used by the API, worker and migrations, plus the NOLOGIN roles that tenant provisioning grants
# schema privileges to. The password comes from POSTGRES_PASSWORD (SSM /tevvit/prod/POSTGRES_PASSWORD).
set -eu
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname postgres \
  --set=pw="$POSTGRES_PASSWORD" <<'SQL'
CREATE ROLE tevvit LOGIN PASSWORD :'pw';
CREATE DATABASE tevvit OWNER tevvit;
CREATE ROLE tevvit_app NOLOGIN;
CREATE ROLE tevvit_worker NOLOGIN;
SQL
