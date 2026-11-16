-- A reply of a conversation linked to a RAG collection keeps the references
-- of the passages it cites: their number, document name and path, source and
-- collection names, never their text. References go with their reply:
-- regenerating it, deleting the conversation, the membership or any purge
-- removes them by cascade.
CREATE TABLE chat_message_citations (
    tenant_id       uuid NOT NULL,
    message_id      bigint NOT NULL,
    number          smallint NOT NULL CHECK (number BETWEEN 1 AND 999),
    document_name   text NOT NULL CHECK (octet_length(document_name) <= 400),
    document_path   text NOT NULL CHECK (octet_length(document_path) <= 2048),
    source_name     text NOT NULL CHECK (octet_length(source_name) <= 400),
    collection_name text NOT NULL CHECK (octet_length(collection_name) <= 400),
    PRIMARY KEY (tenant_id, message_id, number),
    FOREIGN KEY (tenant_id, message_id) REFERENCES chat_messages (tenant_id, id) ON DELETE CASCADE
);

ALTER TABLE chat_message_citations ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat_message_citations FORCE ROW LEVEL SECURITY;
CREATE POLICY chat_message_citations_tenant_policy ON chat_message_citations
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

REVOKE ALL ON chat_message_citations FROM PUBLIC;
GRANT SELECT, INSERT ON chat_message_citations TO chat_app;

-- A reply of such a conversation fails before the gateway is asked when RAG
-- cannot answer or the collection is no longer readable.
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_failure_check;
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_failure_check
    CHECK (failure IN ('unavailable', 'rejected', 'rate_limited', 'model_unavailable', 'context_too_long', 'rag_unavailable', 'collection_unreadable'));
