-- The migration owner is NOBYPASSRLS; let it see every tenant's rows while
-- proving that no held message would be silently discarded.
ALTER TABLE chat_messages NO FORCE ROW LEVEL SECURITY;
DO $$ BEGIN IF EXISTS(SELECT 1 FROM chat_messages WHERE status = 'review') THEN RAISE EXCEPTION 'held chat messages exist; migration 000023 cannot be rolled back until they are sent or withdrawn'; END IF; END $$;
ALTER TABLE chat_messages FORCE ROW LEVEL SECURITY;

REVOKE UPDATE (preview) ON chat_attachments FROM chat_app;
ALTER TABLE chat_attachments DROP CONSTRAINT chat_attachments_preview_check;
ALTER TABLE chat_attachments DROP COLUMN preview;

DROP INDEX chat_messages_one_in_flight_idx;
CREATE UNIQUE INDEX chat_messages_one_pending_idx
    ON chat_messages (tenant_id, conversation_id) WHERE status = 'pending';
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_replacements_check;
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_preview_check;
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_state_check;
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_state_check CHECK (
    (status = 'complete' AND failure IS NULL AND octet_length(content) BETWEEN 1 AND 1048576)
    OR (status = 'failed' AND role = 'assistant' AND failure IS NOT NULL AND octet_length(content) <= 1048576)
    OR (status = 'stopped' AND role = 'assistant' AND failure IS NULL AND octet_length(content) <= 1048576)
    OR (status = 'pending' AND role = 'assistant' AND failure IS NULL AND content = '')
);
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_status_check;
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_status_check
    CHECK (status IN ('pending', 'complete', 'failed', 'stopped'));
ALTER TABLE chat_messages DROP COLUMN replacements;
ALTER TABLE chat_messages DROP COLUMN preview;
