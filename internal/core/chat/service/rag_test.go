package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// fakeRAG lists collections, or fails, and records the access and the
// organization of each list; it retrieves passages, or fails with
// retrieveErr, and records each retrieval with its access.
type fakeRAG struct {
	mu            sync.Mutex
	collections   []domain.Collection
	err           error
	accesses      []domain.GatewayAccess
	organizations []string
	passages      []domain.Passage
	retrieveErr   error
	retrievals    []domain.Retrieval
	retrieveWith  []domain.GatewayAccess
}

func (f *fakeRAG) ListCollections(_ context.Context, access domain.GatewayAccess, organizationID string) ([]domain.Collection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accesses, f.organizations = append(f.accesses, access), append(f.organizations, organizationID)
	return f.collections, f.err
}

func (f *fakeRAG) Retrieve(_ context.Context, access domain.GatewayAccess, retrieval domain.Retrieval) ([]domain.Passage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retrievals, f.retrieveWith = append(f.retrievals, retrieval), append(f.retrieveWith, access)
	return f.passages, f.retrieveErr
}

func (f *fakeRAG) failRetrievals(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retrieveErr = err
}

func (f *fakeRAG) retrieved() []domain.Retrieval {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.Retrieval(nil), f.retrievals...)
}

var (
	ragBinding = domain.TenantGateway{Endpoint: "https://acme.rag.example/api/v1", Audience: "rag", Active: true}
	policies   = domain.Collection{ID: "c-policies", Name: "Policies"}
)

func ragService(t *testing.T, bindings serviceBindings, rag *fakeRAG) (*Service, *fakeStore) {
	t.Helper()
	store := newFakeStore()
	options := Options{DefaultModel: "acme/large", MaxMessageBytes: 64, Gateways: bindings, GatewayService: "xolo", Credentials: fakeCredentials{}, RAGService: "rag"}
	if rag != nil {
		options.RAG = rag
	}
	service := New(&recordingCatalog{}, &fakeCompleter{deltas: []string{"Bonjour"}}, store, options)
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	return service, store
}

func TestCollectionsAreReadAtTheRAGBindingWithTheMemberToken(t *testing.T) {
	rag := &fakeRAG{collections: []domain.Collection{policies}}
	service, _ := ragService(t, serviceBindings{"xolo": activeGateway, "rag": ragBinding}, rag)
	collections, err := service.Collections(context.Background(), owner, "member-token")
	if err != nil || !reflect.DeepEqual(collections, []domain.Collection{policies}) {
		t.Fatalf("Collections() = %+v, %v", collections, err)
	}
	if want := (domain.GatewayAccess{BaseURL: ragBinding.Endpoint, Token: "member-token for rag"}); len(rag.accesses) != 1 || rag.accesses[0] != want || rag.organizations[0] != owner.OrganizationID {
		t.Fatalf("listed with %+v for %q, want %+v for %q", rag.accesses, rag.organizations, want, owner.OrganizationID)
	}
}

func TestCollectionsOutcomes(t *testing.T) {
	suspended := ragBinding
	suspended.Active = false
	for name, tt := range map[string]struct {
		bindings serviceBindings
		rag      *fakeRAG
		token    string
		want     error
		calls    int
	}{
		"no RAG":                {bindings: serviceBindings{"rag": ragBinding}, token: "member-token"},
		"no binding":            {bindings: serviceBindings{"xolo": activeGateway}, rag: &fakeRAG{}, token: "member-token"},
		"suspended binding":     {bindings: serviceBindings{"rag": suspended}, rag: &fakeRAG{}, token: "member-token"},
		"empty list":            {bindings: serviceBindings{"rag": ragBinding}, rag: &fakeRAG{}, token: "member-token", calls: 1},
		"session without token": {bindings: serviceBindings{"rag": ragBinding}, rag: &fakeRAG{}, want: domain.ErrGatewayRejected},
		"audience not granted":  {bindings: serviceBindings{"rag": {Endpoint: ragBinding.Endpoint, Audience: "other", Active: true}}, rag: &fakeRAG{}, token: "member-token", want: domain.ErrGatewayRejected},
		"RAG refuses":           {bindings: serviceBindings{"rag": ragBinding}, rag: &fakeRAG{err: domain.ErrGatewayRejected}, token: "member-token", want: domain.ErrGatewayRejected, calls: 1},
		"RAG unavailable":       {bindings: serviceBindings{"rag": ragBinding}, rag: &fakeRAG{err: domain.ErrRAGUnavailable}, token: "member-token", want: domain.ErrRAGUnavailable, calls: 1},
	} {
		t.Run(name, func(t *testing.T) {
			service, _ := ragService(t, tt.bindings, tt.rag)
			collections, err := service.Collections(context.Background(), owner, tt.token)
			if len(collections) != 0 || (tt.want == nil && err != nil) || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("Collections() = %+v, %v, want none and %v", collections, err, tt.want)
			}
			if tt.rag != nil && len(tt.rag.accesses) != tt.calls {
				t.Fatalf("RAG called %d times, want %d", len(tt.rag.accesses), tt.calls)
			}
		})
	}
}

