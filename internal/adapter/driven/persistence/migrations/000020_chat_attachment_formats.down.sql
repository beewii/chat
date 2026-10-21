-- The migration owner is NOBYPASSRLS; let it see every tenant's rows while
-- proving that no document would be silently discarded.
ALTER TABLE chat_attachments NO FORCE ROW LEVEL SECURITY;
DO $$ BEGIN IF EXISTS(SELECT 1 FROM chat_attachments WHERE format IN ('docx', 'odt', 'pdf')) THEN RAISE EXCEPTION 'office chat attachments exist; migration 000020 cannot be rolled back without a forward fix'; END IF; END $$;
ALTER TABLE chat_attachments FORCE ROW LEVEL SECURITY;
ALTER TABLE chat_attachments DROP CONSTRAINT chat_attachments_format_check;
ALTER TABLE chat_attachments ADD CONSTRAINT chat_attachments_format_check
    CHECK (format IN ('txt', 'markdown', 'csv'));
