-- The RAG collection a conversation is linked to, fixed with its model at
-- the first message: its identifier and its name when it was linked, both
-- or neither. The table's forced row-level security and grants cover them,
-- and they go with the conversation.
ALTER TABLE chat_conversations
    ADD COLUMN collection_id text CHECK (octet_length(collection_id) BETWEEN 1 AND 200),
    ADD COLUMN collection_name text CHECK (octet_length(collection_name) BETWEEN 1 AND 400),
    ADD CONSTRAINT chat_conversations_collection_check CHECK ((collection_id IS NULL) = (collection_name IS NULL));