func TestStartConversationLinksAReadableCollection(t *testing.T) {
	rag := &fakeRAG{collections: []domain.Collection{{ID: "c-other", Name: "Other"}, policies}}
	service, store := ragService(t, serviceBindings{"xolo": activeGateway, "rag": ragBinding}, rag)
	conversation, reply, err := service.StartConversation(context.Background(), owner, "member-token", "acme/small", policies.ID, "Bonjour", nil)
	if err != nil || !reflect.DeepEqual(conversation.Collection, &policies) {
		t.Fatalf("StartConversation() = %+v, %v", conversation, err)
	}
	follow(t, service, conversation.ID, reply.ID)
	if stored, _, err := store.Conversation(context.Background(), owner, conversation.ID); err != nil || !reflect.DeepEqual(stored.Collection, &policies) {
		t.Fatalf("stored conversation = %+v, %v", stored, err)
	}

	// A further message keeps the link and never reads RAG again.
	calls := len(rag.accesses)
	if _, err := service.SendMessage(context.Background(), owner, "member-token", conversation.ID, "", "", "Encore", nil); err != nil {
		t.Fatal(err)
	}
	if stored, _, _ := store.Conversation(context.Background(), owner, conversation.ID); !reflect.DeepEqual(stored.Collection, &policies) || len(rag.accesses) != calls {
		t.Fatalf("after a message, collection = %+v, RAG calls %d, want %d", stored.Collection, len(rag.accesses), calls)
	}
}

func TestStartConversationRefusesACollectionTheMemberCannotRead(t *testing.T) {
	for name, tt := range map[string]struct {
		bindings serviceBindings
		rag      *fakeRAG
		want     error
	}{
		"not listed":      {bindings: serviceBindings{"xolo": activeGateway, "rag": ragBinding}, rag: &fakeRAG{collections: []domain.Collection{policies}}, want: domain.ErrUnknownCollection},
		"no RAG binding":  {bindings: serviceBindings{"xolo": activeGateway}, rag: &fakeRAG{}, want: domain.ErrUnknownCollection},
		"no RAG":          {bindings: serviceBindings{"xolo": activeGateway, "rag": ragBinding}, want: domain.ErrUnknownCollection},
		"RAG unavailable": {bindings: serviceBindings{"xolo": activeGateway, "rag": ragBinding}, rag: &fakeRAG{err: domain.ErrRAGUnavailable}, want: domain.ErrRAGUnavailable},
		"RAG refuses":     {bindings: serviceBindings{"xolo": activeGateway, "rag": ragBinding}, rag: &fakeRAG{err: domain.ErrGatewayRejected}, want: domain.ErrRAGUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			service, store := ragService(t, tt.bindings, tt.rag)
			if _, _, err := service.StartConversation(context.Background(), owner, "member-token", "acme/small", "c-forged", "Bonjour", nil); !errors.Is(err, tt.want) {
				t.Fatalf("StartConversation() error = %v, want %v", err, tt.want)
			}
			if conversations, _ := store.ListConversations(context.Background(), owner, 10); len(conversations) != 0 {
				t.Fatalf("stored %+v", conversations)
			}
		})
	}
}

func TestStartConversationWithoutACollectionNeverCallsRAG(t *testing.T) {
	rag := &fakeRAG{collections: []domain.Collection{policies}}
	service, _ := ragService(t, serviceBindings{"xolo": activeGateway, "rag": ragBinding}, rag)
	conversation, reply, err := service.StartConversation(context.Background(), owner, "member-token", "acme/small", "", "Bonjour", nil)
	if err != nil || conversation.Collection != nil {
		t.Fatalf("StartConversation() = %+v, %v", conversation, err)
	}
	follow(t, service, conversation.ID, reply.ID)
	if len(rag.accesses) != 0 || len(rag.retrieved()) != 0 {
		t.Fatalf("RAG called %d times", len(rag.accesses)+len(rag.retrieved()))
	}
}

func passageOf(n string) domain.Passage {
	return domain.Passage{
		Text:       "Text of " + n,
		Document:   domain.PassageDocument{ID: "d" + n, Name: n + ".md", Path: "policies/" + n + ".md"},
		Source:     domain.PassageSource{ID: "s", Name: "Documents"},
		Collection: policies,
	}
}

