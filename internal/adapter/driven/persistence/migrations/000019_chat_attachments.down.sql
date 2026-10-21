-- The migration owner is NOBYPASSRLS; let it see every tenant's rows while
-- proving that no document would be silently discarded.
ALTER TABLE chat_attachments NO FORCE ROW LEVEL SECURITY;
DO $$ BEGIN IF EXISTS(SELECT 1 FROM chat_attachments) THEN RAISE EXCEPTION 'chat attachments exist; migration 000019 cannot be rolled back without a forward fix'; END IF; END $$;
DROP TABLE chat_attachments;
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_tenant_id_id_key;
