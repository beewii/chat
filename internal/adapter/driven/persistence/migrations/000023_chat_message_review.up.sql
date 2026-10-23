-- Pseudonymization preview: a member message whose text or documents hold
-- values the gateway would replace is held for review (status review) until
-- the member sends it, or withdraws it to edit it. A held message keeps the
-- pseudonymized text the preview shows (preview), and its documents theirs;
-- both go once it is sent. The replacements stay with the message: they count
-- the values the preview found and hold their original values, personal data
-- deleted with the message. The gateway always receives the texts as typed
-- and read. One message at a time is in flight per conversation: held or
-- awaiting its reply.
ALTER TABLE chat_messages ADD COLUMN preview text;
ALTER TABLE chat_messages ADD COLUMN replacements jsonb;
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_status_check;
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_status_check
    CHECK (status IN ('review', 'pending', 'complete', 'failed', 'stopped'));
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_state_check;
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_state_check CHECK (
    (status = 'complete' AND failure IS NULL AND octet_length(content) BETWEEN 1 AND 1048576)
    OR (status = 'failed' AND role = 'assistant' AND failure IS NOT NULL AND octet_length(content) <= 1048576)
    OR (status = 'stopped' AND role = 'assistant' AND failure IS NULL AND octet_length(content) <= 1048576)
    OR (status = 'pending' AND role = 'assistant' AND failure IS NULL AND content = '')
    OR (status = 'review' AND role = 'user' AND failure IS NULL AND octet_length(content) BETWEEN 1 AND 1048576
        AND replacements IS NOT NULL)
);
-- A pseudonym is longer than most values it replaces.
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_preview_check
    CHECK (preview IS NULL OR (status = 'review' AND role = 'user' AND octet_length(preview) BETWEEN 1 AND 2097152));
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_replacements_check
    CHECK (replacements IS NULL OR (role = 'user' AND jsonb_typeof(replacements) = 'array'));
DROP INDEX chat_messages_one_pending_idx;
CREATE UNIQUE INDEX chat_messages_one_in_flight_idx
    ON chat_messages (tenant_id, conversation_id) WHERE status IN ('review', 'pending');

ALTER TABLE chat_attachments ADD COLUMN preview text;
ALTER TABLE chat_attachments ADD CONSTRAINT chat_attachments_preview_check
    CHECK (preview IS NULL OR octet_length(preview) BETWEEN 1 AND 2097152);
-- Sending a held message drops the previews of its documents.
GRANT UPDATE (preview) ON chat_attachments TO chat_app;
