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

// collectionBudget bounds the reading of the RAG collections a member may
// read, binding included: the new conversation page reads them before it
// renders, and a start reads them again.
const collectionBudget = 3 * time.Second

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
	// gateway through the binding the control plane wrote for it to the
	// service GatewayService, with a token Credentials derives from the
	// member's session. Nil reaches the gateway configured for the whole
	// application.
	Gateways       driven.GatewayDirectory
	GatewayService string
	Credentials    driven.GatewayCredentials
	// RAG, with RAGService, lets a member link a new conversation to a RAG
	// collection they can read, reached through the tenant's binding to
	// RAGService with the member's token, under the same Gateways and
	// Credentials. It needs delegated mode; nil offers no collection.
	RAG        driven.RAG
	RAGService string
	// Quotas reads the member's own budget. It needs delegated mode, where
	// the gateway knows the member; nil reports no budget.
	Quotas driven.QuotaReader
	// Profiles reads what the gateway applies to each model; nil reads
	// nothing.
	Profiles driven.ModelProfiles
	// Pseudonymizer previews what the gateway's pseudonymizer replaces in a
	// message before it is sent, with the configuration of the message's
	// model, which Profiles reads; nil, or no Profiles, sends every message
	// at once.
	Pseudonymizer driven.Pseudonymizer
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

