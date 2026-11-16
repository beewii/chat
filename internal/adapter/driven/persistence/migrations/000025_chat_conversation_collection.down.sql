-- Rolling back unlinks every conversation from its collection.
ALTER TABLE chat_conversations
    DROP CONSTRAINT chat_conversations_collection_check,
    DROP COLUMN collection_name,
    DROP COLUMN collection_id;
