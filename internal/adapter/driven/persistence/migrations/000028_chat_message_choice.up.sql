-- A member chooses the model and the RAG collection of each message: a
-- member message keeps the model and the collection it is addressed to,
-- the collection under the name RAG gave it then, and its reply is
-- generated with them. The conversation keeps the choice of its latest
-- member message, which the next one starts from. Member messages stored
-- before took their conversation's choice, which the first message fixed.
ALTER TABLE chat_messages
    ADD COLUMN model text,
    ADD COLUMN collection_id text,
    ADD COLUMN collection_name text;

-- The production migration owner is deliberately NOBYPASSRLS. Let the table
-- owner read every tenant's rows while this transaction backfills them, then
-- restore the boundary.
ALTER TABLE chat_conversations NO FORCE ROW LEVEL SECURITY;
ALTER TABLE chat_messages NO FORCE ROW LEVEL SECURITY;
UPDATE chat_messages m
SET model = c.model, collection_id = c.collection_id, collection_name = c.collection_name
FROM chat_conversations c
WHERE c.tenant_id = m.tenant_id AND c.id = m.conversation_id AND m.role = 'user';
ALTER TABLE chat_messages FORCE ROW LEVEL SECURITY;
ALTER TABLE chat_conversations FORCE ROW LEVEL SECURITY;

ALTER TABLE chat_messages
    ADD CONSTRAINT chat_messages_model_check
        CHECK ((role = 'user') = (model IS NOT NULL) AND (model IS NULL OR char_length(model) BETWEEN 1 AND 200)),
    ADD CONSTRAINT chat_messages_collection_check
        CHECK ((collection_id IS NULL) = (collection_name IS NULL)
            AND (collection_id IS NULL OR (role = 'user'
                AND octet_length(collection_id) BETWEEN 1 AND 200
                AND octet_length(collection_name) BETWEEN 1 AND 400)));
