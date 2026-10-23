// Package service orchestrates chat use cases.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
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
	// claimInterval paces a generation waiting for a reply that another
	// instance generates, until it finishes or its lease expires.
	claimInterval = 2 * time.Second
	// MaxConcurrentReplies bounds the replies one member generates at once in
	// this process, each holding a goroutine, its text and a gateway call for
	// up to ReplyTimeout.
	MaxConcurrentReplies = 4
	// maxFollowsPerOwner bounds the replies one member follows at once, each
	// holding a connection for up to ReplyTimeout: four tabs on each reply
	// generating.
	maxFollowsPerOwner = 4 * MaxConcurrentReplies
)

// profileBudget bounds the profile reads of one model list: the chat pages
// list models before they render, within the public server's write deadline.
// The model list itself is bounded by the gateway adapter.
const profileBudget = 3 * time.Second

// errReplyTooLarge stops a reply at the stored size limit: the gateway
// answered, and the reply is kept as partial.
var errReplyTooLarge = fmt.Errorf("reply exceeds %d bytes", domain.MaxReplyBytes)

type Options struct {
	DefaultModel    string
	MaxMessageBytes int
	// TextExtractor reads attached documents; nil refuses them.
	// MaxDocumentTextBytes bounds the text read from one document.
	TextExtractor        driven.TextExtractor
	MaxDocumentTextBytes int
	// Logger records gateway failures; message content is never logged.
	Logger *slog.Logger
	// Gateways, when set, selects delegated mode: each tenant reaches the
	// gateway through the binding the control plane wrote for it, with a
	// token Credentials derives from the member's session. Nil reaches the
	// gateway configured for the whole application.
	Gateways    driven.GatewayDirectory
	Credentials driven.GatewayCredentials
	// Quotas reads the member's own budget. It needs delegated mode, where
	// the gateway knows the member; nil reports no budget.
	Quotas driven.QuotaReader
	// Profiles reads what the gateway applies to each model; nil reads
	// nothing.
	Profiles driven.ModelProfiles
}

type Service struct {
	catalog   driven.ModelCatalog
	completer driven.Completer
	store     driven.ConversationStore
	options   Options

	// base outlives requests: replies keep generating for members who left
	// the page. Close cancels it.
	base    context.Context
	closing context.CancelFunc
	// detached carries the claims and final states, which outlive a Stop and
	// Close's start; Close cancels it once it stops waiting.
	detached context.Context
	abandon  context.CancelFunc
	running  sync.WaitGroup

	// active holds the replies this process generates, so followers attach
	// to them and Stop reaches them. generations and follows count the
	// replies each member generates and follows.
	mu          sync.Mutex
	active      map[replyKey]*activeReply
	generations map[domain.Owner]int
	follows     map[domain.Owner]int
}

func New(catalog driven.ModelCatalog, completer driven.Completer, store driven.ConversationStore, options Options) *Service {
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	base, closing := context.WithCancel(context.Background())
	detached, abandon := context.WithCancel(context.Background())
	return &Service{
		catalog: catalog, completer: completer, store: store, options: options,
		base: base, closing: closing, detached: detached, abandon: abandon,
		active: map[replyKey]*activeReply{}, generations: map[domain.Owner]int{}, follows: map[domain.Owner]int{},
	}
}

// Close stops the replies being generated, which end as stopped, and waits
// until their final state is stored or ctx ends. At ctx's end, the storage
// still running is cancelled, so no connection outlives Close; a reply left
// pending then is resumed once its lease expires.
func (s *Service) Close(ctx context.Context) error {
	defer s.abandon()
	// Under mu, no reply starts once closing began, so the wait sees them all.
	s.mu.Lock()
	s.closing()
	s.mu.Unlock()
	stored := make(chan struct{})
	go func() {
		s.running.Wait()
		close(stored)
	}()
	select {
	case <-stored:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for replies to be stored: %w", ctx.Err())
	}
}

// reserve takes one of the MaxConcurrentReplies places of a member before
// anything is stored, and refuses with domain.ErrTooManyReplies when none is
// free. The caller hands the place to start, or gives it back with release.
func (s *Service) reserve(owner domain.Owner) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.generations[owner] >= MaxConcurrentReplies {
		return domain.ErrTooManyReplies
	}
	s.generations[owner]++
	return nil
}

func (s *Service) release(owner domain.Owner) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseLocked(owner)
}

