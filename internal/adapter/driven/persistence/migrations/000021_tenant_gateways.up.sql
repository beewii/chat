-- The gateway a tenant's chat calls on behalf of its members, written by the
-- control plane through the gateway provisioning resource. One gateway per
-- tenant; the credential is the signed-in member's ID token, never stored
-- here.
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

-- The tenant purge removes its gateway; conversations already go with their
-- memberships.
CREATE OR REPLACE FUNCTION purge_product_resources(kind text, scope uuid, target uuid) RETURNS void
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
    IF kind = 'tenant' THEN
        DELETE FROM public.tenant_gateways WHERE tenant_id = scope;
    END IF;
END $$;
REVOKE ALL ON FUNCTION purge_product_resources(text,uuid,uuid) FROM PUBLIC;

-- In id_token mode the handoff, then the session, keep the member's raw ID
-- token so that chat presents it to the gateway. It is never logged or
-- rendered, and the session ends no later than the token.
ALTER TABLE session_handoffs
    ADD COLUMN id_token text CHECK (octet_length(id_token) BETWEEN 1 AND 16384),
    ADD COLUMN id_token_expires_at timestamptz,
    ADD CONSTRAINT session_handoffs_id_token_expiry CHECK ((id_token IS NULL) = (id_token_expires_at IS NULL));
ALTER TABLE sessions
    ADD COLUMN id_token text CHECK (octet_length(id_token) BETWEEN 1 AND 16384),
    ADD COLUMN id_token_expires_at timestamptz,
    ADD CONSTRAINT sessions_id_token_expiry CHECK ((id_token IS NULL) = (id_token_expires_at IS NULL));
