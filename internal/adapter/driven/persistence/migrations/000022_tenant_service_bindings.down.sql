-- Provisioned bindings are never discarded: the migration owner is
-- NOBYPASSRLS, so it sees every tenant's rows to prove none would be lost.
-- Stored access tokens are: their sessions keep working, but id_token mode
-- needs a new sign-in.
ALTER TABLE tenant_service_bindings NO FORCE ROW LEVEL SECURITY;
DO $$ BEGIN IF EXISTS(SELECT 1 FROM tenant_service_bindings) THEN RAISE EXCEPTION 'tenant service bindings exist; migration 000022 cannot be rolled back without a forward fix'; END IF; END $$;

UPDATE sessions SET gateway_token = NULL, gateway_token_expires_at = NULL WHERE gateway_token IS NOT NULL;
UPDATE session_handoffs SET gateway_token = NULL, gateway_token_expires_at = NULL WHERE gateway_token IS NOT NULL;
ALTER TABLE sessions RENAME CONSTRAINT sessions_gateway_token_expiry TO sessions_id_token_expiry;
ALTER TABLE sessions RENAME COLUMN gateway_token_expires_at TO id_token_expires_at;
ALTER TABLE sessions RENAME COLUMN gateway_token TO id_token;
ALTER TABLE session_handoffs RENAME CONSTRAINT session_handoffs_gateway_token_expiry TO session_handoffs_id_token_expiry;
ALTER TABLE session_handoffs RENAME COLUMN gateway_token_expires_at TO id_token_expires_at;
ALTER TABLE session_handoffs RENAME COLUMN gateway_token TO id_token;

CREATE TABLE tenant_gateways (
    tenant_id   uuid PRIMARY KEY REFERENCES tenants (id),
    gateway_id  text NOT NULL CHECK (gateway_id ~ '^[a-z][a-z0-9]{0,15}$'),
    base_url    text NOT NULL CHECK (char_length(base_url) BETWEEN 1 AND 2048),
    tenant_host text NOT NULL CHECK (char_length(tenant_host) BETWEEN 1 AND 253),
    auth        text NOT NULL CHECK (auth = 'id_token'),
    disabled_at timestamptz,
    updated_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);
ALTER TABLE tenant_gateways ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_gateways FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_gateways_tenant_policy ON tenant_gateways
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
REVOKE ALL ON tenant_gateways FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE ON tenant_gateways TO chat_provisioner;
GRANT SELECT ON tenant_gateways TO chat_app;

CREATE OR REPLACE FUNCTION purge_product_resources(kind text, scope uuid, target uuid) RETURNS void
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
    IF kind = 'tenant' THEN
        DELETE FROM public.tenant_gateways WHERE tenant_id = scope;
    END IF;
END $$;
REVOKE ALL ON FUNCTION purge_product_resources(text,uuid,uuid) FROM PUBLIC;
DROP TABLE tenant_service_bindings;