func (s *Service) releaseLocked(owner domain.Owner) {
	s.generations[owner]--
	if s.generations[owner] == 0 {
		delete(s.generations, owner)
	}
}

// access returns how a member of tenantID reaches the gateway with their
// session's gatewayToken. In delegated mode it fails with
// domain.ErrGatewayNotConfigured when the tenant has no active binding, and
// with domain.ErrGatewayRejected when the session holds no token for the
// binding's audience, which a new sign-in fixes.
func (s *Service) access(ctx context.Context, tenantID, gatewayToken string) (domain.GatewayAccess, error) {
	if s.options.Gateways == nil {
		return domain.GatewayAccess{}, nil
	}
	gateway, err := s.options.Gateways.TenantGateway(ctx, tenantID)
	if err != nil {
		return domain.GatewayAccess{}, fmt.Errorf("read tenant gateway: %w", err)
	}
	if !gateway.Active {
		return domain.GatewayAccess{}, domain.ErrGatewayNotConfigured
	}
	if gatewayToken == "" {
		return domain.GatewayAccess{}, fmt.Errorf("%w: session holds no gateway token", domain.ErrGatewayRejected)
	}
	token, err := s.options.Credentials.Token(ctx, gatewayToken, gateway.Audience)
	if err != nil {
		return domain.GatewayAccess{}, fmt.Errorf("gateway credential: %w", err)
	}
	return domain.GatewayAccess{BaseURL: gateway.Endpoint, Token: token}, nil
}

// ModelChoice lists the models of the gateway of tenantID, reached with the
// member's gatewayToken in delegated mode, and preselects the configured
// default when it is available, otherwise the first listed model. It adds
// the profile of each model it can read.
func (s *Service) ModelChoice(ctx context.Context, tenantID, gatewayToken string) (domain.ModelChoice, error) {
	models, err := s.listModels(ctx, tenantID, gatewayToken)
	if err != nil {
		return domain.ModelChoice{}, fmt.Errorf("list chat models: %w", err)
	}
	if len(models) == 0 {
		return domain.ModelChoice{}, domain.ErrNoModels
	}
	choice := domain.ModelChoice{Models: models, Selected: models[0].ID, Profiles: s.profiles(ctx, tenantID, models)}
	if offers(models, s.options.DefaultModel) {
		choice.Selected = s.options.DefaultModel
	}
	return choice, nil
}

// Models lists the models of the gateway of tenantID, reached with the
// member's gatewayToken in delegated mode, without their profiles, for the
// pages that only name a model.
func (s *Service) Models(ctx context.Context, tenantID, gatewayToken string) ([]domain.Model, error) {
	models, err := s.listModels(ctx, tenantID, gatewayToken)
	if err != nil {
		return nil, fmt.Errorf("list chat models: %w", err)
	}
	return models, nil
}

// profiles reads the profile of each model, best effort: a model whose
// profile cannot be read within profileBudget has none, and only the first
// failure is logged, so an unreachable configuration never fails or holds up
// the model list.
func (s *Service) profiles(ctx context.Context, tenantID string, models []domain.Model) map[string]domain.ModelProfile {
	if s.options.Profiles == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, profileBudget)
	defer cancel()
	profiles := make(map[string]domain.ModelProfile, len(models))
	var failure error
	for _, model := range models {
		profile, err := s.options.Profiles.ModelProfile(ctx, tenantID, model.ID)
		if err != nil {
			if failure == nil {
				failure = err
			}
			continue
		}
		profiles[model.ID] = profile
	}
	if failure != nil {
		s.options.Logger.WarnContext(ctx, "read chat model profiles", "error", failure)
	}
	return profiles
}

func (s *Service) listModels(ctx context.Context, tenantID, gatewayToken string) ([]domain.Model, error) {
	access, err := s.access(ctx, tenantID, gatewayToken)
	if err != nil {
		return nil, err
	}
	return s.catalog.ListModels(ctx, access)
}

// Quota reads the budget of the owner's member inside the owner's
// organization, reached with the member's gatewayToken. It fails with
// domain.ErrQuotaUnavailable outside delegated mode or when the gateway does
// not report it.
func (s *Service) Quota(ctx context.Context, owner domain.Owner, gatewayToken string) (domain.Quota, error) {
	if s.options.Quotas == nil || s.options.Gateways == nil {
		return domain.Quota{}, domain.ErrQuotaUnavailable
	}
	access, err := s.access(ctx, owner.TenantID, gatewayToken)
	if err != nil {
		return domain.Quota{}, err
	}
	quota, err := s.options.Quotas.Quota(ctx, access, owner.OrganizationID)
	if err != nil {
		return domain.Quota{}, fmt.Errorf("read member quota: %w", err)
	}
	return quota, nil
}

