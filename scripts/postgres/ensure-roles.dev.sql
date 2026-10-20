-- DEVELOPMENT ONLY. This script sets well-known passwords that are published in
-- this repository, and it resets them on every run. Never run it against a
-- shared or production cluster: create runtime roles there yourself before
-- applying migrations 000004 and 000011. See the deployment section of README.md.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'chat_app') THEN
        CREATE ROLE chat_app LOGIN PASSWORD 'chat_app' NOBYPASSRLS;
    ELSE
        ALTER ROLE chat_app LOGIN PASSWORD 'chat_app' NOBYPASSRLS;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'chat_provisioner') THEN
        CREATE ROLE chat_provisioner LOGIN PASSWORD 'chat_provisioner' NOBYPASSRLS;
    ELSE
        ALTER ROLE chat_provisioner LOGIN PASSWORD 'chat_provisioner' NOBYPASSRLS;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'chat_webhook') THEN
        CREATE ROLE chat_webhook LOGIN PASSWORD 'chat_webhook' NOBYPASSRLS;
    ELSE
        ALTER ROLE chat_webhook LOGIN PASSWORD 'chat_webhook' NOBYPASSRLS;
    END IF;
    ALTER ROLE chat NOBYPASSRLS;
END $$;

SELECT format('GRANT CONNECT ON DATABASE %I TO chat_app, chat_provisioner, chat_webhook', current_database()) \gexec
GRANT USAGE ON SCHEMA public TO chat_app, chat_provisioner, chat_webhook;
