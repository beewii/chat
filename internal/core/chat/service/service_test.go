package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
)

var owner = domain.Owner{TenantID: "tenant", OrganizationID: "organization", UserID: "user"}

type fakeCatalog struct {
	models []domain.Model
	err    error
}

func (c fakeCatalog) ListModels(context.Context) ([]domain.Model, error) { return c.models, c.err }

// fakeCompleter sends deltas, then returns err.
type fakeCompleter struct {
	deltas []string
	err    error
	turns  []domain.Turn
	model  string
}

func (c *fakeCompleter) Stream(ctx context.Context, model string, turns []domain.Turn, onDelta func(string) error) error {
	c.model, c.turns = model, turns
	for _, delta := range c.deltas {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := onDelta(delta); err != nil {
			return err
		}
	}
	return c.err
}

type storedConversation struct {
	conversation domain.Conversation
	owner        domain.Owner
	messages     []domain.Message
	claimed      map[int64]string
}

// fakeStore keeps the store contract in memory.
type fakeStore struct {
	mu            sync.Mutex
	conversations map[string]*storedConversation
	nextID        int64
}

func newFakeStore() *fakeStore { return &fakeStore{conversations: map[string]*storedConversation{}} }

func (s *fakeStore) owned(owner domain.Owner, id string) (*storedConversation, error) {
	stored, ok := s.conversations[id]
	if !ok || stored.owner != owner {
		return nil, domain.ErrNotFound
	}
	return stored, nil
}

func (s *fakeStore) add(stored *storedConversation, role domain.Role, status domain.MessageStatus, content string) domain.Message {
	s.nextID++
	message := domain.Message{ID: s.nextID, Role: role, Status: status, Content: content}
	stored.messages = append(stored.messages, message)
	return message
}

func (s *fakeStore) CreateConversation(_ context.Context, owner domain.Owner, conversation domain.NewConversation, content string) (domain.Conversation, domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := fmt.Sprintf("conversation-%d", len(s.conversations)+1)
	stored := &storedConversation{conversation: domain.Conversation{ID: id, Title: conversation.Title, Model: conversation.Model}, owner: owner, claimed: map[int64]string{}}
	s.conversations[id] = stored
	s.add(stored, domain.RoleUser, domain.StatusComplete, content)
	return stored.conversation, s.add(stored, domain.RoleAssistant, domain.StatusPending, ""), nil
}

func (s *fakeStore) SubmitMessage(_ context.Context, owner domain.Owner, conversationID, content string) (domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return domain.Message{}, err
	}
	for _, message := range stored.messages {
		if message.Status == domain.StatusPending {
			return domain.Message{}, domain.ErrReplyInProgress
		}
	}
	s.add(stored, domain.RoleUser, domain.StatusComplete, content)
	return s.add(stored, domain.RoleAssistant, domain.StatusPending, ""), nil
}

func (s *fakeStore) ClaimReply(_ context.Context, owner domain.Owner, conversationID string, replyID int64, _ time.Duration) (domain.Conversation, []domain.Message, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return domain.Conversation{}, nil, "", err
	}
	for _, message := range stored.messages {
		if message.ID == replyID && message.Role == domain.RoleAssistant {
			token := ""
			if message.Status == domain.StatusPending && stored.claimed[replyID] == "" {
				token = fmt.Sprintf("claim-%d", replyID)
				stored.claimed[replyID] = token
			}
			return stored.conversation, append([]domain.Message(nil), stored.messages...), token, nil
		}
	}
	return domain.Conversation{}, nil, "", domain.ErrNotFound
}

func (s *fakeStore) FinishReply(_ context.Context, owner domain.Owner, conversationID string, replyID int64, token string, reply domain.Reply) (domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return domain.Message{}, err
	}
	for i, message := range stored.messages {
		if message.ID == replyID {
			if message.Status == domain.StatusPending && stored.claimed[replyID] == token {
				delete(stored.claimed, replyID)
				message.Status, message.Failure, message.Content = reply.Status, reply.Failure, reply.Content
				stored.messages[i] = message
			}
			return message, nil
		}
	}
	return domain.Message{}, domain.ErrNotFound
}

func (s *fakeStore) Conversation(_ context.Context, owner domain.Owner, conversationID string) (domain.Conversation, []domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return domain.Conversation{}, nil, err
	}
	return stored.conversation, append([]domain.Message(nil), stored.messages...), nil
}

func (s *fakeStore) ListConversations(_ context.Context, owner domain.Owner, limit int) ([]domain.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var conversations []domain.Conversation
	for _, stored := range s.conversations {
		if stored.owner == owner && len(conversations) < limit {
			conversations = append(conversations, stored.conversation)
		}
	}
	return conversations, nil
}

var models = []domain.Model{{ID: "acme/small", Name: "small"}, {ID: "acme/large", Name: "large"}}

