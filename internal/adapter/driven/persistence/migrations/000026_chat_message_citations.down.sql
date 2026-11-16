-- Rolling back discards every stored reference and reads the RAG failures as
-- the gateway's unavailability. The migration owner is NOBYPASSRLS: let it
-- see every tenant's messages while it rewrites them.
ALTER TABLE chat_messages NO FORCE ROW LEVEL SECURITY;
UPDATE chat_messages SET failure = 'unavailable' WHERE failure IN ('rag_unavailable', 'collection_unreadable');
ALTER TABLE chat_messages FORCE ROW LEVEL SECURITY;
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_failure_check;
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_failure_check
    CHECK (failure IN ('unavailable', 'rejected', 'rate_limited', 'model_unavailable', 'context_too_long'));

DROP TABLE chat_message_citations;
