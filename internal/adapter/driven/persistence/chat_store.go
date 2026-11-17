package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/beewii/chat/internal/core/chat/domain"
	"github.com/beewii/chat/internal/core/chat/port/driven"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

var _ driven.ConversationStore = (*ChatStore)(nil)

// ChatStore keeps conversations private: every query matches the owning
// organization and member on top of tenant row security.
type ChatStore struct{ pool *pgxpool.Pool }

func NewChatStore(pool *pgxpool.Pool) *ChatStore { return &ChatStore{pool: pool} }

const (
	conversationColumns = `id, title, model, collection_id, collection_name, created_at, updated_at`
	messageColumns      = `id, role, status, COALESCE(failure, ''), content, created_at, COALESCE(preview, ''), replacements, COALESCE(served_model, ''), COALESCE(model, ''), collection_id, collection_name`
)

// storedReplacement is the JSON form of a replacement in chat_messages.
type storedReplacement struct {
	Kind        string `json:"kind"`
	Original    string `json:"original"`
	Replacement string `json:"replacement"`
}

func (s *ChatStore) CreateConversation(ctx context.Context, owner domain.Owner, conversation domain.NewConversation, first domain.MemberMessage) (domain.Conversation, domain.Message, error) {
	var created domain.Conversation
	var reply domain.Message
	collectionID, collectionName := collectionColumns(conversation.Collection)
	first.Model, first.Collection = conversation.Model, conversation.Collection
	err := withTenant(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		if err := requireLiveOwner(ctx, tx, owner); err != nil {
			return err
		}
		if err := scanConversation(tx.QueryRow(ctx, `
			INSERT INTO chat_conversations (tenant_id, organization_id, user_id, title, model, collection_id, collection_name)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING `+conversationColumns,
			owner.TenantID, owner.OrganizationID, owner.UserID, conversation.Title, conversation.Model, collectionID, collectionName), &created); err != nil {
			return err
		}
		var err error
		reply, err = insertTurn(ctx, tx, owner.TenantID, created.ID, first)
		return err
	})
	if err != nil {
		return domain.Conversation{}, domain.Message{}, chatError("create conversation", err)
	}
	return created, reply, nil
}

// SubmitMessage relies on the conversation lock and the one-in-flight index
// to refuse a message while another is held or awaits its reply. The
// conversation takes the message's choice in the same transaction.
func (s *ChatStore) SubmitMessage(ctx context.Context, owner domain.Owner, conversationID string, message domain.MemberMessage) (domain.Message, error) {
	var reply domain.Message
	err := withTenant(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		if err := lockConversation(ctx, tx, owner, conversationID, nil); err != nil {
			return err
		}
		var inFlight domain.MessageStatus
		err := tx.QueryRow(ctx, `
			SELECT status FROM chat_messages WHERE tenant_id = $1 AND conversation_id = $2 AND status IN ('review', 'pending')`,
			owner.TenantID, conversationID).Scan(&inFlight)
		switch {
		case err == nil && inFlight == domain.StatusReview:
			return domain.ErrReviewPending
		case err == nil:
			return domain.ErrReplyInProgress
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if reply, err = insertTurn(ctx, tx, owner.TenantID, conversationID, message); err != nil {
			return err
		}
		collectionID, collectionName := collectionColumns(message.Collection)
		_, err = tx.Exec(ctx, `
			UPDATE chat_conversations SET model = $3, collection_id = $4, collection_name = $5
			WHERE tenant_id = $1 AND id = $2`,
			owner.TenantID, conversationID, message.Model, collectionID, collectionName)
		return err
	})
	if err != nil {
		return domain.Message{}, chatError("submit message", err)
	}
	return reply, nil
}

