-- The HTTPS origins the replies of a tenant may load images from. The
-- application normalizes each to https://hostname; the check repeats the
-- shape so no other value can reach the Content Security Policy.
CREATE TABLE image_origins (
    tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    origin     text NOT NULL CHECK (origin ~ '^https://[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$' AND origin !~ '\.(0x[0-9a-f]*|[0-9]+)$' AND length(origin) <= 261),
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, origin),
    CONSTRAINT image_origins_creator_fkey
        FOREIGN KEY (tenant_id, created_by) REFERENCES users (tenant_id, id) ON DELETE SET NULL (created_by)
);

ALTER TABLE image_origins ENABLE ROW LEVEL SECURITY;
ALTER TABLE image_origins FORCE ROW LEVEL SECURITY;
CREATE POLICY image_origins_tenant_policy ON image_origins
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

REVOKE ALL ON image_origins FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON image_origins TO chat_app;

-- Pending deletion of the tenant freezes its image origins. Owner-run
-- lifecycle functions and the purge cascade bypass this guard.
CREATE FUNCTION protect_deleted_image_origins() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
DECLARE item record;
BEGIN
    IF TG_OP='DELETE' THEN item:=OLD; ELSE item:=NEW; END IF;
    IF current_user <> 'chat' THEN
        PERFORM public.require_live_resource('tenant',item.tenant_id,item.tenant_id);
    END IF;
    RETURN item;
END $$;
REVOKE ALL ON FUNCTION protect_deleted_image_origins() FROM PUBLIC;
CREATE TRIGGER protect_deleted_resource BEFORE INSERT OR UPDATE OR DELETE ON image_origins FOR EACH ROW EXECUTE FUNCTION protect_deleted_image_origins();
