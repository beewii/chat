ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_answered_model_check;
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_completion_tokens_check;
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_prompt_tokens_check;
ALTER TABLE chat_messages DROP CONSTRAINT chat_messages_usage_check;
ALTER TABLE chat_messages DROP COLUMN answered_model;
ALTER TABLE chat_messages DROP COLUMN completion_tokens;
ALTER TABLE chat_messages DROP COLUMN prompt_tokens;
