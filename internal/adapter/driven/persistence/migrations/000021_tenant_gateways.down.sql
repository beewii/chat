-- Provisioned gateways are never discarded: the migration owner is
-- NOBYPASSRLS, so it sees every tenant's rows to prove none would be lost.
-- Stored ID tokens are: their sessions keep working, but id_token mode needs
-- a new sign-in.
ALTER TABLE tenant_gateways NO FORCE ROW LEVEL SECURITY;
DO $$ BEGIN IF EXISTS(SELECT 1 FROM tenant_gateways) THEN RAISE EXCEPTION 'tenant gateways exist; migration 000021 cannot be rolled back without a forward fix'; END IF; END $$;

ALTER TABLE sessions DROP CONSTRAINT sessions_id_token_expiry, DROP COLUMN id_token_expires_at, DROP COLUMN id_token;
ALTER TABLE session_handoffs DROP CONSTRAINT session_handoffs_id_token_expiry, DROP COLUMN id_token_expires_at, DROP COLUMN id_token;

CREATE OR REPLACE FUNCTION purge_product_resources(kind text, scope uuid, target uuid) RETURNS void
LANGUAGE plpgsql SET search_path=pg_catalog AS $$ BEGIN RETURN; END $$;
REVOKE ALL ON FUNCTION purge_product_resources(text,uuid,uuid) FROM PUBLIC;
DROP TABLE tenant_gateways;