func newService(completer *fakeCompleter, store *fakeStore, logs *bytes.Buffer) *Service {
	options := Options{DefaultModel: "acme/large", MaxMessageBytes: 64}
	if logs != nil {
		options.Logger = slog.New(slog.NewTextHandler(logs, nil))
	}
	return New(fakeCatalog{models: models}, completer, store, options)
}

func TestModelChoicePreselectsTheListedDefault(t *testing.T) {
	choice, err := newService(&fakeCompleter{}, newFakeStore(), nil).ModelChoice(context.Background())
	if err != nil || choice.Selected != "acme/large" || len(choice.Models) != 2 {
		t.Fatalf("choice = %+v, err = %v", choice, err)
	}

	unlisted := New(fakeCatalog{models: models}, &fakeCompleter{}, newFakeStore(), Options{DefaultModel: "acme/gone"})
	if choice, err := unlisted.ModelChoice(context.Background()); err != nil || choice.Selected != "acme/small" {
		t.Fatalf("unlisted default choice = %+v, err = %v", choice, err)
	}

	empty := New(fakeCatalog{}, &fakeCompleter{}, newFakeStore(), Options{})
	if _, err := empty.ModelChoice(context.Background()); !errors.Is(err, domain.ErrNoModels) {
		t.Fatalf("empty catalog error = %v", err)
	}

	down := New(fakeCatalog{err: domain.ErrGatewayUnavailable}, &fakeCompleter{}, newFakeStore(), Options{})
	if _, err := down.ModelChoice(context.Background()); !errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("unavailable catalog error = %v", err)
	}
}

func TestStartConversationValidatesMessageAndModel(t *testing.T) {
	service := newService(&fakeCompleter{}, newFakeStore(), nil)
	for _, content := range []string{"  ", strings.Repeat("a", 65), "\xff", "a\x00b"} {
		var validation *domain.ValidationError
		if _, _, err := service.StartConversation(context.Background(), owner, "acme/small", content); !errors.As(err, &validation) {
			t.Errorf("message %q error = %v, want a validation error", content, err)
		}
	}
	if _, _, err := service.StartConversation(context.Background(), owner, "acme/other", "Bonjour"); !errors.Is(err, domain.ErrUnknownModel) {
		t.Fatalf("unknown model error = %v", err)
	}

	conversation, reply, err := service.StartConversation(context.Background(), owner, "acme/small", "  Bonjour\n  le monde ")
	if err != nil {
		t.Fatal(err)
	}
	if conversation.Title != "Bonjour le monde" || conversation.Model != "acme/small" || reply.Status != domain.StatusPending {
		t.Fatalf("conversation = %+v, reply = %+v", conversation, reply)
	}
}

func TestGenerateReplySendsTheHistoryAndStoresTheReply(t *testing.T) {
	store := newFakeStore()
	completer := &fakeCompleter{deltas: []string{"Bon", "jour "}}
	service := newService(completer, store, nil)
	conversation, reply, err := service.StartConversation(context.Background(), owner, "acme/small", "Salut")
	if err != nil {
		t.Fatal(err)
	}
	var delivered []string
	final, err := service.GenerateReply(context.Background(), owner, conversation.ID, reply.ID, func(delta string) error {
		delivered = append(delivered, delta)
		return nil
	})
	if err != nil || final.Status != domain.StatusComplete || final.Content != "Bonjour" || strings.Join(delivered, "") != "Bonjour " {
		t.Fatalf("final = %+v, delivered = %q, err = %v", final, delivered, err)
	}
	if completer.model != "acme/small" || len(completer.turns) != 1 || completer.turns[0] != (domain.Turn{Role: domain.RoleUser, Content: "Salut"}) {
		t.Fatalf("model = %q, turns = %+v", completer.model, completer.turns)
	}

	if _, err := service.SendMessage(context.Background(), owner, conversation.ID, "Encore"); err != nil {
		t.Fatal(err)
	}
	_, messages, _ := store.Conversation(context.Background(), owner, conversation.ID)
	completer.deltas = []string{"Oui"}
	if _, err := service.GenerateReply(context.Background(), owner, conversation.ID, messages[3].ID, nil); err != nil {
		t.Fatal(err)
	}
	if len(completer.turns) != 3 || completer.turns[1] != (domain.Turn{Role: domain.RoleAssistant, Content: "Bonjour"}) {
		t.Fatalf("second turn history = %+v", completer.turns)
	}
}

func TestSendMessageIsRefusedWhileAReplyIsPending(t *testing.T) {
	service := newService(&fakeCompleter{}, newFakeStore(), nil)
	conversation, _, err := service.StartConversation(context.Background(), owner, "acme/small", "Salut")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SendMessage(context.Background(), owner, conversation.ID, "Encore"); !errors.Is(err, domain.ErrReplyInProgress) {
		t.Fatalf("error = %v", err)
	}
	stranger := domain.Owner{TenantID: "tenant", OrganizationID: "organization", UserID: "someone-else"}
	if _, _, err := service.Conversation(context.Background(), stranger, conversation.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger read error = %v", err)
	}
}

