// Package service orchestrates chat use cases.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
	"github.com/beewii/chat/internal/core/chat/port/driven"
)

const (
	conversationListLimit = 50
	// ReplyTimeout bounds one generation.
	ReplyTimeout = 10 * time.Minute
	// replyLease lets another generation take over a reply whose generation
	// vanished without finishing it, for instance after a crash.
	replyLease = ReplyTimeout + time.Minute
	// finishTimeout bounds storing the final state after the stream ended.
	finishTimeout = 30 * time.Second
	// awaitWindow is how long a generation that lost the claim waits for the
	// winner to finish, which covers a second submission of the same reply.
	awaitWindow   = 3 * time.Second
	awaitInterval = 200 * time.Millisecond
)

// errReplyTooLarge stops a reply at the stored size limit: the gateway
// answered, and the reply is kept as partial.
var errReplyTooLarge = fmt.Errorf("reply exceeds %d bytes", domain.MaxReplyBytes)

type Options struct {
	DefaultModel    string
	MaxMessageBytes int
	// Logger records gateway failures; message content is never logged.
	Logger *slog.Logger
}

type Service struct {
	catalog   driven.ModelCatalog
	completer driven.Completer
	store     driven.ConversationStore
	options   Options
}

func New(catalog driven.ModelCatalog, completer driven.Completer, store driven.ConversationStore, options Options) *Service {
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	return &Service{catalog: catalog, completer: completer, store: store, options: options}
}

// ModelChoice lists the gateway models and preselects the configured default
// when it is available, otherwise the first listed model.
func (s *Service) ModelChoice(ctx context.Context) (domain.ModelChoice, error) {
	models, err := s.catalog.ListModels(ctx)
	if err != nil {
		return domain.ModelChoice{}, fmt.Errorf("list chat models: %w", err)
	}
	if len(models) == 0 {
		return domain.ModelChoice{}, domain.ErrNoModels
	}
	choice := domain.ModelChoice{Models: models, Selected: models[0].ID}
	if offers(models, s.options.DefaultModel) {
		choice.Selected = s.options.DefaultModel
	}
	return choice, nil
}

func (s *Service) ListConversations(ctx context.Context, owner domain.Owner) ([]domain.Conversation, error) {
	conversations, err := s.store.ListConversations(ctx, owner, conversationListLimit)
	if err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	return conversations, nil
}

func (s *Service) Conversation(ctx context.Context, owner domain.Owner, conversationID string) (domain.Conversation, []domain.Message, error) {
	conversation, messages, err := s.store.Conversation(ctx, owner, conversationID)
	if err != nil {
		return domain.Conversation{}, nil, fmt.Errorf("read conversation: %w", err)
	}
	return conversation, messages, nil
}

// StartConversation stores the first message, with a model the gateway
// offers, and a pending reply that GenerateReply produces, which it returns.
func (s *Service) StartConversation(ctx context.Context, owner domain.Owner, model, content string) (domain.Conversation, domain.Message, error) {
	content, err := domain.NormalizeMessage(content, s.options.MaxMessageBytes)
	if err != nil {
		return domain.Conversation{}, domain.Message{}, err
	}
	models, err := s.catalog.ListModels(ctx)
	if err != nil {
		return domain.Conversation{}, domain.Message{}, fmt.Errorf("list chat models: %w", err)
	}
	if !offers(models, model) {
		return domain.Conversation{}, domain.Message{}, domain.ErrUnknownModel
	}
	conversation, reply, err := s.store.CreateConversation(ctx, owner, domain.NewConversation{Title: domain.TitleFrom(content), Model: model}, content)
	if err != nil {
		return domain.Conversation{}, domain.Message{}, fmt.Errorf("create conversation: %w", err)
	}
	return conversation, reply, nil
}

// SendMessage stores a member message and a pending reply, which it returns.
// It is refused while the previous reply is pending.
func (s *Service) SendMessage(ctx context.Context, owner domain.Owner, conversationID, content string) (domain.Message, error) {
	content, err := domain.NormalizeMessage(content, s.options.MaxMessageBytes)
	if err != nil {
		return domain.Message{}, err
	}
	reply, err := s.store.SubmitMessage(ctx, owner, conversationID, content)
	if err != nil {
		return domain.Message{}, fmt.Errorf("submit message: %w", err)
	}
	return reply, nil
}

