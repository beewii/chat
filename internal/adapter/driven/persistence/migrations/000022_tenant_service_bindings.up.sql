-- Service bindings replace the single tenant gateway: the control plane
-- writes, per tenant and provider application, the endpoint chat calls and
-- the audience the provider's tokens carry. A binding never holds a
-- credential. Provisioned gateways are never discarded: the migration owner is
-- NOBYPASSRLS, so it sees every tenant's rows to prove none would be lost.
ALTER TABLE tenant_gateways NO FORCE ROW LEVEL SECURITY;
DO $$ BEGIN IF EXISTS(SELECT 1 FROM tenant_gateways) THEN RAISE EXCEPTION 'tenant gateways exist; migration 000022 replaces them with service bindings: remove them, then let the control plane write the bindings'; END IF; END $$;
DROP TABLE tenant_gateways;

CREATE TABLE tenant_service_bindings (
    tenant_id   uuid NOT NULL REFERENCES tenants (id),
    service_id  text NOT NULL CHECK (service_id ~ '^[a-z][a-z0-9]{0,15}$'),
    endpoint    text NOT NULL CHECK (octet_length(endpoint) BETWEEN 1 AND 2048),
    audience    text NOT NULL CHECK (octet_length(audience) BETWEEN 1 AND 255),
    disabled_at timestamptz,
    updated_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, service_id)
);
ALTER TABLE tenant_service_bindings ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_service_bindings FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_service_bindings_tenant_policy ON tenant_service_bindings
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
REVOKE ALL ON tenant_service_bindings FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE ON tenant_service_bindings TO chat_provisioner;
GRANT SELECT ON tenant_service_bindings TO chat_app;

-- The tenant purge removes its bindings.
CREATE OR REPLACE FUNCTION purge_product_resources(kind text, scope uuid, target uuid) RETURNS void
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
    IF kind = 'tenant' THEN
        DELETE FROM public.tenant_service_bindings WHERE tenant_id = scope;
    END IF;
END $$;
REVOKE ALL ON FUNCTION purge_product_resources(text,uuid,uuid) FROM PUBLIC;

-- In delegated mode the handoff, then the session, keep the access token the
-- provider issued for the gateway's audience, no longer the ID token. Stored
-- ID tokens are discarded: their sessions keep working, but reaching the
-- gateway needs a new sign-in.
ALTER TABLE session_handoffs RENAME COLUMN id_token TO gateway_token;
ALTER TABLE session_handoffs RENAME COLUMN id_token_expires_at TO gateway_token_expires_at;
ALTER TABLE session_handoffs RENAME CONSTRAINT session_handoffs_id_token_expiry TO session_handoffs_gateway_token_expiry;
ALTER TABLE sessions RENAME COLUMN id_token TO gateway_token;
ALTER TABLE sessions RENAME COLUMN id_token_expires_at TO gateway_token_expires_at;
ALTER TABLE sessions RENAME CONSTRAINT sessions_id_token_expiry TO sessions_gateway_token_expiry;
UPDATE session_handoffs SET gateway_token = NULL, gateway_token_expires_at = NULL WHERE gateway_token IS NOT NULL;
UPDATE sessions SET gateway_token = NULL, gateway_token_expires_at = NULL WHERE gateway_token IS NOT NULL;