func (s *Service) ListConversations(ctx context.Context, owner domain.Owner) ([]domain.Conversation, error) {
	conversations, err := s.store.ListConversations(ctx, owner, conversationListLimit)
	if err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	return conversations, nil
}

// SearchConversations returns the member's conversations whose title
// contains the query, ignoring case and runs of whitespace. A query that is
// blank, or longer than any title, finds nothing.
func (s *Service) SearchConversations(ctx context.Context, owner domain.Owner, query string) ([]domain.Conversation, error) {
	query = strings.Join(strings.Fields(query), " ")
	if _, err := domain.NormalizeTitle(query); err != nil {
		return nil, nil
	}
	conversations, err := s.store.SearchConversations(ctx, owner, query, conversationListLimit)
	if err != nil {
		return nil, fmt.Errorf("search conversations: %w", err)
	}
	return conversations, nil
}

// RenameConversation gives a conversation the title the member chose.
func (s *Service) RenameConversation(ctx context.Context, owner domain.Owner, conversationID, title string) error {
	title, err := domain.NormalizeTitle(title)
	if err != nil {
		return err
	}
	if err := s.store.RenameConversation(ctx, owner, conversationID, title); err != nil {
		return fmt.Errorf("rename conversation: %w", err)
	}
	return nil
}

// DeleteConversation deletes a conversation with its messages, then stops
// the replies this process generates for it, including one that started
// during the deletion; their final state finds the conversation gone. A
// failed deletion leaves them running.
func (s *Service) DeleteConversation(ctx context.Context, owner domain.Owner, conversationID string) error {
	if err := s.store.DeleteConversation(ctx, owner, conversationID); err != nil {
		return fmt.Errorf("delete conversation: %w", err)
	}
	s.stopConversation(owner, conversationID)
	return nil
}

func (s *Service) stopConversation(owner domain.Owner, conversationID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, active := range s.active {
		if key.owner == owner && key.conversationID == conversationID {
			active.stop(errStopped)
		}
	}
}

func (s *Service) Conversation(ctx context.Context, owner domain.Owner, conversationID string) (domain.Conversation, []domain.Message, error) {
	conversation, messages, err := s.store.Conversation(ctx, owner, conversationID)
	if err != nil {
		return domain.Conversation{}, nil, fmt.Errorf("read conversation: %w", err)
	}
	return conversation, messages, nil
}

// StartConversation stores the first message, with a model the gateway
// offers, and a pending reply, which it returns while the reply generates
// with the member's gatewayToken.
func (s *Service) StartConversation(ctx context.Context, owner domain.Owner, gatewayToken, model, content string, uploads []domain.Upload) (domain.Conversation, domain.Message, error) {
	content, err := domain.NormalizeMessage(content, s.options.MaxMessageBytes)
	if err != nil {
		return domain.Conversation{}, domain.Message{}, err
	}
	documents, err := s.extract(ctx, uploads)
	if err != nil {
		return domain.Conversation{}, domain.Message{}, err
	}
	models, err := s.listModels(ctx, owner.TenantID, gatewayToken)
	if err != nil {
		return domain.Conversation{}, domain.Message{}, fmt.Errorf("list chat models: %w", err)
	}
	if !offers(models, model) {
		return domain.Conversation{}, domain.Message{}, domain.ErrUnknownModel
	}
	if err := s.reserve(owner); err != nil {
		return domain.Conversation{}, domain.Message{}, err
	}
	conversation, reply, err := s.store.CreateConversation(ctx, owner, domain.NewConversation{Title: domain.TitleFrom(content), Model: model}, content, documents)
	if err != nil {
		s.release(owner)
		return domain.Conversation{}, domain.Message{}, fmt.Errorf("create conversation: %w", err)
	}
	s.start(owner, gatewayToken, conversation.ID, reply.ID, true)
	return conversation, reply, nil
}

