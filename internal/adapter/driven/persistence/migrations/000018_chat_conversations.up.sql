-- Chat conversations are private to one member of one organization. Message
-- content is personal data: it is never copied outside these two tables.
-- A conversation belongs to its organization membership, so removing the
-- membership, or purging the member, the organization or the tenant, removes
-- the conversation and, by cascade, its messages.
CREATE TABLE chat_conversations (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL,
    organization_id uuid NOT NULL,
    user_id         uuid NOT NULL,
    title           text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 80),
    model           text NOT NULL CHECK (char_length(model) BETWEEN 1 AND 200),
    created_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, organization_id, user_id)
        REFERENCES organization_memberships (tenant_id, organization_id, user_id) ON DELETE CASCADE
);
CREATE INDEX chat_conversations_owner_recent_idx
    ON chat_conversations (tenant_id, organization_id, user_id, updated_at DESC);

-- An assistant turn is stored as pending before the gateway is called,
-- claimed by one generation for a bounded lease, then finished as complete,
-- failed or stopped. Failed and stopped turns keep their partial content.
CREATE TABLE chat_messages (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id       uuid NOT NULL,
    conversation_id uuid NOT NULL,
    role            text NOT NULL CHECK (role IN ('user', 'assistant')),
    status          text NOT NULL CHECK (status IN ('pending', 'complete', 'failed', 'stopped')),
    failure         text CHECK (failure IN ('unavailable', 'rejected', 'rate_limited', 'model_unavailable', 'context_too_long')),
    content         text NOT NULL,
    claimed_at      timestamptz,
    -- Each claim gets a new token; only its holder finishes the reply.
    claim_token     uuid,
    created_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (tenant_id, conversation_id) REFERENCES chat_conversations (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT chat_messages_state_check CHECK (
        (status = 'complete' AND failure IS NULL AND octet_length(content) BETWEEN 1 AND 1048576)
        OR (status = 'failed' AND role = 'assistant' AND failure IS NOT NULL AND octet_length(content) <= 1048576)
        OR (status = 'stopped' AND role = 'assistant' AND failure IS NULL AND octet_length(content) <= 1048576)
        OR (status = 'pending' AND role = 'assistant' AND failure IS NULL AND content = '')
    ),
    CONSTRAINT chat_messages_claim_check CHECK (
        (claimed_at IS NULL) = (claim_token IS NULL) AND (claimed_at IS NULL OR status = 'pending')
    )
);
CREATE INDEX chat_messages_conversation_idx ON chat_messages (tenant_id, conversation_id, id);
-- One reply at a time per conversation.
CREATE UNIQUE INDEX chat_messages_one_pending_idx
    ON chat_messages (tenant_id, conversation_id) WHERE status = 'pending';

ALTER TABLE chat_conversations ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat_conversations FORCE ROW LEVEL SECURITY;
ALTER TABLE chat_messages ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat_messages FORCE ROW LEVEL SECURITY;
CREATE POLICY chat_conversations_tenant_policy ON chat_conversations
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
CREATE POLICY chat_messages_tenant_policy ON chat_messages
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

REVOKE ALL ON chat_conversations, chat_messages FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON chat_conversations, chat_messages TO chat_app;

-- Pending deletion of the organization or member freezes its conversations.
-- Owner-run lifecycle functions and cascades bypass this guard.
CREATE FUNCTION protect_deleted_chat_conversation() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
DECLARE item record;
BEGIN
    IF TG_OP='DELETE' THEN item:=OLD; ELSE item:=NEW; END IF;
    IF current_user <> 'chat' THEN
        PERFORM public.require_live_resource('organization',item.tenant_id,item.organization_id);
        PERFORM public.require_live_resource('member',item.tenant_id,item.user_id);
    END IF;
    RETURN item;
END $$;
REVOKE ALL ON FUNCTION protect_deleted_chat_conversation() FROM PUBLIC;
CREATE TRIGGER protect_deleted_resource BEFORE INSERT OR UPDATE OR DELETE ON chat_conversations FOR EACH ROW EXECUTE FUNCTION protect_deleted_chat_conversation();
