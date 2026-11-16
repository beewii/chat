-- Rolling back forgets which model served each reply.
ALTER TABLE chat_messages
    DROP CONSTRAINT chat_messages_served_model_check,
    DROP COLUMN served_model;
