package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
)

var owner = domain.Owner{TenantID: "tenant", OrganizationID: "organization", UserID: "user"}

type fakeCatalog struct {
	models []domain.Model
	err    error
}

func (c fakeCatalog) ListModels(context.Context, domain.GatewayAccess) ([]domain.Model, error) {
	return c.models, c.err
}

// fakeCompleter sends deltas, then waits for hold when set, then returns err.
type fakeCompleter struct {
	mu     sync.Mutex
	served string
	deltas []string
	err    error
	hold   chan struct{}
	turns  []domain.Turn
	model  string
	access domain.GatewayAccess
	calls  int
}

func (c *fakeCompleter) Stream(ctx context.Context, access domain.GatewayAccess, model string, turns []domain.Turn, onDelta func(string) error) (string, error) {
	c.mu.Lock()
	c.access, c.model, c.turns, c.calls = access, model, turns, c.calls+1
	served, deltas, err, hold := c.served, c.deltas, c.err, c.hold
	c.mu.Unlock()
	for _, delta := range deltas {
		if err := onDelta(delta); err != nil {
			return served, err
		}
	}
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return served, ctx.Err()
		}
	}
	return served, err
}

func (c *fakeCompleter) set(deltas []string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deltas, c.err = deltas, err
}

func (c *fakeCompleter) sent() (string, []domain.Turn, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.model, c.turns, c.calls
}

type storedConversation struct {
	conversation domain.Conversation
	owner        domain.Owner
	messages     []domain.Message
	claimed      map[int64]string
	// stale marks claims whose lease expired, as an instance that vanished
	// leaves them: they can be claimed again.
	stale map[int64]bool
}

// fakeStore keeps the store contract in memory. claimGate, when set, holds
// ClaimReply until it is closed; claimErr fails it. beforeClaim runs once,
// at the start of the next ClaimReply. finishErr fails FinishReply.
type fakeStore struct {
	claimGate chan struct{}
	mu        sync.Mutex
	claimErr  error
	finishErr error
	// beforeDelete runs once, at the start of the next DeleteConversation;
	// deleteErr fails it.
	beforeDelete func()
	deleteErr    error
	// searched records the queries that reached the store.
	searched      []string
	beforeClaim   func()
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

func (s *fakeStore) CreateConversation(_ context.Context, owner domain.Owner, conversation domain.NewConversation, first domain.MemberMessage) (domain.Conversation, domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := fmt.Sprintf("conversation-%d", len(s.conversations)+1)
	stored := &storedConversation{conversation: domain.Conversation{ID: id, Title: conversation.Title, Model: conversation.Model, Collection: conversation.Collection}, owner: owner, claimed: map[int64]string{}}
	s.conversations[id] = stored
	first.Model, first.Collection = conversation.Model, conversation.Collection
	return stored.conversation, s.addTurn(stored, first), nil
}

func (s *fakeStore) SubmitMessage(_ context.Context, owner domain.Owner, conversationID string, message domain.MemberMessage) (domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return domain.Message{}, err
	}
	for _, message := range stored.messages {
		switch message.Status {
		case domain.StatusPending:
			return domain.Message{}, domain.ErrReplyInProgress
		case domain.StatusReview:
			return domain.Message{}, domain.ErrReviewPending
		}
	}
	return s.addTurn(stored, message), nil
}

// addTurn stores a member message and its pending reply, which it returns,
// or the held message alone.
func (s *fakeStore) addTurn(stored *storedConversation, message domain.MemberMessage) domain.Message {
	status := domain.StatusComplete
	if message.Held {
		status = domain.StatusReview
	}
	member := s.add(stored, domain.RoleUser, status, message.Content)
	last := &stored.messages[len(stored.messages)-1]
	last.Documents, last.Preview, last.Replacements = message.Documents, message.Preview, message.Replacements
	last.Model, last.Collection = message.Model, message.Collection
	stored.conversation.Model, stored.conversation.Collection = message.Model, message.Collection
	if message.Held {
		member.Documents, member.Preview, member.Replacements = last.Documents, last.Preview, last.Replacements
		member.Model, member.Collection = last.Model, last.Collection
		return member
	}
	return s.add(stored, domain.RoleAssistant, domain.StatusPending, "")
}

func (s *fakeStore) ConfirmMessage(_ context.Context, owner domain.Owner, conversationID string, messageID int64) (domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return domain.Message{}, err
	}
	i := slices.IndexFunc(stored.messages, func(message domain.Message) bool {
		return message.ID == messageID && message.Status == domain.StatusReview
	})
	if i < 0 {
		return domain.Message{}, domain.ErrNoReview
	}
	stored.messages[i].Status, stored.messages[i].Preview = domain.StatusComplete, ""
	for j := range stored.messages[i].Documents {
		stored.messages[i].Documents[j].Preview = ""
	}
	return s.add(stored, domain.RoleAssistant, domain.StatusPending, ""), nil
}

func (s *fakeStore) WithdrawMessage(_ context.Context, owner domain.Owner, conversationID string, messageID int64) (domain.Draft, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return domain.Draft{}, err
	}
	i := slices.IndexFunc(stored.messages, func(message domain.Message) bool {
		return message.ID == messageID && message.Status == domain.StatusReview
	})
	if i < 0 {
		return domain.Draft{}, domain.ErrNoReview
	}
	draft := domain.Draft{Content: stored.messages[i].Content, Model: stored.messages[i].Model, Collection: stored.messages[i].Collection}
	for _, document := range stored.messages[i].Documents {
		draft.Documents = append(draft.Documents, document.Name)
	}
	stored.messages = slices.Delete(stored.messages, i, i+1)
	if len(stored.messages) == 0 {
		delete(s.conversations, conversationID)
		draft.ConversationDeleted = true
	} else {
		stored.conversation.Model, stored.conversation.Collection = domain.ChoiceOf(stored.messages, stored.messages[len(stored.messages)-1].ID)
	}
	return draft, nil
}

