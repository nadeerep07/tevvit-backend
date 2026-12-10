-- Tevvit PostgreSQL Local Initialization Script
-- Enforces least-privilege defaults and creates the global platform schema.

REVOKE CREATE ON SCHEMA public FROM PUBLIC;

CREATE SCHEMA IF NOT EXISTS platform;

DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'tevvit_app') THEN
        CREATE ROLE tevvit_app LOGIN PASSWORD 'change_me_local_dev_only';
    END IF;
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'tevvit_worker') THEN
        CREATE ROLE tevvit_worker LOGIN PASSWORD 'change_me_local_worker_only';
    END IF;
END
$$;

GRANT USAGE ON SCHEMA platform TO tevvit_app, tevvit_worker;
ALTER DEFAULT PRIVILEGES IN SCHEMA platform GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO tevvit_app, tevvit_worker;
