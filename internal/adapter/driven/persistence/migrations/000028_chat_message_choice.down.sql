-- Rolling back forgets the choice of each member message: every reply then
-- reads as generated with its conversation's latest choice.
ALTER TABLE chat_messages
    DROP CONSTRAINT chat_messages_collection_check,
    DROP CONSTRAINT chat_messages_model_check,
    DROP COLUMN collection_name,
    DROP COLUMN collection_id,
    DROP COLUMN model;