// ConfirmMessage sends a held message as typed: its previews go, and its
// pending reply comes.
func (s *ChatStore) ConfirmMessage(ctx context.Context, owner domain.Owner, conversationID string, messageID int64) (domain.Message, error) {
	var reply domain.Message
	err := withTenant(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		if err := lockConversation(ctx, tx, owner, conversationID, nil); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE chat_messages SET status = 'complete', preview = NULL
			WHERE tenant_id = $1 AND conversation_id = $2 AND id = $3 AND status = 'review'`,
			owner.TenantID, conversationID, messageID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrNoReview
		}
		if _, err := tx.Exec(ctx, `
			UPDATE chat_attachments SET preview = NULL WHERE tenant_id = $1 AND message_id = $2`,
			owner.TenantID, messageID); err != nil {
			return err
		}
		reply, err = insertPendingReply(ctx, tx, owner.TenantID, conversationID)
		return err
	})
	if err != nil {
		return domain.Message{}, chatError("confirm message", err)
	}
	return reply, nil
}

// WithdrawMessage deletes a held message, with its documents by cascade, and
// the conversation it leaves empty; a conversation that remains takes back
// the choice of its latest member message.
func (s *ChatStore) WithdrawMessage(ctx context.Context, owner domain.Owner, conversationID string, messageID int64) (domain.Draft, error) {
	var draft domain.Draft
	err := withTenant(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		if err := lockConversation(ctx, tx, owner, conversationID, nil); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT a.name FROM chat_attachments a
			JOIN chat_messages m ON m.tenant_id = a.tenant_id AND m.id = a.message_id
			WHERE a.tenant_id = $1 AND m.conversation_id = $2 AND a.message_id = $3 AND m.status = 'review'
			ORDER BY a.position`,
			owner.TenantID, conversationID, messageID)
		if err != nil {
			return err
		}
		if draft.Documents, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		var collectionID, collectionName *string
		err = tx.QueryRow(ctx, `
			DELETE FROM chat_messages
			WHERE tenant_id = $1 AND conversation_id = $2 AND id = $3 AND status = 'review'
			RETURNING content, model, collection_id, collection_name`,
			owner.TenantID, conversationID, messageID).Scan(&draft.Content, &draft.Model, &collectionID, &collectionName)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNoReview
		} else if err != nil {
			return err
		}
		draft.Collection = collectionOf(collectionID, collectionName)
		if _, err := tx.Exec(ctx, `
			UPDATE chat_conversations c SET model = m.model, collection_id = m.collection_id, collection_name = m.collection_name
			FROM (
				SELECT model, collection_id, collection_name FROM chat_messages
				WHERE tenant_id = $1 AND conversation_id = $2 AND role = 'user'
				ORDER BY id DESC LIMIT 1
			) m
			WHERE c.tenant_id = $1 AND c.id = $2`,
			owner.TenantID, conversationID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			DELETE FROM chat_conversations c
			WHERE tenant_id = $1 AND id = $2
			  AND NOT EXISTS (SELECT 1 FROM chat_messages m WHERE m.tenant_id = c.tenant_id AND m.conversation_id = c.id)`,
			owner.TenantID, conversationID)
		draft.ConversationDeleted = err == nil && tag.RowsAffected() == 1
		return err
	})
	if err != nil {
		return domain.Draft{}, chatError("withdraw message", err)
	}
	return draft, nil
}

// ClaimReply gives each claim a new token, so a generation whose lease expired
// cannot finish the reply once another one has taken it over.
func (s *ChatStore) ClaimReply(ctx context.Context, owner domain.Owner, conversationID string, replyID int64, lease time.Duration) (domain.Conversation, []domain.Message, string, error) {
	var conversation domain.Conversation
	var messages []domain.Message
	var token string
	err := withTenant(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		if err := lockConversation(ctx, tx, owner, conversationID, &conversation); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `
			UPDATE chat_messages SET claimed_at = clock_timestamp(), claim_token = gen_random_uuid()
			WHERE tenant_id = $1 AND conversation_id = $2 AND id = $3 AND role = 'assistant' AND status = 'pending'
			  AND (claimed_at IS NULL OR claimed_at < clock_timestamp() - make_interval(secs => $4))
			RETURNING claim_token::text`,
			owner.TenantID, conversationID, replyID, lease.Seconds()).Scan(&token)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if messages, err = readMessages(ctx, tx, owner.TenantID, conversationID); err != nil {
			return err
		}
		if !slices.ContainsFunc(messages, func(message domain.Message) bool {
			return message.ID == replyID && message.Role == domain.RoleAssistant
		}) {
			return domain.ErrNotFound
		}
		return nil
	})
	if err != nil {
		return domain.Conversation{}, nil, "", chatError("claim reply", err)
	}
	return conversation, messages, token, nil
}

func (s *ChatStore) FinishReply(ctx context.Context, owner domain.Owner, conversationID string, replyID int64, token string, reply domain.Reply) (domain.Message, error) {
	var finished domain.Message
	err := withTenant(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		if err := lockConversation(ctx, tx, owner, conversationID, nil); err != nil {
			return err
		}
		err := scanMessage(tx.QueryRow(ctx, `
			UPDATE chat_messages SET status = $5, failure = NULLIF($6, ''), content = $7, served_model = NULLIF($8, ''), claimed_at = NULL, claim_token = NULL
			WHERE tenant_id = $1 AND conversation_id = $2 AND id = $3 AND role = 'assistant' AND status = 'pending'
			  AND claim_token IS NOT DISTINCT FROM NULLIF($4, '')::uuid
			RETURNING `+messageColumns,
			owner.TenantID, conversationID, replyID, token, string(reply.Status), string(reply.Failure), reply.Content, reply.ServedModel), &finished)
		if err == nil {
			finished.Citations, err = insertCitations(ctx, tx, owner.TenantID, replyID, reply.Citations)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// Finished or claimed by another generation: report it as is.
		return scanMessage(tx.QueryRow(ctx, `
			SELECT `+messageColumns+` FROM chat_messages
			WHERE tenant_id = $1 AND conversation_id = $2 AND id = $3 AND role = 'assistant'`,
			owner.TenantID, conversationID, replyID), &finished)
	})
	if err != nil {
		return domain.Message{}, chatError("finish reply", err)
	}
	return finished, nil
}

func (s *ChatStore) RegenerateReply(ctx context.Context, owner domain.Owner, conversationID string, replyID int64) (domain.Message, error) {
	var reply domain.Message
	err := withTenant(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		if err := lockConversation(ctx, tx, owner, conversationID, nil); err != nil {
			return err
		}
		var lastID int64
		var lastRole domain.Role
		var lastStatus domain.MessageStatus
		if err := tx.QueryRow(ctx, `
			SELECT id, role, status FROM chat_messages
			WHERE tenant_id = $1 AND conversation_id = $2 ORDER BY id DESC LIMIT 1`,
			owner.TenantID, conversationID).Scan(&lastID, &lastRole, &lastStatus); err != nil {
			return err
		}
		switch {
		case lastStatus == domain.StatusPending:
			return domain.ErrReplyInProgress
		case lastID != replyID || lastRole != domain.RoleAssistant:
			return domain.ErrNotLatestReply
		}
		if _, err := tx.Exec(ctx, `DELETE FROM chat_messages WHERE tenant_id = $1 AND conversation_id = $2 AND id = $3`,
			owner.TenantID, conversationID, replyID); err != nil {
			return err
		}
		return scanMessage(tx.QueryRow(ctx, `
			INSERT INTO chat_messages (tenant_id, conversation_id, role, status, content)
			VALUES ($1, $2, 'assistant', 'pending', '')
			RETURNING `+messageColumns, owner.TenantID, conversationID), &reply)
	})
	if err != nil {
		return domain.Message{}, chatError("regenerate reply", err)
	}
	return reply, nil
}

func (s *ChatStore) Conversation(ctx context.Context, owner domain.Owner, conversationID string) (domain.Conversation, []domain.Message, error) {
	var conversation domain.Conversation
	var messages []domain.Message
	err := withTenantReadOnly(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		if err := scanConversation(tx.QueryRow(ctx, `
			SELECT `+conversationColumns+` FROM chat_conversations
			WHERE tenant_id = $1 AND id = $2 AND organization_id = $3 AND user_id = $4`,
			owner.TenantID, conversationID, owner.OrganizationID, owner.UserID), &conversation); err != nil {
			return err
		}
		var err error
		messages, err = readMessages(ctx, tx, owner.TenantID, conversation.ID)
		return err
	})
	if err != nil {
		return domain.Conversation{}, nil, chatError("read conversation", err)
	}
	return conversation, messages, nil
}

func (s *ChatStore) ListConversations(ctx context.Context, owner domain.Owner, limit int) ([]domain.Conversation, error) {
	var conversations []domain.Conversation
	err := withTenantReadOnly(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+conversationColumns+` FROM chat_conversations
			WHERE tenant_id = $1 AND organization_id = $2 AND user_id = $3
			ORDER BY updated_at DESC, id LIMIT $4`,
			owner.TenantID, owner.OrganizationID, owner.UserID, limit)
		if err != nil {
			return err
		}
		conversations, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Conversation, error) {
			var conversation domain.Conversation
			err := scanConversation(row, &conversation)
			return conversation, err
		})
		return err
	})
	if err != nil {
		return nil, chatError("list conversations", err)
	}
	return conversations, nil
}

func (s *ChatStore) SearchConversations(ctx context.Context, owner domain.Owner, query string, limit int) ([]domain.Conversation, error) {
	var conversations []domain.Conversation
	err := withTenantReadOnly(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		// The query is matched literally: its LIKE wildcards are escaped.
		pattern := "%" + likeEscaper.Replace(query) + "%"
		rows, err := tx.Query(ctx, `
			SELECT `+conversationColumns+` FROM chat_conversations
			WHERE tenant_id = $1 AND organization_id = $2 AND user_id = $3 AND title ILIKE $4 ESCAPE '\'
			ORDER BY updated_at DESC, id LIMIT $5`,
			owner.TenantID, owner.OrganizationID, owner.UserID, pattern, limit)
		if err != nil {
			return err
		}
		conversations, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Conversation, error) {
			var conversation domain.Conversation
			err := scanConversation(row, &conversation)
			return conversation, err
		})
		return err
	})
	if err != nil {
		return nil, chatError("search conversations", err)
	}
	return conversations, nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

func (s *ChatStore) RenameConversation(ctx context.Context, owner domain.Owner, conversationID, title string) error {
	err := withTenant(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		if err := requireLiveOwner(ctx, tx, owner); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE chat_conversations SET title = $5
			WHERE tenant_id = $1 AND id = $2 AND organization_id = $3 AND user_id = $4`,
			owner.TenantID, conversationID, owner.OrganizationID, owner.UserID, title)
		if err == nil && tag.RowsAffected() == 0 {
			return domain.ErrNotFound
		}
		return err
	})
	if err != nil {
		return chatError("rename conversation", err)
	}
	return nil
}

