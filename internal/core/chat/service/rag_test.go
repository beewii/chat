package service

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// fakeRAG lists collections, or fails, and records the access and the
// organization of each list.
type fakeRAG struct {
	collections   []domain.Collection
	err           error
	accesses      []domain.GatewayAccess
	organizations []string
}

func (f *fakeRAG) ListCollections(_ context.Context, access domain.GatewayAccess, organizationID string) ([]domain.Collection, error) {
	f.accesses, f.organizations = append(f.accesses, access), append(f.organizations, organizationID)
	return f.collections, f.err
}

func (f *fakeRAG) Retrieve(context.Context, domain.GatewayAccess, domain.Retrieval) ([]domain.Passage, error) {
	return nil, errors.New("not used")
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
	if _, err := service.SendMessage(context.Background(), owner, "member-token", conversation.ID, "Encore", nil); err != nil {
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
	if len(rag.accesses) != 0 {
		t.Fatalf("RAG called %d times", len(rag.accesses))
	}
}