// access returns how a member of tenantID reaches the service serviceID with
// their session's gatewayToken. In delegated mode it fails with
// domain.ErrGatewayNotConfigured when the tenant has no binding to the
// service, with domain.ErrServiceSuspended when that binding is suspended,
// and with domain.ErrGatewayRejected when the session holds no token for the
// binding's audience, which a new sign-in fixes.
func (s *Service) access(ctx context.Context, tenantID, serviceID, gatewayToken string) (domain.GatewayAccess, error) {
	if s.options.Gateways == nil {
		return domain.GatewayAccess{}, nil
	}
	gateway, err := s.options.Gateways.Binding(ctx, tenantID, serviceID)
	if err != nil {
		return domain.GatewayAccess{}, fmt.Errorf("read %s binding: %w", serviceID, err)
	}
	if !gateway.Active {
		return domain.GatewayAccess{}, fmt.Errorf("%s binding: %w", serviceID, domain.ErrServiceSuspended)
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

// Collections lists the RAG collections the owner may read in their
// organization, reached with the member's gatewayToken within
// collectionBudget. It offers none, without an error, when the chat offers no
// collection or the tenant has no active RAG binding; it fails when RAG
// refuses the member's token or cannot answer, so the page can explain why
// none is offered.
func (s *Service) Collections(ctx context.Context, owner domain.Owner, gatewayToken string) ([]domain.Collection, error) {
	if s.options.RAG == nil || s.options.Gateways == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, collectionBudget)
	defer cancel()
	access, err := s.access(ctx, owner.TenantID, s.options.RAGService, gatewayToken)
	if errors.Is(err, domain.ErrGatewayNotConfigured) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	collections, err := s.options.RAG.ListCollections(ctx, access, owner.OrganizationID)
	if err != nil {
		return nil, err
	}
	return collections, nil
}

// collection is the collection collectionID among those the owner may read
// now, as RAG names it; domain.ErrUnknownCollection when it is not one of
// them. Any failure to read them is domain.ErrRAGUnavailable, a refused token
// included, so a start explains it as RAG's trouble, not the gateway's.
func (s *Service) collection(ctx context.Context, owner domain.Owner, gatewayToken, collectionID string) (*domain.Collection, error) {
	collections, err := s.Collections(ctx, owner, gatewayToken)
	if err != nil {
		return nil, fmt.Errorf("%w: list rag collections: %w", domain.ErrRAGUnavailable, err)
	}
	for _, collection := range collections {
		if collection.ID == collectionID {
			return &collection, nil
		}
	}
	return nil, domain.ErrUnknownCollection
}

// ModelChoice lists the models of the gateway of the owner's tenant, reached
// with the member's gatewayToken in delegated mode, and preselects the
// configured default when it is available, otherwise the first listed model.
// It adds the profile of each model it can read for the owner.
func (s *Service) ModelChoice(ctx context.Context, owner domain.Owner, gatewayToken string) (domain.ModelChoice, error) {
	models, err := s.listModels(ctx, owner.TenantID, gatewayToken)
	if err != nil {
		return domain.ModelChoice{}, fmt.Errorf("list chat models: %w", err)
	}
	if len(models) == 0 {
		return domain.ModelChoice{}, domain.ErrNoModels
	}
	choice := domain.ModelChoice{Models: models, Selected: models[0].ID, Profiles: s.profiles(ctx, owner, models)}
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
func (s *Service) profiles(ctx context.Context, owner domain.Owner, models []domain.Model) map[string]domain.ModelProfile {
	if s.options.Profiles == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, profileBudget)
	defer cancel()
	profiles := make(map[string]domain.ModelProfile, len(models))
	var failure error
	for _, model := range models {
		profile, err := s.options.Profiles.ModelProfile(ctx, owner, model.ID)
		if err != nil {
			if failure == nil {
				failure = err
			}
			continue
		}
		// The gateway passes a request through as typed when it cannot use a
		// pseudonymizer's configuration.
		if len(s.usable(profile.StepsOf(domain.PluginPseudonymizer))) < len(profile.StepsOf(domain.PluginPseudonymizer)) {
			profile.Exact = false
		}
		profiles[model.ID] = profile
	}
	if failure != nil {
		s.options.Logger.WarnContext(ctx, "read chat model profiles", "error", failure)
	}
	return profiles
}

func (s *Service) listModels(ctx context.Context, tenantID, gatewayToken string) ([]domain.Model, error) {
	access, err := s.access(ctx, tenantID, s.options.GatewayService, gatewayToken)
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
	access, err := s.access(ctx, owner.TenantID, s.options.GatewayService, gatewayToken)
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
// with the member's gatewayToken. A non-empty collectionID links the
// conversation to that RAG collection, which the member must be able to read
// now (domain.ErrUnknownCollection otherwise); an empty one never calls RAG.
// A message whose preview replaces a value is held for review instead, and
// returned with StatusReview.
func (s *Service) StartConversation(ctx context.Context, owner domain.Owner, gatewayToken, model, collectionID, content string, uploads []domain.Upload) (domain.Conversation, domain.Message, error) {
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
	// The collection is read again rather than taken from the form, so a
	// conversation links only a collection the member may read now, under
	// the name RAG gives it.
	var collection *domain.Collection
	if collectionID != "" {
		if collection, err = s.collection(ctx, owner, gatewayToken, collectionID); err != nil {
			return domain.Conversation{}, domain.Message{}, err
		}
	}
	// The preview takes the place of the reply, so a member previews no more
	// messages at once than replies generate; a held message gives it back.
	if err := s.reserve(owner); err != nil {
		return domain.Conversation{}, domain.Message{}, err
	}
	message := s.prepare(ctx, owner, model, nil, content, documents)
	conversation, stored, err := s.store.CreateConversation(ctx, owner, domain.NewConversation{Title: domain.TitleFrom(content), Model: model, Collection: collection}, message)
	if err != nil || message.Held {
		s.release(owner)
	}
	if err != nil {
		return domain.Conversation{}, domain.Message{}, fmt.Errorf("create conversation: %w", err)
	}
	if message.Held {
		return conversation, stored, nil
	}
	s.start(owner, gatewayToken, conversation.ID, stored.ID, true)
	return conversation, stored, nil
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

// SendMessage stores a member message addressed to model and to the RAG
// collection collectionID, empty for none, and a pending reply, which it
// returns while the reply generates with the member's gatewayToken. A choice
// that differs from the conversation's is checked as StartConversation
// checks it (domain.ErrUnknownModel, domain.ErrUnknownCollection); an empty
// model keeps the conversation's model and collection. A message whose
// preview replaces a value is held for review instead and returned with
// StatusReview, as StartConversation does. It is refused while the previous
// reply is pending or a message is held.
func (s *Service) SendMessage(ctx context.Context, owner domain.Owner, gatewayToken, conversationID, model, collectionID, content string, uploads []domain.Upload) (domain.Message, error) {
	content, err := domain.NormalizeMessage(content, s.options.MaxMessageBytes)
	if err != nil {
		return domain.Message{}, err
	}
	documents, err := s.extract(ctx, uploads)
	if err != nil {
		return domain.Message{}, err
	}
	// The message takes its place before the gateway or RAG is asked to
	// check its choice, so a member at the bound asks neither.
	if err := s.reserve(owner); err != nil {
		return domain.Message{}, err
	}
	// The conversation holds the choice the message starts from and the
	// history the preview detects the language on; it tells a message in
	// flight before the gateway or RAG is asked, and the store still guards
	// the race.
	conversation, history, err := s.store.Conversation(ctx, owner, conversationID)
	if err == nil {
		err = inFlight(history)
	}
	if err != nil {
		s.release(owner)
		return domain.Message{}, fmt.Errorf("read conversation: %w", err)
	}
	collection := conversation.Collection
	if model == "" {
		model = conversation.Model
	} else if collection, err = s.choose(ctx, owner, gatewayToken, conversation, model, collectionID); err != nil {
		s.release(owner)
		return domain.Message{}, err
	}
	message := s.prepare(ctx, owner, model, history, content, documents)
	message.Model, message.Collection = model, collection
	stored, err := s.store.SubmitMessage(ctx, owner, conversationID, message)
	if err != nil || message.Held {
		s.release(owner)
	}
	if err != nil {
		return domain.Message{}, fmt.Errorf("submit message: %w", err)
	}
	if message.Held {
		return stored, nil
	}
	s.start(owner, gatewayToken, conversationID, stored.ID, true)
	return stored, nil
}

// choose checks the choice of a message where it differs from the
// conversation's: a model the gateway lists now, under any of its names, and
// a collection the member may read now, under the name RAG gives it. The
// conversation's own choice is kept as it is: a model the gateway no longer
// serves fails the reply, as it always has.
func (s *Service) choose(ctx context.Context, owner domain.Owner, gatewayToken string, conversation domain.Conversation, model, collectionID string) (*domain.Collection, error) {
	if model != conversation.Model {
		models, err := s.listModels(ctx, owner.TenantID, gatewayToken)
		if err != nil {
			return nil, fmt.Errorf("list chat models: %w", err)
		}
		if !offers(models, model) {
			return nil, domain.ErrUnknownModel
		}
	}
	switch {
	case collectionID == "":
		return nil, nil
	case conversation.Collection != nil && conversation.Collection.ID == collectionID:
		return conversation.Collection, nil
	}
	return s.collection(ctx, owner, gatewayToken, collectionID)
}

// inFlight refuses a new message while the last one awaits its reply or its
// review.
func inFlight(messages []domain.Message) error {
	if len(messages) == 0 {
		return nil
	}
	switch messages[len(messages)-1].Status {
	case domain.StatusPending:
		return domain.ErrReplyInProgress
	case domain.StatusReview:
		return domain.ErrReviewPending
	}
	return nil
}

// previews reports whether messages are previewed before they are sent.
func (s *Service) previews() bool {
	return s.options.Pseudonymizer != nil && s.options.Profiles != nil
}

// usable keeps the pseudonymizer steps whose configuration the gateway can
// use.
func (s *Service) usable(steps []domain.PluginStep) []domain.PluginStep {
	if s.options.Pseudonymizer == nil {
		return steps
	}
	return slices.DeleteFunc(slices.Clone(steps), func(step domain.PluginStep) bool {
		return s.options.Pseudonymizer.Check(step.Config) != nil
	})
}

// prepare previews the pseudonymization the gateway applies to the message
// for model, with the configuration of its pseudonymizer steps: the content,
// then each document, on one session, so a value keeps its pseudonym across
// them. The texts stay as typed and read; the message is held with its
// previews only when they replace a value. A model without a usable
// pseudonymizer step, an unreadable profile or an engine error sends the
// message without a preview, and only the error is logged.
func (s *Service) prepare(ctx context.Context, owner domain.Owner, model string, history []domain.Message, content string, documents []domain.Document) domain.MemberMessage {
	message := domain.MemberMessage{Content: content, Documents: documents}
	if !s.previews() {
		return message
	}
	profileCtx, cancel := context.WithTimeout(ctx, profileBudget)
	profile, err := s.options.Profiles.ModelProfile(profileCtx, owner, model)
	cancel()
	if err != nil {
		s.options.Logger.WarnContext(ctx, "chat model profile unavailable; sending without preview", "model", model, "error", err)
		return message
	}
	steps := s.usable(profile.StepsOf(domain.PluginPseudonymizer))
	if len(steps) == 0 {
		return message
	}
	turns := domain.History(append(slices.Clone(history), domain.Message{Role: domain.RoleUser, Status: domain.StatusComplete, Content: content, Documents: documents}))
	sample := domain.DetectionSample(turns)

	result, err := s.options.Pseudonymizer.Pseudonymize(ctx, steps, sample, nil, content)
	if err != nil {
		s.options.Logger.WarnContext(ctx, "chat message pseudonymization preview failed; sending without preview", "model", model, "error", err)
		return message
	}
	previewed := domain.MemberMessage{Content: content, Replacements: result.Replacements, Documents: make([]domain.Document, len(documents))}
	if result.Text != content {
		previewed.Preview = result.Text
	}
	session := result.Session
	for i, document := range documents {
		result, err := s.options.Pseudonymizer.Pseudonymize(ctx, steps, sample, session, document.Text)
		if err != nil {
			s.options.Logger.WarnContext(ctx, "chat document pseudonymization preview failed; sending without preview", "model", model, "error", err)
			return message
		}
		if result.Text != document.Text {
			document.Preview = result.Text
		}
		session = result.Session
		previewed.Documents[i] = document
		previewed.Replacements = mergeReplacements(previewed.Replacements, result.Replacements)
	}
	if len(previewed.Replacements) == 0 {
		return message
	}
	previewed.Held = true
	return previewed
}

// mergeReplacements appends the replacements whose pseudonym is new, keeping
// the order of first appearance.
func mergeReplacements(replacements, more []domain.Replacement) []domain.Replacement {
	for _, replacement := range more {
		if !slices.ContainsFunc(replacements, func(known domain.Replacement) bool { return known.Replacement == replacement.Replacement }) {
			replacements = append(replacements, replacement)
		}
	}
	return replacements
}

// ConfirmMessage sends a held message as typed and returns its pending
// reply, which generates with the member's gatewayToken. It fails with
// domain.ErrNoReview when the message is no longer held.
func (s *Service) ConfirmMessage(ctx context.Context, owner domain.Owner, gatewayToken, conversationID string, messageID int64) (domain.Message, error) {
	if err := s.reserve(owner); err != nil {
		return domain.Message{}, err
	}
	reply, err := s.store.ConfirmMessage(ctx, owner, conversationID, messageID)
	if err != nil {
		s.release(owner)
		return domain.Message{}, fmt.Errorf("confirm message: %w", err)
	}
	s.start(owner, gatewayToken, conversationID, reply.ID, true)
	return reply, nil
}

// WithdrawMessage gives a held message back to edit, without sending it. It
// fails with domain.ErrNoReview when the message is no longer held.
func (s *Service) WithdrawMessage(ctx context.Context, owner domain.Owner, conversationID string, messageID int64) (domain.Draft, error) {
	draft, err := s.store.WithdrawMessage(ctx, owner, conversationID, messageID)
	if err != nil {
		return domain.Draft{}, fmt.Errorf("withdraw message: %w", err)
	}
	return draft, nil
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