func TestGenerateReplyRecordsFailureKinds(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want domain.Failure
	}{
		{fmt.Errorf("%w: status 502", domain.ErrGatewayUnavailable), domain.FailureUnavailable},
		{fmt.Errorf("%w: status 401", domain.ErrGatewayRejected), domain.FailureRejected},
		{fmt.Errorf("%w: status 429", domain.ErrGatewayRateLimited), domain.FailureRateLimited},
		{fmt.Errorf("%w: status 404", domain.ErrModelUnavailable), domain.FailureModelUnavailable},
		{fmt.Errorf("%w: status 413", domain.ErrContextTooLong), domain.FailureContextTooLong},
		{nil, domain.FailureUnavailable},
	} {
		t.Run(string(tt.want), func(t *testing.T) {
			var logs bytes.Buffer
			completer := &fakeCompleter{deltas: []string{"partial"}, err: tt.err}
			if tt.err == nil {
				completer.deltas = []string{"  "}
			}
			service := newService(completer, newFakeStore(), &logs)
			conversation, reply, err := service.StartConversation(context.Background(), owner, "acme/small", "Question confidentielle")
			if err != nil {
				t.Fatal(err)
			}
			final, err := service.GenerateReply(context.Background(), owner, conversation.ID, reply.ID, nil)
			if err != nil || final.Status != domain.StatusFailed || final.Failure != tt.want {
				t.Fatalf("final = %+v, err = %v", final, err)
			}
			if strings.Contains(logs.String(), "confidentielle") || strings.Contains(logs.String(), "partial") {
				t.Fatalf("logs carry message content: %s", logs.String())
			}
		})
	}
}

func TestGenerateReplyStopsOnCancellationOrDeliveryFailure(t *testing.T) {
	store := newFakeStore()
	service := newService(&fakeCompleter{deltas: []string{"one ", "two"}}, store, nil)

	conversation, reply, _ := service.StartConversation(context.Background(), owner, "acme/small", "Salut")
	gone := errors.New("client gone")
	final, err := service.GenerateReply(context.Background(), owner, conversation.ID, reply.ID, func(string) error { return gone })
	if err != nil || final.Status != domain.StatusStopped || final.Content != "one " {
		t.Fatalf("delivery failure final = %+v, err = %v", final, err)
	}

	conversation, reply, _ = service.StartConversation(context.Background(), owner, "acme/small", "Salut")
	ctx, cancel := context.WithCancel(context.Background())
	final, err = service.GenerateReply(ctx, owner, conversation.ID, reply.ID, func(string) error { cancel(); return nil })
	if err != nil || final.Status != domain.StatusStopped || final.Content != "one " {
		t.Fatalf("cancelled final = %+v, err = %v", final, err)
	}
}

func TestGenerateReplyReturnsAReplyClaimedElsewhere(t *testing.T) {
	store := newFakeStore()
	completer := &fakeCompleter{deltas: []string{"Bonjour"}}
	service := newService(completer, store, nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "acme/small", "Salut")
	if _, err := service.GenerateReply(context.Background(), owner, conversation.ID, reply.ID, nil); err != nil {
		t.Fatal(err)
	}
	completer.deltas = []string{"Again"}
	final, err := service.GenerateReply(context.Background(), owner, conversation.ID, reply.ID, nil)
	if err != nil || final.Content != "Bonjour" {
		t.Fatalf("second generation = %+v, err = %v", final, err)
	}
	if _, err := service.GenerateReply(context.Background(), owner, conversation.ID, 999, nil); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown reply error = %v", err)
	}
}

func TestTitleFromKeepsEightyCharacters(t *testing.T) {
	title := domain.TitleFrom(strings.Repeat("é", 100))
	if len([]rune(title)) != 80 || !strings.HasSuffix(title, "...") {
		t.Fatalf("title = %q", title)
	}
}

func TestGenerateReplyDropsNULFromTheReply(t *testing.T) {
	var delivered strings.Builder
	service := newService(&fakeCompleter{deltas: []string{"Bon\x00", "jour"}}, newFakeStore(), nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "acme/small", "Salut")
	final, err := service.GenerateReply(context.Background(), owner, conversation.ID, reply.ID, func(delta string) error {
		delivered.WriteString(delta)
		return nil
	})
	if err != nil || final.Content != "Bonjour" || delivered.String() != "Bonjour" {
		t.Fatalf("final = %+v, delivered = %q, err = %v", final, delivered.String(), err)
	}
}

// A reply past the stored size limit is the gateway's answer cut short, not a
// gateway failure.
func TestGenerateReplyStopsAnOversizedReply(t *testing.T) {
	service := newService(&fakeCompleter{deltas: []string{"début ", strings.Repeat("a", domain.MaxReplyBytes)}}, newFakeStore(), nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "acme/small", "Salut")
	final, err := service.GenerateReply(context.Background(), owner, conversation.ID, reply.ID, nil)
	if err != nil || final.Status != domain.StatusStopped || final.Failure != domain.FailureNone || final.Content != "début " {
		t.Fatalf("final = %+v, err = %v", final.Status, err)
	}
}