func citationOf(number int, n string) domain.Citation {
	return domain.Citation{Number: number, DocumentName: n + ".md", DocumentPath: "policies/" + n + ".md", SourceName: "Documents", CollectionName: "Policies"}
}

// citingService answers with completer in conversations linked to the
// policies collection, which rag lists.
func citingService(t *testing.T, rag *fakeRAG, completer *fakeCompleter, logs *bytes.Buffer) (*Service, *fakeStore) {
	t.Helper()
	rag.collections = []domain.Collection{policies}
	store := newFakeStore()
	service := New(&recordingCatalog{}, completer, store, Options{DefaultModel: "acme/large", MaxMessageBytes: 64, Gateways: serviceBindings{"xolo": activeGateway, "rag": ragBinding}, GatewayService: "xolo",
		Credentials: fakeCredentials{}, RAG: rag, RAGService: "rag", Logger: slog.New(slog.NewTextHandler(logs, nil))})
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	return service, store
}

func TestACitedReplyKeepsTheReferencesOfItsPassagesOnly(t *testing.T) {
	rag := &fakeRAG{passages: []domain.Passage{passageOf("a"), passageOf("b"), passageOf("c")}}
	completer := &fakeCompleter{deltas: []string{"Booked [3] ", "through the desk [1], not [7]."}}
	var logs bytes.Buffer
	service, store := citingService(t, rag, completer, &logs)
	conversation, reply, err := service.StartConversation(context.Background(), owner, "member-token", "acme/small", policies.ID, "  Travel policy?  ", nil)
	if err != nil {
		t.Fatal(err)
	}
	final, _ := follow(t, service, conversation.ID, reply.ID)
	want := []domain.Citation{citationOf(1, "a"), citationOf(3, "c")}
	if final.Status != domain.StatusComplete || !reflect.DeepEqual(final.Citations, want) {
		t.Fatalf("reply = %+v, want citations %+v", final, want)
	}
	if retrievals := rag.retrieved(); len(retrievals) != 1 || retrievals[0] != (domain.Retrieval{OrganizationID: owner.OrganizationID, CollectionID: policies.ID, Query: "Travel policy?", Limit: domain.RetrievalLimit}) ||
		rag.retrieveWith[0] != (domain.GatewayAccess{BaseURL: ragBinding.Endpoint, Token: "member-token for rag"}) {
		t.Fatalf("retrievals = %+v with %+v", retrievals, rag.retrieveWith)
	}
	_, turns, _ := completer.sent()
	if len(turns) != 2 || turns[0].Role != domain.RoleSystem || !strings.HasPrefix(turns[1].Content, "Travel policy?\n\n<sources>") || !strings.Contains(turns[1].Content, "Text of c") {
		t.Fatalf("turns sent = %+v", turns)
	}
	_, messages, _ := store.Conversation(context.Background(), owner, conversation.ID)
	for _, message := range messages {
		if strings.Contains(message.Content, "Text of") || message.Role == domain.RoleSystem {
			t.Fatalf("stored %+v", message)
		}
	}
	if strings.Contains(logs.String(), "Travel policy") || strings.Contains(logs.String(), "Text of") {
		t.Fatalf("logs = %s", logs.String())
	}

	// A follow-up retrieves with its own message, and the history it sends
	// holds no earlier source or rule.
	pending, err := service.SendMessage(context.Background(), owner, "member-token", conversation.ID, "", "", "And expenses?", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, pending.ID)
	_, turns, _ = completer.sent()
	if retrievals := rag.retrieved(); len(retrievals) != 2 || retrievals[1].Query != "And expenses?" {
		t.Fatalf("retrievals = %+v", retrievals)
	}
	if len(turns) != 4 || turns[0].Role != domain.RoleSystem || turns[1].Content != "Travel policy?" || turns[2].Role != domain.RoleAssistant || !strings.HasPrefix(turns[3].Content, "And expenses?\n\n<sources>") {
		t.Fatalf("follow-up turns = %+v", turns)
	}
}