// extract reads the text of each upload before anything is stored, so a
// refused document stores nothing. A refusal names its document.
func (s *Service) extract(ctx context.Context, uploads []domain.Upload) ([]domain.Document, error) {
	if len(uploads) > domain.MaxDocuments {
		return nil, domain.ErrTooManyDocuments
	}
	documents := make([]domain.Document, 0, len(uploads))
	for _, upload := range uploads {
		name := domain.DocumentName(upload.Name)
		if s.options.TextExtractor == nil {
			return nil, &domain.DocumentError{Name: name, Err: domain.ErrUnsupportedDocument}
		}
		format, text, err := s.options.TextExtractor.ExtractText(ctx, upload)
		switch {
		case errors.Is(err, domain.ErrUnsupportedDocument), errors.Is(err, domain.ErrUnreadableDocument), errors.Is(err, domain.ErrScannedDocument):
			return nil, &domain.DocumentError{Name: name, Err: err}
		case err != nil:
			return nil, fmt.Errorf("read attached document: %w", err)
		}
		text = strings.TrimSpace(text)
		switch {
		case text == "":
			return nil, &domain.DocumentError{Name: name, Err: domain.ErrEmptyDocument}
		case len(text) > s.options.MaxDocumentTextBytes:
			return nil, &domain.DocumentError{Name: name, Err: domain.ErrDocumentTooLarge}
		}
		documents = append(documents, domain.Document{Name: name, Format: format, SizeBytes: int64(len(upload.Data)), Text: text})
	}
	return documents, nil
}

// SendMessage stores a member message and a pending reply, which it returns
// while the reply generates with the member's gatewayToken. It is refused
// while the previous reply is pending.
func (s *Service) SendMessage(ctx context.Context, owner domain.Owner, gatewayToken, conversationID, content string, uploads []domain.Upload) (domain.Message, error) {
	content, err := domain.NormalizeMessage(content, s.options.MaxMessageBytes)
	if err != nil {
		return domain.Message{}, err
	}
	documents, err := s.extract(ctx, uploads)
	if err != nil {
		return domain.Message{}, err
	}
	if err := s.reserve(owner); err != nil {
		return domain.Message{}, err
	}
	reply, err := s.store.SubmitMessage(ctx, owner, conversationID, content, documents)
	if err != nil {
		s.release(owner)
		return domain.Message{}, fmt.Errorf("submit message: %w", err)
	}
	s.start(owner, gatewayToken, conversationID, reply.ID, true)
	return reply, nil
}

// RegenerateReply replaces the latest finished reply with a new one, which
// it returns while it generates for the same history. It fails with domain.ErrNotLatestReply or
// domain.ErrReplyInProgress.
func (s *Service) RegenerateReply(ctx context.Context, owner domain.Owner, gatewayToken, conversationID string, replyID int64) (domain.Message, error) {
	if err := s.reserve(owner); err != nil {
		return domain.Message{}, err
	}
	reply, err := s.store.RegenerateReply(ctx, owner, conversationID, replyID)
	if err != nil {
		s.release(owner)
		return domain.Message{}, fmt.Errorf("regenerate reply: %w", err)
	}
	s.start(owner, gatewayToken, conversationID, reply.ID, true)
	return reply, nil
}

// ResumeReply generates a pending reply whose generation vanished, such as
// after a restart. A reply generating here or elsewhere is left to finish,
// and a finished one is left as is.
func (s *Service) ResumeReply(ctx context.Context, owner domain.Owner, gatewayToken, conversationID string, replyID int64) error {
	_, messages, err := s.store.Conversation(ctx, owner, conversationID)
	if err != nil {
		return fmt.Errorf("read conversation: %w", err)
	}
	reply, ok := find(messages, replyID)
	if !ok || reply.Role != domain.RoleAssistant {
		return domain.ErrNotFound
	}
	if reply.Status != domain.StatusPending {
		return nil
	}
	if err := s.reserve(owner); err != nil {
		return err
	}
	s.start(owner, gatewayToken, conversationID, replyID, true)
	return nil
}

// before returns the messages that precede id, the history a reply answers.
func before(messages []domain.Message, id int64) []domain.Message {
	if index := slices.IndexFunc(messages, func(message domain.Message) bool { return message.ID == id }); index >= 0 {
		return messages[:index]
	}
	return messages
}

func find(messages []domain.Message, id int64) (domain.Message, bool) {
	if index := slices.IndexFunc(messages, func(message domain.Message) bool { return message.ID == id }); index >= 0 {
		return messages[index], true
	}
	return domain.Message{}, false
}

func offers(models []domain.Model, id string) bool {
	return slices.ContainsFunc(models, func(model domain.Model) bool { return model.ID == id })
}
