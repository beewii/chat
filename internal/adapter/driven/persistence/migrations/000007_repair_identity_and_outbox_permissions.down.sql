REVOKE DELETE ON access_email_outbox FROM chat_app;

ALTER TABLE external_identities ALTER COLUMN id DROP DEFAULT;