func (s *ChatStore) DeleteConversation(ctx context.Context, owner domain.Owner, conversationID string) error {
	err := withTenant(ctx, s.pool, owner.TenantID, func(tx pgx.Tx) error {
		if err := requireLiveOwner(ctx, tx, owner); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			DELETE FROM chat_conversations
			WHERE tenant_id = $1 AND id = $2 AND organization_id = $3 AND user_id = $4`,
			owner.TenantID, conversationID, owner.OrganizationID, owner.UserID)
		if err == nil && tag.RowsAffected() == 0 {
			return domain.ErrNotFound
		}
		return err
	})
	if err != nil {
		return chatError("delete conversation", err)
	}
	return nil
}

func requireLiveOwner(ctx context.Context, tx pgx.Tx, owner domain.Owner) error {
	if err := RequireLiveResource(ctx, tx, "organization", owner.TenantID, owner.OrganizationID); err != nil {
		return err
	}
	return RequireLiveResource(ctx, tx, "member", owner.TenantID, owner.UserID)
}

// lockConversation touches the owner's conversation, which serializes writes
// to it and moves it up the list, and optionally returns it.
func lockConversation(ctx context.Context, tx pgx.Tx, owner domain.Owner, conversationID string, conversation *domain.Conversation) error {
	if err := requireLiveOwner(ctx, tx, owner); err != nil {
		return err
	}
	var locked domain.Conversation
	if err := scanConversation(tx.QueryRow(ctx, `
		UPDATE chat_conversations SET updated_at = clock_timestamp()
		WHERE tenant_id = $1 AND id = $2 AND organization_id = $3 AND user_id = $4
		RETURNING `+conversationColumns,
		owner.TenantID, conversationID, owner.OrganizationID, owner.UserID), &locked); err != nil {
		return err
	}
	if conversation != nil {
		*conversation = locked
	}
	return nil
}

// insertTurn stores a member message with its documents and the pending
// reply it awaits, which it returns. A held message is stored with its
// previews and returned alone.
func insertTurn(ctx context.Context, tx pgx.Tx, tenantID, conversationID string, message domain.MemberMessage) (domain.Message, error) {
	replacements, err := encodeReplacements(message.Replacements)
	if err != nil {
		return domain.Message{}, err
	}
	collectionID, collectionName := collectionColumns(message.Collection)
	if message.Held {
		var held domain.Message
		if err := scanMessage(tx.QueryRow(ctx, `
			INSERT INTO chat_messages (tenant_id, conversation_id, role, status, content, preview, replacements, model, collection_id, collection_name)
			VALUES ($1, $2, 'user', 'review', $3, NULLIF($4, ''), $5, $6, $7, $8)
			RETURNING `+messageColumns,
			tenantID, conversationID, message.Content, message.Preview, replacements, message.Model, collectionID, collectionName), &held); err != nil {
			return domain.Message{}, err
		}
		held.Documents = message.Documents
		return held, insertDocuments(ctx, tx, tenantID, held.ID, message.Documents)
	}
	var messageID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO chat_messages (tenant_id, conversation_id, role, status, content, replacements, model, collection_id, collection_name)
		VALUES ($1, $2, 'user', 'complete', $3, $4, $5, $6, $7)
		RETURNING id`,
		tenantID, conversationID, message.Content, replacements, message.Model, collectionID, collectionName).Scan(&messageID); err != nil {
		return domain.Message{}, err
	}
	if err := insertDocuments(ctx, tx, tenantID, messageID, message.Documents); err != nil {
		return domain.Message{}, err
	}
	return insertPendingReply(ctx, tx, tenantID, conversationID)
}

// encodeReplacements is the JSON array stored for replacements, nil for
// none.
func encodeReplacements(replacements []domain.Replacement) ([]byte, error) {
	if len(replacements) == 0 {
		return nil, nil
	}
	stored := make([]storedReplacement, len(replacements))
	for i, replacement := range replacements {
		stored[i] = storedReplacement{Kind: string(replacement.Kind), Original: replacement.Original, Replacement: replacement.Replacement}
	}
	return json.Marshal(stored)
}

func insertDocuments(ctx context.Context, tx pgx.Tx, tenantID string, messageID int64, documents []domain.Document) error {
	for i, document := range documents {
		if _, err := tx.Exec(ctx, `
			INSERT INTO chat_attachments (tenant_id, message_id, position, name, format, size_bytes, text, preview)
			VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))`,
			tenantID, messageID, i+1, document.Name, string(document.Format), document.SizeBytes, document.Text, document.Preview); err != nil {
			return err
		}
	}
	return nil
}

func insertPendingReply(ctx context.Context, tx pgx.Tx, tenantID, conversationID string) (domain.Message, error) {
	var reply domain.Message
	err := scanMessage(tx.QueryRow(ctx, `
		INSERT INTO chat_messages (tenant_id, conversation_id, role, status, content)
		VALUES ($1, $2, 'assistant', 'pending', '')
		RETURNING `+messageColumns, tenantID, conversationID), &reply)
	return reply, err
}

func readMessages(ctx context.Context, tx pgx.Tx, tenantID, conversationID string) ([]domain.Message, error) {
	rows, err := tx.Query(ctx, `
		SELECT `+messageColumns+` FROM chat_messages
		WHERE tenant_id = $1 AND conversation_id = $2 ORDER BY id`, tenantID, conversationID)
	if err != nil {
		return nil, err
	}
	messages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Message, error) {
		var message domain.Message
		err := scanMessage(row, &message)
		return message, err
	})
	if err != nil {
		return nil, err
	}
	// The documents of the whole conversation come in one query, in the
	// order of their messages.
	index := make(map[int64]int, len(messages))
	for i, message := range messages {
		index[message.ID] = i
	}
	rows, err = tx.Query(ctx, `
		SELECT a.message_id, a.name, a.format, a.size_bytes, a.text, COALESCE(a.preview, '') FROM chat_attachments a
		JOIN chat_messages m ON m.tenant_id = a.tenant_id AND m.id = a.message_id
		WHERE a.tenant_id = $1 AND m.conversation_id = $2
		ORDER BY a.message_id, a.position`, tenantID, conversationID)
	if err != nil {
		return nil, err
	}
	var messageID int64
	var document domain.Document
	_, err = pgx.ForEachRow(rows, []any{&messageID, &document.Name, &document.Format, &document.SizeBytes, &document.Text, &document.Preview}, func() error {
		if i, ok := index[messageID]; ok {
			messages[i].Documents = append(messages[i].Documents, document)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, `
		SELECT c.message_id, c.number, c.document_name, c.document_path, c.source_name, c.collection_name FROM chat_message_citations c
		JOIN chat_messages m ON m.tenant_id = c.tenant_id AND m.id = c.message_id
		WHERE c.tenant_id = $1 AND m.conversation_id = $2
		ORDER BY c.message_id, c.number`, tenantID, conversationID)
	if err != nil {
		return nil, err
	}
	var citation domain.Citation
	_, err = pgx.ForEachRow(rows, []any{&messageID, &citation.Number, &citation.DocumentName, &citation.DocumentPath, &citation.SourceName, &citation.CollectionName}, func() error {
		if i, ok := index[messageID]; ok {
			messages[i].Citations = append(messages[i].Citations, citation)
		}
		return nil
	})
	return messages, err
}

// insertCitations stores the references a finished reply cites and returns
// them.
func insertCitations(ctx context.Context, tx pgx.Tx, tenantID string, messageID int64, citations []domain.Citation) ([]domain.Citation, error) {
	for _, citation := range citations {
		if _, err := tx.Exec(ctx, `
			INSERT INTO chat_message_citations (tenant_id, message_id, number, document_name, document_path, source_name, collection_name)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			tenantID, messageID, citation.Number, citation.DocumentName, citation.DocumentPath, citation.SourceName, citation.CollectionName); err != nil {
			return nil, err
		}
	}
	if len(citations) == 0 {
		return nil, nil
	}
	return citations, nil
}

func scanMessage(row pgx.Row, message *domain.Message) error {
	var replacements []byte
	var collectionID, collectionName *string
	if err := row.Scan(&message.ID, &message.Role, &message.Status, &message.Failure, &message.Content, &message.CreatedAt, &message.Preview, &replacements, &message.ServedModel, &message.Model, &collectionID, &collectionName); err != nil {
		return err
	}
	message.Collection = collectionOf(collectionID, collectionName)
	if len(replacements) == 0 {
		return nil
	}
	var stored []storedReplacement
	if err := json.Unmarshal(replacements, &stored); err != nil {
		return fmt.Errorf("decode replacements: %w", err)
	}
	message.Replacements = make([]domain.Replacement, len(stored))
	for i, replacement := range stored {
		message.Replacements[i] = domain.Replacement{Kind: domain.ReplacementKind(replacement.Kind), Original: replacement.Original, Replacement: replacement.Replacement}
	}
	return nil
}

func scanConversation(row pgx.Row, conversation *domain.Conversation) error {
	var collectionID, collectionName *string
	if err := row.Scan(&conversation.ID, &conversation.Title, &conversation.Model, &collectionID, &collectionName, &conversation.CreatedAt, &conversation.UpdatedAt); err != nil {
		return err
	}
	conversation.Collection = collectionOf(collectionID, collectionName)
	return nil
}

// collectionColumns are the stored identifier and name of a collection, both
// NULL for none.
func collectionColumns(collection *domain.Collection) (id, name *string) {
	if collection == nil {
		return nil, nil
	}
	return &collection.ID, &collection.Name
}

func collectionOf(id, name *string) *domain.Collection {
	if id == nil || name == nil {
		return nil
	}
	return &domain.Collection{ID: *id, Name: *name}
}

// chatError hides missing, foreign, malformed and deleted-scope conversations,
// and a conversation started without a membership, behind the same not-found
// error.
func chatError(operation string, err error) error {
	switch {
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, pgx.ErrNoRows),
		errors.Is(err, tenantdomain.ErrNotFound), errors.Is(err, tenantdomain.ErrDeleted),
		pgCode(err, "22P02"), isForeignKey(err):
		return domain.ErrNotFound
	case errors.Is(err, domain.ErrReviewPending):
		return domain.ErrReviewPending
	case errors.Is(err, domain.ErrNoReview):
		return domain.ErrNoReview
	case errors.Is(err, domain.ErrReplyInProgress), pgCode(err, "23505"):
		return domain.ErrReplyInProgress
	case errors.Is(err, domain.ErrNotLatestReply):
		return domain.ErrNotLatestReply
	default:
		return fmt.Errorf("%s: %w", operation, err)
	}
}