func (s *fakeStore) ClaimReply(ctx context.Context, owner domain.Owner, conversationID string, replyID int64, _ time.Duration) (domain.Conversation, []domain.Message, string, error) {
	s.mu.Lock()
	beforeClaim := s.beforeClaim
	s.beforeClaim = nil
	s.mu.Unlock()
	if beforeClaim != nil {
		beforeClaim()
	}
	if s.claimGate != nil {
		select {
		case <-s.claimGate:
		case <-ctx.Done():
			return domain.Conversation{}, nil, "", ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimErr != nil {
		return domain.Conversation{}, nil, "", s.claimErr
	}
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return domain.Conversation{}, nil, "", err
	}
	for _, message := range stored.messages {
		if message.ID == replyID && message.Role == domain.RoleAssistant {
			token := ""
			if message.Status == domain.StatusPending && (stored.claimed[replyID] == "" || stored.stale[replyID]) {
				token = fmt.Sprintf("claim-%d", replyID)
				stored.claimed[replyID] = token
				delete(stored.stale, replyID)
			}
			return stored.conversation, append([]domain.Message(nil), stored.messages...), token, nil
		}
	}
	return domain.Conversation{}, nil, "", domain.ErrNotFound
}

func (s *fakeStore) FinishReply(_ context.Context, owner domain.Owner, conversationID string, replyID int64, token string, reply domain.Reply) (domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finishErr != nil {
		return domain.Message{}, s.finishErr
	}
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return domain.Message{}, err
	}
	for i, message := range stored.messages {
		if message.ID == replyID {
			if message.Status == domain.StatusPending && stored.claimed[replyID] == token {
				delete(stored.claimed, replyID)
				message.Status, message.Failure, message.Content, message.Citations, message.ServedModel = reply.Status, reply.Failure, reply.Content, reply.Citations, reply.ServedModel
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

func (s *fakeStore) SearchConversations(_ context.Context, owner domain.Owner, query string, limit int) ([]domain.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.searched = append(s.searched, query)
	var conversations []domain.Conversation
	for _, stored := range s.conversations {
		if stored.owner == owner && len(conversations) < limit && strings.Contains(strings.ToLower(stored.conversation.Title), strings.ToLower(query)) {
			conversations = append(conversations, stored.conversation)
		}
	}
	return conversations, nil
}

func (s *fakeStore) RenameConversation(_ context.Context, owner domain.Owner, conversationID, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return err
	}
	stored.conversation.Title = title
	return nil
}

func (s *fakeStore) DeleteConversation(_ context.Context, owner domain.Owner, conversationID string) error {
	s.mu.Lock()
	beforeDelete := s.beforeDelete
	s.beforeDelete = nil
	s.mu.Unlock()
	if beforeDelete != nil {
		beforeDelete()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	if _, err := s.owned(owner, conversationID); err != nil {
		return err
	}
	delete(s.conversations, conversationID)
	return nil
}

var models = []domain.Model{{ID: "acme/small", Name: "small"}, {ID: "acme/large", Name: "large"}}

func (s *fakeStore) RegenerateReply(_ context.Context, owner domain.Owner, conversationID string, replyID int64) (domain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.owned(owner, conversationID)
	if err != nil {
		return domain.Message{}, err
	}
	last := stored.messages[len(stored.messages)-1]
	switch {
	case last.Status == domain.StatusPending:
		return domain.Message{}, domain.ErrReplyInProgress
	case last.ID != replyID || last.Role != domain.RoleAssistant:
		return domain.Message{}, domain.ErrNotLatestReply
	}
	stored.messages = stored.messages[:len(stored.messages)-1]
	return s.add(stored, domain.RoleAssistant, domain.StatusPending, ""), nil
}

func newService(t *testing.T, completer *fakeCompleter, store *fakeStore, logs *bytes.Buffer) *Service {
	t.Helper()
	options := Options{DefaultModel: "acme/large", MaxMessageBytes: 64, TextExtractor: fakeExtractor{}, MaxDocumentTextBytes: 64}
	if logs != nil {
		options.Logger = slog.New(slog.NewTextHandler(logs, nil))
	}
	service := New(fakeCatalog{models: models}, completer, store, options)
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	return service
}

// follow waits for the reply's final state and the text delivered meanwhile.
func follow(t *testing.T, service *Service, conversationID string, replyID int64) (domain.Message, string) {
	t.Helper()
	var delivered strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	final, err := service.FollowReply(ctx, owner, "", conversationID, replyID, func(delta string) error {
		delivered.WriteString(delta)
		return nil
	})
	if err != nil {
		t.Fatalf("FollowReply() error = %v", err)
	}
	return final, delivered.String()
}

// followHeld follows a reply held by hold, releases it once its first text
// arrived, and returns its final state and the text delivered.
func followHeld(t *testing.T, service *Service, conversationID string, replyID int64, hold chan struct{}) (domain.Message, string) {
	t.Helper()
	var once sync.Once
	var delivered strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	final, err := service.FollowReply(ctx, owner, "", conversationID, replyID, func(delta string) error {
		delivered.WriteString(delta)
		once.Do(func() { close(hold) })
		return nil
	})
	if err != nil {
		t.Fatalf("FollowReply() error = %v", err)
	}
	return final, delivered.String()
}

func TestModelChoicePreselectsTheListedDefault(t *testing.T) {
	choice, err := newService(t, &fakeCompleter{}, newFakeStore(), nil).ModelChoice(context.Background(), owner, "")
	if err != nil || choice.Selected != "acme/large" || len(choice.Models) != 2 {
		t.Fatalf("choice = %+v, err = %v", choice, err)
	}

	unlisted := New(fakeCatalog{models: models}, &fakeCompleter{}, newFakeStore(), Options{DefaultModel: "acme/gone"})
	if choice, err := unlisted.ModelChoice(context.Background(), owner, ""); err != nil || choice.Selected != "acme/small" {
		t.Fatalf("unlisted default choice = %+v, err = %v", choice, err)
	}

	empty := New(fakeCatalog{}, &fakeCompleter{}, newFakeStore(), Options{})
	if _, err := empty.ModelChoice(context.Background(), owner, ""); !errors.Is(err, domain.ErrNoModels) {
		t.Fatalf("empty catalog error = %v", err)
	}

	down := New(fakeCatalog{err: domain.ErrGatewayUnavailable}, &fakeCompleter{}, newFakeStore(), Options{})
	if _, err := down.ModelChoice(context.Background(), owner, ""); !errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("unavailable catalog error = %v", err)
	}
}

// fakeProfiles pseudonymizes acme/large, and cannot read acme/small.
type fakeProfiles struct{ owners []domain.Owner }

func (p *fakeProfiles) ModelProfile(_ context.Context, owner domain.Owner, model string) (domain.ModelProfile, error) {
	p.owners = append(p.owners, owner)
	if model == "acme/small" {
		return domain.ModelProfile{}, fmt.Errorf("%w: status 503: unknown", domain.ErrProfileUnavailable)
	}
	return domain.ModelProfile{Steps: []domain.PluginStep{{Plugin: domain.PluginPseudonymizer, Config: []byte("{}")}}, Exact: true}, nil
}

func TestModelChoiceReadsTheProfilesItCan(t *testing.T) {
	if choice, err := newService(t, &fakeCompleter{}, newFakeStore(), nil).ModelChoice(context.Background(), owner, ""); err != nil || choice.Profiles != nil {
		t.Fatalf("choice without profiles = %+v, %v, want nil profiles", choice, err)
	}

	var logs bytes.Buffer
	profiles := &fakeProfiles{}
	service := New(fakeCatalog{models: models}, &fakeCompleter{}, newFakeStore(), Options{Profiles: profiles, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	choice, err := service.ModelChoice(context.Background(), owner, "")
	if err != nil {
		t.Fatalf("ModelChoice() error = %v", err)
	}
	if _, ok := choice.Profiles["acme/small"]; ok || len(choice.Profiles["acme/large"].StepsOf(domain.PluginPseudonymizer)) != 1 {
		t.Errorf("profiles = %+v, want acme/large only", choice.Profiles)
	}
	if !slices.Equal(profiles.owners, []domain.Owner{owner, owner}) {
		t.Errorf("profiles read for owners %v, want the member's", profiles.owners)
	}
	if !strings.Contains(logs.String(), "read chat model profiles") || strings.Count(logs.String(), "\n") != 1 {
		t.Errorf("logs = %q, want one warning", logs.String())
	}
}

func TestStartConversationValidatesMessageAndModel(t *testing.T) {
	service := newService(t, &fakeCompleter{deltas: []string{"ok"}}, newFakeStore(), nil)
	for _, content := range []string{"  ", strings.Repeat("a", 65), "\xff", "a\x00b"} {
		var validation *domain.ValidationError
		if _, _, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", content, nil); !errors.As(err, &validation) {
			t.Errorf("message %q error = %v, want a validation error", content, err)
		}
	}
	if _, _, err := service.StartConversation(context.Background(), owner, "", "acme/other", "", "Bonjour", nil); !errors.Is(err, domain.ErrUnknownModel) {
		t.Fatalf("unknown model error = %v", err)
	}

	conversation, reply, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "  Bonjour\n  le monde ", nil)
	if err != nil {
		t.Fatal(err)
	}
	if conversation.Title != "Bonjour le monde" || conversation.Model != "acme/small" || reply.Status != domain.StatusPending {
		t.Fatalf("conversation = %+v, reply = %+v", conversation, reply)
	}
}

func TestRepliesGenerateInTheBackgroundAndKeepTheHistory(t *testing.T) {
	store := newFakeStore()
	hold := make(chan struct{})
	completer := &fakeCompleter{deltas: []string{"Bon", "jour "}, hold: hold}
	service := newService(t, completer, store, nil)
	conversation, reply, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	if err != nil {
		t.Fatal(err)
	}
	final, delivered := followHeld(t, service, conversation.ID, reply.ID, hold)
	if final.Status != domain.StatusComplete || final.Content != "Bonjour" || delivered != "Bonjour " {
		t.Fatalf("final = %+v, delivered = %q", final, delivered)
	}
	if model, turns, _ := completer.sent(); model != "acme/small" || len(turns) != 1 || turns[0] != (domain.Turn{Role: domain.RoleUser, Content: "Salut"}) {
		t.Fatalf("model = %q, turns = %+v", model, turns)
	}

	completer.mu.Lock()
	completer.hold = nil
	completer.mu.Unlock()
	completer.set([]string{"Oui"}, nil)
	next, err := service.SendMessage(context.Background(), owner, "", conversation.ID, "", "", "Encore", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, next.ID)
	if _, turns, _ := completer.sent(); len(turns) != 3 || turns[1] != (domain.Turn{Role: domain.RoleAssistant, Content: "Bonjour"}) {
		t.Fatalf("second turn history = %+v", turns)
	}

	// A finished reply is returned at once to a late follower, without a new
	// generation.
	_, _, calls := completer.sent()
	if again, delivered := follow(t, service, conversation.ID, next.ID); again.Content != "Oui" || delivered != "" {
		t.Fatalf("late follower = %+v, %q", again, delivered)
	}
	if _, _, after := completer.sent(); after != calls {
		t.Fatalf("a finished reply was generated again")
	}
}

func TestFollowersJoinARunningReply(t *testing.T) {
	hold := make(chan struct{})
	service := newService(t, &fakeCompleter{deltas: []string{"Déjà ", "là"}, hold: hold}, newFakeStore(), nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)

	// A follower that leaves does not stop the reply.
	ctx, cancel := context.WithCancel(context.Background())
	seen := make(chan string, 4)
	go func() {
		_, _ = service.FollowReply(ctx, owner, "", conversation.ID, reply.ID, func(delta string) error {
			seen <- delta
			return nil
		})
	}()
	var early strings.Builder
	for early.Len() < len("Déjà là") {
		early.WriteString(<-seen)
	}
	cancel()

	stranger := domain.Owner{TenantID: "tenant", OrganizationID: "organization", UserID: "someone-else"}
	if _, err := service.FollowReply(context.Background(), stranger, "", conversation.ID, reply.ID, func(string) error { return nil }); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger follow error = %v", err)
	}

	close(hold)
	final, delivered := follow(t, service, conversation.ID, reply.ID)
	if early.String() != "Déjà là" || final.Status != domain.StatusComplete || final.Content != "Déjà là" || (delivered != "" && delivered != "Déjà là") {
		t.Fatalf("early = %q, final = %+v, delivered = %q", early.String(), final, delivered)
	}
}

func TestStopKeepsThePartialReply(t *testing.T) {
	store := newFakeStore()
	completer := &fakeCompleter{deltas: []string{"Une partie"}, hold: make(chan struct{})}
	service := newService(t, completer, store, nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	waitFor(t, func() bool { return service.activeContent(conversation.ID, reply.ID) == "Une partie" })
	if err := service.Stop(context.Background(), owner, conversation.ID, reply.ID); err != nil {
		t.Fatal(err)
	}
	// Stop returns once the stopped reply is stored.
	if _, messages, _ := store.Conversation(context.Background(), owner, conversation.ID); messages[1].Status != domain.StatusStopped || messages[1].Content != "Une partie" {
		t.Fatalf("stored reply = %+v", messages[1])
	}
	final, _ := follow(t, service, conversation.ID, reply.ID)
	if final.Status != domain.StatusStopped || final.Content != "Une partie" {
		t.Fatalf("stopped reply = %+v", final)
	}

	// A pending reply nobody generates is stopped in the store, unclaimed or
	// claimed by an instance that vanished.
	for _, claim := range []string{"", "vanished"} {
		pending, err := store.SubmitMessage(context.Background(), owner, conversation.ID, domain.MemberMessage{Content: "Orphelin"})
		if err != nil {
			t.Fatal(err)
		}
		if claim != "" {
			store.mu.Lock()
			stored := store.conversations[conversation.ID]
			stored.claimed[pending.ID], stored.stale = claim, map[int64]bool{pending.ID: true}
			store.mu.Unlock()
		}
		if err := service.Stop(context.Background(), owner, conversation.ID, pending.ID); err != nil {
			t.Fatal(err)
		}
		if _, messages, _ := store.Conversation(context.Background(), owner, conversation.ID); messages[len(messages)-1].Status != domain.StatusStopped {
			t.Fatalf("orphan reply claimed by %q = %+v", claim, messages[len(messages)-1])
		}
	}
	if _, _, calls := completer.sent(); calls != 1 {
		t.Fatalf("the gateway was asked %d times", calls)
	}
}

// A Stop whose reply could not be stored as stopped fails: the reply stays
// pending, and its next follower would generate it again.
func TestStopFailsWhenTheStoppedReplyIsNotStored(t *testing.T) {
	store := newFakeStore()
	service := newService(t, &fakeCompleter{deltas: []string{"Une partie"}, hold: make(chan struct{})}, store, nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	waitFor(t, func() bool { return service.activeContent(conversation.ID, reply.ID) == "Une partie" })
	unavailable := errors.New("database unavailable")
	store.mu.Lock()
	store.finishErr = unavailable
	store.mu.Unlock()
	if err := service.Stop(context.Background(), owner, conversation.ID, reply.ID); !errors.Is(err, unavailable) {
		t.Fatalf("Stop error = %v, want %v", err, unavailable)
	}
}

func TestCloseStopsRunningReplies(t *testing.T) {
	store := newFakeStore()
	service := New(fakeCatalog{models: models}, &fakeCompleter{deltas: []string{"Coupé"}, hold: make(chan struct{})}, store, Options{MaxMessageBytes: 64})
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	waitFor(t, func() bool { return service.activeContent(conversation.ID, reply.ID) == "Coupé" })
	if err := service.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, messages, _ := store.Conversation(context.Background(), owner, conversation.ID)
	if final := messages[len(messages)-1]; final.Status != domain.StatusStopped || final.Content != "Coupé" {
		t.Fatalf("reply after Close = %+v", final)
	}
	if _, err := service.FollowReply(context.Background(), owner, "", conversation.ID, reply.ID+100, func(string) error { return nil }); !errors.Is(err, errClosed) {
		t.Fatalf("follow after Close error = %v", err)
	}
}

func TestRegenerateReplyAnswersTheSameHistory(t *testing.T) {
	completer := &fakeCompleter{deltas: []string{"Premier"}}
	service := newService(t, completer, newFakeStore(), nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	follow(t, service, conversation.ID, reply.ID)

	completer.set([]string{"Second"}, nil)
	regenerated, err := service.RegenerateReply(context.Background(), owner, "", conversation.ID, reply.ID)
	if err != nil || regenerated.ID == reply.ID || regenerated.Status != domain.StatusPending {
		t.Fatalf("regenerated = %+v, err = %v", regenerated, err)
	}
	if final, _ := follow(t, service, conversation.ID, regenerated.ID); final.Content != "Second" {
		t.Fatalf("final = %+v", final)
	}
	if _, turns, _ := completer.sent(); len(turns) != 1 {
		t.Fatalf("regenerated history = %+v", turns)
	}
	if _, err := service.RegenerateReply(context.Background(), owner, "", conversation.ID, reply.ID); !errors.Is(err, domain.ErrNotLatestReply) {
		t.Fatalf("regenerating the replaced reply error = %v", err)
	}
	if _, err := service.RegenerateReply(context.Background(), owner, "", conversation.ID, reply.ID-1); !errors.Is(err, domain.ErrNotLatestReply) {
		t.Fatalf("regenerating a member message error = %v", err)
	}
}

func TestSendMessageIsRefusedWhileAReplyIsPending(t *testing.T) {
	service := newService(t, &fakeCompleter{hold: make(chan struct{})}, newFakeStore(), nil)
	conversation, _, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SendMessage(context.Background(), owner, "", conversation.ID, "", "", "Encore", nil); !errors.Is(err, domain.ErrReplyInProgress) {
		t.Fatalf("error = %v", err)
	}
	stranger := domain.Owner{TenantID: "tenant", OrganizationID: "organization", UserID: "someone-else"}
	if _, _, err := service.Conversation(context.Background(), stranger, conversation.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger read error = %v", err)
	}
}

func TestRepliesRecordFailureKinds(t *testing.T) {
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
			service := newService(t, completer, newFakeStore(), &logs)
			conversation, reply, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Question confidentielle", nil)
			if err != nil {
				t.Fatal(err)
			}
			final, _ := follow(t, service, conversation.ID, reply.ID)
			if final.Status != domain.StatusFailed || final.Failure != tt.want {
				t.Fatalf("final = %+v", final)
			}
			_ = service.Close(context.Background())
			if strings.Contains(logs.String(), "confidentielle") || strings.Contains(logs.String(), "partial") {
				t.Fatalf("logs carry message content: %s", logs.String())
			}
		})
	}
}

func TestTitleFromKeepsEightyCharacters(t *testing.T) {
	title := domain.TitleFrom(strings.Repeat("é", 100))
	if len([]rune(title)) != 80 || !strings.HasSuffix(title, "...") {
		t.Fatalf("title = %q", title)
	}
}

func TestRepliesDropNUL(t *testing.T) {
	hold := make(chan struct{})
	service := newService(t, &fakeCompleter{deltas: []string{"Bon\x00", "jour"}, hold: hold}, newFakeStore(), nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	if final, delivered := followHeld(t, service, conversation.ID, reply.ID, hold); final.Content != "Bonjour" || delivered != "Bonjour" {
		t.Fatalf("final = %+v, delivered = %q", final, delivered)
	}
}

// A reply past the stored size limit is the gateway's answer cut short, not a
// gateway failure.
func TestOversizedRepliesAreStopped(t *testing.T) {
	service := newService(t, &fakeCompleter{deltas: []string{"début ", strings.Repeat("a", domain.MaxReplyBytes)}}, newFakeStore(), nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	if final, _ := follow(t, service, conversation.ID, reply.ID); final.Status != domain.StatusStopped || final.Failure != domain.FailureNone || final.Content != "début " {
		t.Fatalf("final = %+v", final.Status)
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// activeStopped reports that a reply this process generates was asked to
// stop.
func (s *Service) activeStopped(conversationID string, replyID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	active, ok := s.active[replyKey{owner: owner, conversationID: conversationID, replyID: replyID}]
	return ok && active.ctx.Err() != nil
}

// activeContent is the text generated so far by a reply this process
// generates, empty when it is not generating.
func (s *Service) activeContent(conversationID string, replyID int64) string {
	s.mu.Lock()
	active, ok := s.active[replyKey{owner: owner, conversationID: conversationID, replyID: replyID}]
	s.mu.Unlock()
	if !ok {
		return ""
	}
	active.mu.Lock()
	defer active.mu.Unlock()
	return active.content.String()
}

// A Stop that lands while the reply is still being claimed stops it: the
// claim completes, then the reply is stored as stopped instead of left
// pending for the next follower to generate again.
func TestStopDuringTheClaimStopsTheReply(t *testing.T) {
	store := newFakeStore()
	store.claimGate = make(chan struct{})
	completer := &fakeCompleter{deltas: []string{"Ne doit pas venir"}}
	service := newService(t, completer, store, nil)
	conversation, reply, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Stop returns once the reply is stored, so the claim is let through
	// after the Stop lands.
	stopped := make(chan error, 1)
	go func() { stopped <- service.Stop(context.Background(), owner, conversation.ID, reply.ID) }()
	waitFor(t, func() bool { return service.activeStopped(conversation.ID, reply.ID) })
	close(store.claimGate)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	final, _ := follow(t, service, conversation.ID, reply.ID)
	if final.Status != domain.StatusStopped || final.Content != "" {
		t.Fatalf("final = %+v", final)
	}
	if _, _, calls := completer.sent(); calls > 1 {
		t.Fatalf("the stopped reply was generated %d times", calls)
	}
}

// A Stop that ends the wait for a reply another instance holds leaves the
// reply pending: its follower gets no final state to render.
func TestStoppedWaitForAnotherInstanceIsNoFinalState(t *testing.T) {
	store := newFakeStore()
	var logs bytes.Buffer
	service := newService(t, &fakeCompleter{deltas: []string{"Bonjour"}}, store, &logs)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	follow(t, service, conversation.ID, reply.ID)
	pending, err := store.SubmitMessage(context.Background(), owner, conversation.ID, domain.MemberMessage{Content: "Encore"})
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.conversations[conversation.ID].claimed[pending.ID] = "elsewhere"
	store.mu.Unlock()

	followed := make(chan error, 1)
	go func() {
		_, err := service.FollowReply(context.Background(), owner, "", conversation.ID, pending.ID, func(string) error { return nil })
		followed <- err
	}()
	key := replyKey{owner: owner, conversationID: conversation.ID, replyID: pending.ID}
	waitFor(t, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		_, ok := service.active[key]
		return ok
	})
	if err := service.Stop(context.Background(), owner, conversation.ID, pending.ID); err != nil {
		t.Fatal(err)
	}
	if err := <-followed; !errors.Is(err, domain.ErrReplyInProgress) {
		t.Fatalf("follow error = %v", err)
	}
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("logs = %s", logs.String())
	}
}

func TestAMemberFollowsABoundedNumberOfReplies(t *testing.T) {
	hold := make(chan struct{})
	service := newService(t, &fakeCompleter{deltas: []string{"Long"}, hold: hold}, newFakeStore(), nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	ctx, cancel := context.WithCancel(context.Background())
	var followers sync.WaitGroup
	for range maxFollowsPerOwner {
		followers.Go(func() {
			_, _ = service.FollowReply(ctx, owner, "", conversation.ID, reply.ID, func(string) error { return nil })
		})
	}
	follows := func() int {
		service.mu.Lock()
		defer service.mu.Unlock()
		return service.follows[owner]
	}
	waitFor(t, func() bool { return follows() == maxFollowsPerOwner })
	if _, err := service.FollowReply(context.Background(), owner, "", conversation.ID, reply.ID, func(string) error { return nil }); !errors.Is(err, domain.ErrTooManyFollows) {
		t.Fatalf("follow beyond the bound error = %v", err)
	}
	stranger := domain.Owner{TenantID: "tenant", OrganizationID: "organization", UserID: "someone-else"}
	if _, err := service.FollowReply(context.Background(), stranger, "", conversation.ID, reply.ID, func(string) error { return nil }); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another member's follow error = %v", err)
	}

	// Followers that leave free their place.
	cancel()
	followers.Wait()
	close(hold)
	if final, _ := follow(t, service, conversation.ID, reply.ID); final.Status != domain.StatusComplete {
		t.Fatalf("final = %+v", final)
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if len(service.follows) != 0 {
		t.Fatalf("follows = %v", service.follows)
	}
}

// A store that refuses the claim fails the generation before the gateway is
// asked, and every follower learns it.
func TestRefusedClaimFailsTheFollowersWithoutAskingTheGateway(t *testing.T) {
	store := newFakeStore()
	unavailable := errors.New("database unavailable")
	store.claimErr = unavailable
	completer := &fakeCompleter{deltas: []string{"Ne doit pas venir"}}
	service := newService(t, completer, store, nil)
	conversation, reply, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.FollowReply(context.Background(), owner, "", conversation.ID, reply.ID, func(string) error { return nil })
	if !errors.Is(err, unavailable) {
		t.Fatalf("follow error = %v", err)
	}
	if _, _, calls := completer.sent(); calls != 0 {
		t.Fatalf("the gateway was asked %d times", calls)
	}
}

// Close stops waiting at its context's end: a reply still being stored is
// left to its lease.
func TestCloseWaitsNoLongerThanItsContext(t *testing.T) {
	store := newFakeStore()
	store.claimGate = make(chan struct{})
	service := newService(t, &fakeCompleter{deltas: []string{"Salut"}}, store, nil)
	t.Cleanup(func() { close(store.claimGate) })
	if _, _, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := service.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close error = %v", err)
	}
	// The claim still running is cancelled with the wait.
	waitFor(t, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return len(service.active) == 0
	})
}

func TestAMemberGeneratesABoundedNumberOfReplies(t *testing.T) {
	completer := &fakeCompleter{deltas: []string{"Réponse"}}
	store := newFakeStore()
	service := newService(t, completer, store, nil)
	first, firstReply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	follow(t, service, first.ID, firstReply.ID)

	hold := make(chan struct{})
	completer.mu.Lock()
	completer.hold = hold
	completer.mu.Unlock()
	type generating struct {
		conversationID string
		replyID        int64
	}
	var held []generating
	for range MaxConcurrentReplies {
		conversation, reply, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Encore", nil)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, generating{conversation.ID, reply.ID})
	}

	// Nothing is stored for a refused reply.
	if _, _, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "De trop", nil); !errors.Is(err, domain.ErrTooManyReplies) {
		t.Fatalf("start error = %v", err)
	}
	if conversations, _ := store.ListConversations(context.Background(), owner, 50); len(conversations) != MaxConcurrentReplies+1 {
		t.Fatalf("conversations = %d", len(conversations))
	}
	if _, err := service.SendMessage(context.Background(), owner, "", first.ID, "", "", "De trop", nil); !errors.Is(err, domain.ErrTooManyReplies) {
		t.Fatalf("send error = %v", err)
	}
	if _, err := service.RegenerateReply(context.Background(), owner, "", first.ID, firstReply.ID); !errors.Is(err, domain.ErrTooManyReplies) {
		t.Fatalf("regenerate error = %v", err)
	}
	stranger := domain.Owner{TenantID: "tenant", OrganizationID: "organization", UserID: "someone-else"}
	if _, _, err := service.StartConversation(context.Background(), stranger, "", "acme/small", "", "Bonjour", nil); err != nil {
		t.Fatalf("another member's start error = %v", err)
	}

	// A pending reply whose generation vanished waits for a free place.
	pending, err := store.SubmitMessage(context.Background(), owner, first.ID, domain.MemberMessage{Content: "En attente"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.FollowReply(context.Background(), owner, "", first.ID, pending.ID, func(string) error { return nil }); !errors.Is(err, domain.ErrTooManyReplies) {
		t.Fatalf("follow error = %v", err)
	}
	if err := service.ResumeReply(context.Background(), owner, "", first.ID, pending.ID); !errors.Is(err, domain.ErrTooManyReplies) {
		t.Fatalf("resume error = %v", err)
	}

	close(hold)
	for _, reply := range held {
		follow(t, service, reply.conversationID, reply.replyID)
	}
	if final, _ := follow(t, service, first.ID, pending.ID); final.Status != domain.StatusComplete {
		t.Fatalf("resumed reply = %+v", final)
	}
}

// Concurrent requests cannot pass the bound together: each reply stored
// holds a place, and every one of them generates.
func TestConcurrentRepliesBeyondTheBoundAreRefused(t *testing.T) {
	hold := make(chan struct{})
	store := newFakeStore()
	service := newService(t, &fakeCompleter{deltas: []string{"Réponse"}, hold: hold}, store, nil)
	var requests sync.WaitGroup
	var refusals atomic.Int32
	for range 3 * MaxConcurrentReplies {
		requests.Go(func() {
			if _, _, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil); errors.Is(err, domain.ErrTooManyReplies) {
				refusals.Add(1)
			} else if err != nil {
				t.Error(err)
			}
		})
	}
	requests.Wait()
	conversations, _ := store.ListConversations(context.Background(), owner, 50)
	service.mu.Lock()
	generating, places := len(service.active), service.generations[owner]
	service.mu.Unlock()
	if len(conversations) != MaxConcurrentReplies || refusals.Load() != 2*MaxConcurrentReplies || generating != MaxConcurrentReplies || places != MaxConcurrentReplies {
		t.Fatalf("stored = %d, refused = %d, generating = %d, places = %d", len(conversations), refusals.Load(), generating, places)
	}
	close(hold)
	waitFor(t, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return len(service.generations) == 0
	})
}

// A generation of this process that claims the reply just before Stop tries
// to is stopped as well.
func TestStopReachesAGenerationThatClaimedTheReplyMeanwhile(t *testing.T) {
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	store := newFakeStore()
	completer := &fakeCompleter{deltas: []string{"Bonjour"}}
	service := newService(t, completer, store, nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	follow(t, service, conversation.ID, reply.ID)
	pending, err := store.SubmitMessage(context.Background(), owner, conversation.ID, domain.MemberMessage{Content: "Encore"})
	if err != nil {
		t.Fatal(err)
	}
	completer.mu.Lock()
	completer.deltas, completer.hold = []string{"Début"}, hold
	completer.mu.Unlock()

	followed := make(chan domain.Message, 1)
	store.beforeClaim = func() {
		go func() {
			final, _ := service.FollowReply(context.Background(), owner, "", conversation.ID, pending.ID, func(string) error { return nil })
			followed <- final
		}()
		waitFor(t, func() bool {
			store.mu.Lock()
			defer store.mu.Unlock()
			return store.conversations[conversation.ID].claimed[pending.ID] != ""
		})
	}
	if err := service.Stop(context.Background(), owner, conversation.ID, pending.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case final := <-followed:
		if final.Status != domain.StatusStopped {
			t.Fatalf("final = %+v", final)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the reply kept generating after Stop")
	}
}

func TestRenameConversationNormalizesTheTitle(t *testing.T) {
	store := newFakeStore()
	service := newService(t, &fakeCompleter{deltas: []string{"Bonjour"}}, store, nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	follow(t, service, conversation.ID, reply.ID)

	if err := service.RenameConversation(context.Background(), owner, conversation.ID, "  Projet \n  été  "); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := store.Conversation(context.Background(), owner, conversation.ID); got.Title != "Projet été" {
		t.Fatalf("title = %q", got.Title)
	}
	for title, message := range map[string]string{
		"   ":                   "must not be empty",
		strings.Repeat("é", 81): "must be at most 80 characters",
		"bad\xff":               "must be valid text",
		"a\x00b":                "must be valid text",
	} {
		var validation *domain.ValidationError
		if err := service.RenameConversation(context.Background(), owner, conversation.ID, title); !errors.As(err, &validation) || validation.Message != message {
			t.Errorf("RenameConversation(%q) error = %v, want %q", title, err, message)
		}
	}
	if err := service.RenameConversation(context.Background(), owner, conversation.ID, strings.Repeat("é", 80)); err != nil {
		t.Fatalf("80 characters: %v", err)
	}
	stranger := owner
	stranger.UserID = "someone-else"
	if err := service.RenameConversation(context.Background(), stranger, conversation.ID, "Volé"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger rename error = %v", err)
	}
}

func TestSearchConversationsMatchesTitles(t *testing.T) {
	store := newFakeStore()
	service := newService(t, &fakeCompleter{deltas: []string{"Bonjour"}}, store, nil)
	for _, title := range []string{"Budget 2026", "Recette de crêpes"} {
		conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", title, nil)
		follow(t, service, conversation.ID, reply.ID)
	}
	found, err := service.SearchConversations(context.Background(), owner, "  BUDGET  ")
	if err != nil || len(found) != 1 || found[0].Title != "Budget 2026" {
		t.Fatalf("found = %+v, err = %v", found, err)
	}
	// A query no title can match never reaches the store.
	for _, query := range []string{"", "   ", strings.Repeat("a", 81), "bad\xff"} {
		if found, err := service.SearchConversations(context.Background(), owner, query); err != nil || found != nil {
			t.Errorf("SearchConversations(%q) = %+v, %v", query, found, err)
		}
	}
	if len(store.searched) != 1 || store.searched[0] != "BUDGET" {
		t.Fatalf("queries sent to the store = %q", store.searched)
	}
}

func TestDeleteConversationStopsItsReply(t *testing.T) {
	store := newFakeStore()
	completer := &fakeCompleter{deltas: []string{"Une partie"}, hold: make(chan struct{})}
	service := newService(t, completer, store, nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	waitFor(t, func() bool { return service.activeContent(conversation.ID, reply.ID) == "Une partie" })

	stranger := owner
	stranger.UserID = "someone-else"
	if err := service.DeleteConversation(context.Background(), stranger, conversation.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stranger delete error = %v", err)
	}
	if service.activeStopped(conversation.ID, reply.ID) {
		t.Fatal("a stranger's delete stopped the reply")
	}
	// A deletion the store refuses leaves the reply generating.
	unavailable := errors.New("database unavailable")
	store.mu.Lock()
	store.deleteErr = unavailable
	store.mu.Unlock()
	if err := service.DeleteConversation(context.Background(), owner, conversation.ID); !errors.Is(err, unavailable) {
		t.Fatalf("failed delete error = %v", err)
	}
	if service.activeStopped(conversation.ID, reply.ID) {
		t.Fatal("a failed delete stopped the reply")
	}
	store.mu.Lock()
	store.deleteErr = nil
	store.mu.Unlock()
	if err := service.DeleteConversation(context.Background(), owner, conversation.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return service.activeContent(conversation.ID, reply.ID) == "" })
	if _, _, err := store.Conversation(context.Background(), owner, conversation.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted conversation read error = %v", err)
	}
}

// A reply that starts generating while its conversation is being deleted is
// stopped too.
func TestDeleteConversationStopsAReplyStartedMeanwhile(t *testing.T) {
	store := newFakeStore()
	completer := &fakeCompleter{deltas: []string{"Bonjour"}}
	service := newService(t, completer, store, nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	follow(t, service, conversation.ID, reply.ID)
	pending, err := store.SubmitMessage(context.Background(), owner, conversation.ID, domain.MemberMessage{Content: "Encore"})
	if err != nil {
		t.Fatal(err)
	}
	completer.mu.Lock()
	completer.deltas, completer.hold = []string{"Début"}, make(chan struct{})
	completer.mu.Unlock()
	store.beforeDelete = func() {
		go func() {
			_, _ = service.FollowReply(context.Background(), owner, "", conversation.ID, pending.ID, func(string) error { return nil })
		}()
		waitFor(t, func() bool { return service.activeContent(conversation.ID, pending.ID) == "Début" })
	}
	if err := service.DeleteConversation(context.Background(), owner, conversation.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return service.activeContent(conversation.ID, pending.ID) == "" })
}

// fakeExtractor reads every upload as text, except .jpg (unsupported), .bin
// (unreadable), .pdf (scanned) and .tmp (an infrastructure failure).
type fakeExtractor struct{}

func (fakeExtractor) ExtractText(_ context.Context, upload domain.Upload) (domain.DocumentFormat, string, error) {
	switch {
	case strings.HasSuffix(upload.Name, ".jpg"):
		return "", "", domain.ErrUnsupportedDocument
	case strings.HasSuffix(upload.Name, ".bin"):
		return "", "", domain.ErrUnreadableDocument
	case strings.HasSuffix(upload.Name, ".pdf"):
		return "", "", domain.ErrScannedDocument
	case strings.HasSuffix(upload.Name, ".tmp"):
		return "", "", errors.New("no temporary storage")
	case strings.HasSuffix(upload.Name, ".csv"):
		return domain.DocumentCSV, string(upload.Data), nil
	}
	return domain.DocumentText, string(upload.Data), nil
}

func TestDocumentsReachTheModelAfterTheirMessage(t *testing.T) {
	store := newFakeStore()
	completer := &fakeCompleter{deltas: []string{"Lu"}}
	service := newService(t, completer, store, nil)
	conversation, reply, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Résume", []domain.Upload{
		{Name: `C:\dossier\jean.txt`, Data: []byte("  Bonjour Jean \n")},
		{Name: "liste.csv", Data: []byte("nom\nJean")},
	})

	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, reply.ID)
	_, messages, _ := store.Conversation(context.Background(), owner, conversation.ID)
	want := []domain.Document{
		{Name: "jean.txt", Format: domain.DocumentText, SizeBytes: 16, Text: "Bonjour Jean"},
		{Name: "liste.csv", Format: domain.DocumentCSV, SizeBytes: 8, Text: "nom\nJean"},
	}
	if !reflect.DeepEqual(messages[0].Documents, want) {
		t.Fatalf("stored documents = %+v", messages[0].Documents)
	}
	_, turns, _ := completer.sent()
	if len(turns) != 1 || turns[0].Content != "Résume\n\n<document index=\"1\" format=\"txt\">\nBonjour Jean\n</document>\n\n<document index=\"2\" format=\"csv\">\nnom\nJean\n</document>" {
		t.Fatalf("turns = %q", turns)
	}

	if _, err := service.SendMessage(context.Background(), owner, "", conversation.ID, "", "", "Et celui-ci ?", []domain.Upload{{Name: "suite.txt", Data: []byte("Suite")}}); err != nil {
		t.Fatal(err)
	}
	_, messages, _ = store.Conversation(context.Background(), owner, conversation.ID)
	if got := messages[2].Documents; len(got) != 1 || got[0].Text != "Suite" {
		t.Fatalf("documents of the next message = %+v", got)
	}
}

func TestDocumentRefusalsStoreNothing(t *testing.T) {
	store := newFakeStore()
	service := newService(t, &fakeCompleter{deltas: []string{"Lu"}}, store, nil)
	six := make([]domain.Upload, domain.MaxDocuments+1)
	for i := range six {
		six[i] = domain.Upload{Name: fmt.Sprintf("%d.txt", i), Data: []byte("x")}
	}
	for name, tt := range map[string]struct {
		uploads  []domain.Upload
		want     error
		document string
	}{
		"too many":    {uploads: six, want: domain.ErrTooManyDocuments},
		"unsupported": {uploads: []domain.Upload{{Name: "a.txt", Data: []byte("ok")}, {Name: "photo.jpg", Data: []byte("x")}}, want: domain.ErrUnsupportedDocument, document: "photo.jpg"},
		"unreadable":  {uploads: []domain.Upload{{Name: "dir/data.bin", Data: []byte("x")}}, want: domain.ErrUnreadableDocument, document: "data.bin"},
		"empty":       {uploads: []domain.Upload{{Name: "vide.txt", Data: []byte(" \n\t ")}}, want: domain.ErrEmptyDocument, document: "vide.txt"},
		"scanned":     {uploads: []domain.Upload{{Name: "scan.pdf", Data: []byte("%PDF-")}}, want: domain.ErrScannedDocument, document: "scan.pdf"},
		"too long":    {uploads: []domain.Upload{{Name: "long.txt", Data: []byte(strings.Repeat("a", 65))}}, want: domain.ErrDocumentTooLarge, document: "long.txt"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", tt.uploads)
			var document *domain.DocumentError
			if !errors.Is(err, tt.want) || (tt.document != "" && (!errors.As(err, &document) || document.Name != tt.document)) {
				t.Fatalf("error = %v, want %v for %q", err, tt.want, tt.document)
			}
		})
	}
	if listed, _ := store.ListConversations(context.Background(), owner, 10); len(listed) != 0 {
		t.Fatalf("refused documents stored %d conversations", len(listed))
	}
	// 64 bytes of text pass.
	if _, _, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", []domain.Upload{{Name: "max.txt", Data: []byte(strings.Repeat("a", 64))}}); err != nil {
		t.Fatalf("64 bytes of text: %v", err)
	}

	_, _, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", []domain.Upload{{Name: "a.tmp", Data: []byte("x")}})
	var document *domain.DocumentError
	if err == nil || errors.As(err, &document) {
		t.Fatalf("infrastructure failure = %v, want an error naming no document", err)
	}

	without := New(fakeCatalog{models: models}, &fakeCompleter{}, newFakeStore(), Options{DefaultModel: "acme/large", MaxMessageBytes: 64})
	t.Cleanup(func() { _ = without.Close(context.Background()) })
	if _, _, err := without.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", []domain.Upload{{Name: "a.txt", Data: []byte("x")}}); !errors.Is(err, domain.ErrUnsupportedDocument) {
		t.Fatalf("without an extractor error = %v", err)
	}
}

