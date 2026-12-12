#!/usr/bin/env bash
set -euo pipefail

# Local-only QA test organization cleanup helper.
# Removes ONLY automated Playwright QA organizations (`phaseb-%`, `b2-qa-%`) from
# the local Docker `tevvit-postgres` (`tevvit_dev`) database while preserving all
# founder-created organizations (such as `nidtech`) and operational records.

if ! command -v docker >/dev/null 2>&1; then
  echo "ERROR: docker is required." >&2
  exit 1
fi

CONTAINER="${TEVVIT_PG_CONTAINER:-tevvit-postgres}"
DB_NAME="${POSTGRES_DB:-tevvit_dev}"
DB_USER="${POSTGRES_ADMIN_USER:-tevvit_admin}"

if [ "${DB_NAME}" != "tevvit_dev" ]; then
  echo "Refusing to run QA cleanup against non-dev database '${DB_NAME}'." >&2
  exit 1
fi

echo "Cleaning disposable QA organizations (slug LIKE 'phaseb-%' OR slug LIKE 'b2-qa-%') in ${CONTAINER}/${DB_NAME}..."

docker exec -i "${CONTAINER}" psql -v ON_ERROR_STOP=1 -U "${DB_USER}" -d "${DB_NAME}" <<'SQL'
BEGIN;

CREATE TEMP TABLE _qa_orgs AS
SELECT id, slug, schema_name
FROM platform.organizations
WHERE (slug LIKE 'phaseb-%' OR slug LIKE 'b2-qa-%')
  AND slug <> 'nidtech';

DO $$
DECLARE
  rec RECORD;
BEGIN
  FOR rec IN SELECT schema_name FROM _qa_orgs LOOP
    IF rec.schema_name ~ '^tenant_[0-9a-f]+$' THEN
      EXECUTE format('DROP SCHEMA IF EXISTS %I CASCADE', rec.schema_name);
    END IF;
  END LOOP;
END $$;

DELETE FROM platform.sessions WHERE active_organization_id IN (SELECT id FROM _qa_orgs);
DELETE FROM platform.audit_logs WHERE target_organization_id IN (SELECT id FROM _qa_orgs);
DELETE FROM platform.tenant_provisioning_runs WHERE organization_id IN (SELECT id FROM _qa_orgs);
DELETE FROM platform.subscription_agreements WHERE organization_id IN (SELECT id FROM _qa_orgs);
DELETE FROM platform.organization_memberships WHERE organization_id IN (SELECT id FROM _qa_orgs);
DELETE FROM platform.organizations WHERE id IN (SELECT id FROM _qa_orgs);

-- Remove orphan QA users whose emails match disposable test domains and have no remaining memberships
DELETE FROM platform.users
WHERE (email LIKE '%@phaseb.test')
  AND id NOT IN (SELECT user_id FROM platform.organization_memberships)
  AND id NOT IN (SELECT user_id FROM platform.platform_admins);

COMMIT;

SELECT id, slug, business_name, status, schema_name FROM platform.organizations ORDER BY created_at;
SQL