// GenerateReply claims a pending reply, streams it from the gateway through
// onDelta (which may be nil) and stores its final state. Cancelling ctx or an
// onDelta error ends the reply as stopped with its partial content. A reply
// that another generation claimed is awaited briefly and returned as found.
func (s *Service) GenerateReply(ctx context.Context, owner domain.Owner, conversationID string, replyID int64, onDelta func(string) error) (domain.Message, error) {
	conversation, messages, token, err := s.store.ClaimReply(ctx, owner, conversationID, replyID, replyLease)
	if err != nil {
		return domain.Message{}, fmt.Errorf("claim reply: %w", err)
	}
	if token == "" {
		return s.awaitReply(ctx, owner, conversationID, replyID, messages)
	}

	streamCtx, cancel := context.WithTimeout(ctx, ReplyTimeout)
	defer cancel()
	var content strings.Builder
	var deliveryErr error
	err = s.completer.Stream(streamCtx, conversation.Model, domain.History(before(messages, replyID)), func(delta string) error {
		// The store cannot keep NUL, so a reply carrying one is stored
		// without it.
		delta = strings.ReplaceAll(delta, "\x00", "")
		if content.Len()+len(delta) > domain.MaxReplyBytes {
			return errReplyTooLarge
		}
		content.WriteString(delta)
		if onDelta != nil {
			deliveryErr = onDelta(delta)
		}
		return deliveryErr
	})

	reply := domain.Reply{Status: domain.StatusComplete, Content: strings.TrimSpace(content.String())}
	switch {
	case err == nil && reply.Content != "":
	case err != nil && (ctx.Err() != nil || deliveryErr != nil || errors.Is(err, errReplyTooLarge)):
		reply = domain.Reply{Status: domain.StatusStopped, Content: content.String()}
	default:
		if err == nil {
			err = fmt.Errorf("%w: empty reply", domain.ErrGatewayUnavailable)
		}
		s.options.Logger.WarnContext(ctx, "chat reply failed", "conversation_id", conversation.ID, "model", conversation.Model, "error", err)
		reply = domain.Reply{Status: domain.StatusFailed, Failure: domain.FailureFor(err), Content: content.String()}
	}

	// The caller may be gone; the final state is stored regardless.
	finishCtx, cancelFinish := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancelFinish()
	final, err := s.store.FinishReply(finishCtx, owner, conversationID, replyID, token, reply)
	if err != nil {
		return domain.Message{}, fmt.Errorf("finish reply: %w", err)
	}
	return final, nil
}

func (s *Service) awaitReply(ctx context.Context, owner domain.Owner, conversationID string, replyID int64, messages []domain.Message) (domain.Message, error) {
	deadline := time.NewTimer(awaitWindow)
	defer deadline.Stop()
	ticker := time.NewTicker(awaitInterval)
	defer ticker.Stop()
	for {
		index := slices.IndexFunc(messages, func(message domain.Message) bool { return message.ID == replyID })
		if index < 0 {
			return domain.Message{}, domain.ErrNotFound
		}
		if reply := messages[index]; reply.Status != domain.StatusPending {
			return reply, nil
		}
		select {
		case <-ctx.Done():
			return messages[index], nil
		case <-deadline.C:
			return messages[index], nil
		case <-ticker.C:
		}
		var err error
		if _, messages, err = s.store.Conversation(ctx, owner, conversationID); err != nil {
			return domain.Message{}, fmt.Errorf("read conversation: %w", err)
		}
	}
}

// before returns the messages that precede id, the history a reply answers.
func before(messages []domain.Message, id int64) []domain.Message {
	if index := slices.IndexFunc(messages, func(message domain.Message) bool { return message.ID == id }); index >= 0 {
		return messages[:index]
	}
	return messages
}

func offers(models []domain.Model, id string) bool {
	return slices.ContainsFunc(models, func(model domain.Model) bool { return model.ID == id })
}
