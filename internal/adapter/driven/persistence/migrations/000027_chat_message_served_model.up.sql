-- The model the gateway reported serving a reply, such as the provider
-- identifier a virtual model routed it to: empty for a member message and
-- when the gateway reported none.
ALTER TABLE chat_messages
    ADD COLUMN served_model text,
    ADD CONSTRAINT chat_messages_served_model_check
        CHECK (served_model IS NULL OR (role = 'assistant' AND char_length(served_model) BETWEEN 1 AND 200));