// stalledProfiles never answers before its caller gives up.
type stalledProfiles struct {
	mu        sync.Mutex
	deadlines []time.Time
}

func (p *stalledProfiles) ModelProfile(ctx context.Context, _ domain.Owner, _ string) (domain.ModelProfile, error) {
	deadline, _ := ctx.Deadline()
	p.mu.Lock()
	p.deadlines = append(p.deadlines, deadline)
	p.mu.Unlock()
	<-ctx.Done()
	return domain.ModelProfile{}, fmt.Errorf("%w: %w", domain.ErrProfileUnavailable, ctx.Err())
}

func TestModelChoiceBoundsTheProfileReads(t *testing.T) {
	profiles := &stalledProfiles{}
	service := New(fakeCatalog{models: models}, &fakeCompleter{}, newFakeStore(), Options{Profiles: profiles, Logger: slog.New(slog.DiscardHandler)})

	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	choice, err := service.ModelChoice(ctx, owner, "")
	if err != nil || len(choice.Models) != 2 || choice.Profiles == nil || len(choice.Profiles) != 0 {
		t.Fatalf("choice = %+v, %v, want the models without profiles", choice, err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("stalled profiles held the model list %v", elapsed)
	}

	// Without a shorter deadline of its own, a request waits profileBudget
	// at most for all of its profiles together.
	profiles.deadlines = nil
	unbounded, stop := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); stop() }()
	_, _ = service.ModelChoice(unbounded, owner, "")
	latest := time.Now().Add(profileBudget)
	if len(profiles.deadlines) == 0 {
		t.Fatal("no profile read")
	}
	for _, deadline := range profiles.deadlines {
		if deadline.IsZero() || deadline.After(latest) {
			t.Errorf("profile read deadline %v, want one at most %v after the request", deadline, profileBudget)
		}
	}
}

