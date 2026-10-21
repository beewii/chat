-- A member message carries up to five documents. Only the text read from a
-- document is kept, with its name, format and size for the member; the file
-- itself is never stored. Documents go with their message: deleting the
-- conversation, the membership or any purge removes them by cascade.
ALTER TABLE chat_messages ADD CONSTRAINT chat_messages_tenant_id_id_key UNIQUE (tenant_id, id);

CREATE TABLE chat_attachments (
    tenant_id  uuid NOT NULL,
    message_id bigint NOT NULL,
    position   smallint NOT NULL CHECK (position BETWEEN 1 AND 5),
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 255),
    format     text NOT NULL CHECK (format IN ('txt', 'markdown', 'csv')),
    size_bytes bigint NOT NULL CHECK (size_bytes BETWEEN 0 AND 52428800),
    text       text NOT NULL CHECK (octet_length(text) BETWEEN 1 AND 1048576),
    PRIMARY KEY (tenant_id, message_id, position),
    FOREIGN KEY (tenant_id, message_id) REFERENCES chat_messages (tenant_id, id) ON DELETE CASCADE
);

ALTER TABLE chat_attachments ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat_attachments FORCE ROW LEVEL SECURITY;
CREATE POLICY chat_attachments_tenant_policy ON chat_attachments
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

REVOKE ALL ON chat_attachments FROM PUBLIC;
GRANT SELECT, INSERT ON chat_attachments TO chat_app;