func TestARegenerationRetrievesAgain(t *testing.T) {
	rag := &fakeRAG{passages: []domain.Passage{passageOf("a")}}
	completer := &fakeCompleter{deltas: []string{"Booked [1]."}}
	service, _ := citingService(t, rag, completer, &bytes.Buffer{})
	conversation, reply, err := service.StartConversation(context.Background(), owner, "member-token", "acme/small", policies.ID, "Travel policy?", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, reply.ID)
	rag.mu.Lock()
	rag.passages = []domain.Passage{passageOf("b"), passageOf("a")}
	rag.mu.Unlock()
	completer.set([]string{"Now [2]."}, nil)
	regenerated, err := service.RegenerateReply(context.Background(), owner, "member-token", conversation.ID, reply.ID)
	if err != nil {
		t.Fatal(err)
	}
	final, _ := follow(t, service, conversation.ID, regenerated.ID)
	if len(rag.retrieved()) != 2 || !reflect.DeepEqual(final.Citations, []domain.Citation{citationOf(2, "a")}) {
		t.Fatalf("retrievals = %d, reply = %+v", len(rag.retrieved()), final)
	}
}

func TestAReplyWithoutPassageGetsTheRulesAndNoSource(t *testing.T) {
	for name, rag := range map[string]*fakeRAG{"no passage": {}, "query refused": {retrieveErr: domain.ErrRetrievalRefused}} {
		t.Run(name, func(t *testing.T) {
			completer := &fakeCompleter{deltas: []string{"The sources do not say [1]."}}
			service, _ := citingService(t, rag, completer, &bytes.Buffer{})
			conversation, reply, err := service.StartConversation(context.Background(), owner, "member-token", "acme/small", policies.ID, "???", nil)
			if err != nil {
				t.Fatal(err)
			}
			final, _ := follow(t, service, conversation.ID, reply.ID)
			_, turns, calls := completer.sent()
			if final.Status != domain.StatusComplete || len(final.Citations) != 0 || calls != 1 || len(turns) != 2 || turns[0].Role != domain.RoleSystem || turns[1].Content != "???" {
				t.Fatalf("reply = %+v, turns = %+v", final, turns)
			}
		})
	}
}

func TestARetrievalFailureFailsTheReplyBeforeTheGateway(t *testing.T) {
	for name, tt := range map[string]struct {
		err  error
		want domain.Failure
	}{
		"RAG unavailable":      {domain.ErrRAGUnavailable, domain.FailureRAGUnavailable},
		"access revoked":       {domain.ErrUnknownCollection, domain.FailureCollectionUnreadable},
		"member refused":       {domain.ErrGatewayRejected, domain.FailureCollectionUnreadable},
		"unclassified failure": {errors.New("boom"), domain.FailureRAGUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			rag := &fakeRAG{passages: []domain.Passage{passageOf("a")}}
			completer := &fakeCompleter{deltas: []string{"Booked [1]."}}
			service, _ := citingService(t, rag, completer, &bytes.Buffer{})
			conversation, reply, err := service.StartConversation(context.Background(), owner, "member-token", "acme/small", policies.ID, "Travel policy?", nil)
			if err != nil {
				t.Fatal(err)
			}
			follow(t, service, conversation.ID, reply.ID)

			rag.failRetrievals(tt.err)
			pending, err := service.SendMessage(context.Background(), owner, "member-token", conversation.ID, "", "", "And expenses?", nil)
			if err != nil {
				t.Fatal(err)
			}
			final, _ := follow(t, service, conversation.ID, pending.ID)
			if _, _, calls := completer.sent(); final.Status != domain.StatusFailed || final.Failure != tt.want || calls != 1 {
				t.Fatalf("reply = %+v after %d gateway calls, want %s before the gateway", final, calls, tt.want)
			}
		})
	}
}

func TestALinkedConversationFailsWithoutItsRAGBinding(t *testing.T) {
	rag := &fakeRAG{passages: []domain.Passage{passageOf("a")}}
	completer := &fakeCompleter{deltas: []string{"Booked [1]."}}
	bindings := serviceBindings{"xolo": activeGateway, "rag": ragBinding}
	rag.collections = []domain.Collection{policies}
	service := New(&recordingCatalog{}, completer, newFakeStore(), Options{DefaultModel: "acme/large", MaxMessageBytes: 64, Gateways: bindings, GatewayService: "xolo", Credentials: fakeCredentials{}, RAG: rag, RAGService: "rag"})
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	conversation, reply, err := service.StartConversation(context.Background(), owner, "member-token", "acme/small", policies.ID, "Travel policy?", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, reply.ID)
	delete(bindings, "rag")
	pending, err := service.SendMessage(context.Background(), owner, "member-token", conversation.ID, "", "", "And expenses?", nil)
	if err != nil {
		t.Fatal(err)
	}
	if final, _ := follow(t, service, conversation.ID, pending.ID); final.Failure != domain.FailureRAGUnavailable {
		t.Fatalf("reply = %+v", final)
	}
	if _, _, calls := completer.sent(); calls != 1 {
		t.Fatalf("the gateway was called %d times", calls)
	}
}
