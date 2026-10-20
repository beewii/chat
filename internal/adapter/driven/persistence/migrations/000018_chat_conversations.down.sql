-- The migration owner is NOBYPASSRLS; let it see every tenant's rows while
-- proving that no conversation would be silently discarded.
ALTER TABLE chat_conversations NO FORCE ROW LEVEL SECURITY;
DO $$ BEGIN IF EXISTS(SELECT 1 FROM chat_conversations) THEN RAISE EXCEPTION 'chat conversations exist; migration 000018 cannot be rolled back without a forward fix'; END IF; END $$;
DROP TABLE chat_messages;
DROP TABLE chat_conversations;
DROP FUNCTION protect_deleted_chat_conversation();