func TestModelsReadsNoProfile(t *testing.T) {
	profiles := &fakeProfiles{}
	service := New(fakeCatalog{models: models}, &fakeCompleter{}, newFakeStore(), Options{Profiles: profiles})
	listed, err := service.Models(context.Background(), "tenant", "")
	if err != nil || len(listed) != 2 || len(profiles.owners) != 0 {
		t.Fatalf("Models() = %+v, %v, %d profile reads, want the models without profiles", listed, err, len(profiles.owners))
	}
	down := New(fakeCatalog{err: domain.ErrGatewayUnavailable}, &fakeCompleter{}, newFakeStore(), Options{})
	if _, err := down.Models(context.Background(), "tenant", ""); !errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("unavailable catalog error = %v", err)
	}
}

func TestAReplyKeepsTheModelThatServedIt(t *testing.T) {
	store := newFakeStore()
	completer := &fakeCompleter{served: "qwen3:8b", deltas: []string{"Salut"}}
	var logs bytes.Buffer
	service := newService(t, completer, store, &logs)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut, ça va ?", nil)
	if final, _ := follow(t, service, conversation.ID, reply.ID); final.ServedModel != "qwen3:8b" {
		t.Fatalf("reply = %+v", final)
	}

	// A regeneration takes the model that served it, or none.
	completer.mu.Lock()
	completer.served, completer.deltas = "", []string{"Bonjour"}
	completer.mu.Unlock()
	regenerated, err := service.RegenerateReply(context.Background(), owner, "", conversation.ID, reply.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final, _ := follow(t, service, conversation.ID, regenerated.ID); final.ServedModel != "" {
		t.Fatalf("regenerated reply = %+v", final)
	}

	// A failed reply keeps it, and the warning names it.
	completer.mu.Lock()
	completer.served, completer.deltas, completer.err = "mistral-small-latest", []string{"Une partie"}, domain.ErrGatewayUnavailable
	completer.mu.Unlock()
	regenerated, err = service.RegenerateReply(context.Background(), owner, "", conversation.ID, regenerated.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final, _ := follow(t, service, conversation.ID, regenerated.ID); final.Status != domain.StatusFailed || final.ServedModel != "mistral-small-latest" {
		t.Fatalf("failed reply = %+v", final)
	}
	if !strings.Contains(logs.String(), "served_model=mistral-small-latest") {
		t.Fatalf("logs = %s", logs.String())
	}
}

func TestAStoppedReplyKeepsTheModelThatServedIt(t *testing.T) {
	store := newFakeStore()
	completer := &fakeCompleter{served: "mistral-large-2411", deltas: []string{"Une partie"}, hold: make(chan struct{})}
	service := newService(t, completer, store, nil)
	conversation, reply, _ := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Salut", nil)
	waitFor(t, func() bool { return service.activeContent(conversation.ID, reply.ID) == "Une partie" })
	if err := service.Stop(context.Background(), owner, conversation.ID, reply.ID); err != nil {
		t.Fatal(err)
	}
	if _, messages, _ := store.Conversation(context.Background(), owner, conversation.ID); messages[1].Status != domain.StatusStopped || messages[1].ServedModel != "mistral-large-2411" {
		t.Fatalf("stored reply = %+v", messages[1])
	}
}
