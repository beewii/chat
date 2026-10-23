-- What the gateway reports at the end of a reply: the tokens of the history
-- it read and of the reply it wrote, and the name of the model that answered,
-- the provider's. Derived metadata without content, deleted with the reply;
-- null when the gateway did not report it.
ALTER TABLE chat_messages ADD COLUMN prompt_tokens integer;
ALTER TABLE chat_messages ADD COLUMN completion_tokens integer;
ALTER TABLE chat_messages ADD COLUMN answered_model text;
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_usage_check CHECK (
    (prompt_tokens IS NULL AND completion_tokens IS NULL AND answered_model IS NULL)
    OR (role = 'assistant' AND status IN ('complete', 'failed', 'stopped'))
);
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_prompt_tokens_check
    CHECK (prompt_tokens IS NULL OR prompt_tokens BETWEEN 1 AND 100000000);
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_completion_tokens_check
    CHECK (completion_tokens IS NULL OR completion_tokens BETWEEN 1 AND 100000000);
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_answered_model_check
    CHECK (answered_model IS NULL OR char_length(answered_model) BETWEEN 1 AND 200);
