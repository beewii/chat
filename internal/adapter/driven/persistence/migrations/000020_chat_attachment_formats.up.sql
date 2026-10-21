-- Messages may also carry Word, OpenDocument and PDF documents; as for the
-- text formats, only the text read from them is kept.
ALTER TABLE chat_attachments DROP CONSTRAINT chat_attachments_format_check;
ALTER TABLE chat_attachments ADD CONSTRAINT chat_attachments_format_check
    CHECK (format IN ('txt', 'markdown', 'csv', 'docx', 'odt', 'pdf'));
