package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// countingCatalog lists models, or fails with err, and counts its lists.
type countingCatalog struct {
	mu    sync.Mutex
	err   error
	lists int
}

func (c *countingCatalog) ListModels(context.Context, domain.GatewayAccess) ([]domain.Model, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lists++
	return models, c.err
}

func (c *countingCatalog) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
}

func (c *countingCatalog) listed() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lists
}

func TestAMessageChoosesItsModel(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	catalog := &countingCatalog{}
	completer := &fakeCompleter{deltas: []string{"Oui"}}
	service := New(catalog, completer, store, Options{DefaultModel: "acme/large", MaxMessageBytes: 64})
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	conversation, reply, err := service.StartConversation(ctx, owner, "", "acme/small", "", "Bonjour", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, reply.ID)

	// The conversation's model is kept without reading the models again.
	lists := catalog.listed()
	next, err := service.SendMessage(ctx, owner, "", conversation.ID, "acme/small", "", "Encore", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, next.ID)
	if model, _, _ := completer.sent(); model != "acme/small" || catalog.listed() != lists {
		t.Fatalf("kept model sent to %q after %d lists, want acme/small after %d", model, catalog.listed(), lists)
	}

	// A model the gateway does not list, or a list that fails, stores
	// nothing.
	if _, err := service.SendMessage(ctx, owner, "", conversation.ID, "acme/other", "", "Ailleurs", nil); !errors.Is(err, domain.ErrUnknownModel) {
		t.Fatalf("unknown model error = %v", err)
	}
	catalog.fail(domain.ErrGatewayUnavailable)
	if _, err := service.SendMessage(ctx, owner, "", conversation.ID, "acme/large", "", "Ailleurs", nil); !errors.Is(err, domain.ErrGatewayUnavailable) {
		t.Fatalf("failed model list error = %v", err)
	}
	if _, messages, _ := store.Conversation(ctx, owner, conversation.ID); len(messages) != 4 {
		t.Fatalf("refused switches stored %d messages, want 4", len(messages)-4)
	}
	catalog.fail(nil)

	// Another listed model answers the whole history and becomes the
	// conversation's; each member message keeps its own.
	switched, err := service.SendMessage(ctx, owner, "", conversation.ID, "acme/large", "", "Et vous ?", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, switched.ID)
	if model, turns, _ := completer.sent(); model != "acme/large" || len(turns) != 5 {
		t.Fatalf("switched model = %q with %d turns, want acme/large with the whole history", model, len(turns))
	}
	stored, messages, err := store.Conversation(ctx, owner, conversation.ID)
	if err != nil || stored.Model != "acme/large" || messages[0].Model != "acme/small" || messages[2].Model != "acme/small" || messages[4].Model != "acme/large" {
		t.Fatalf("conversation = %+v, messages = %+v, %v", stored, messages, err)
	}

	// A regeneration answers with the model of the message it answers, and
	// an empty model keeps the conversation's.
	regenerated, err := service.RegenerateReply(ctx, owner, "", conversation.ID, switched.ID)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, regenerated.ID)
	if model, _, _ := completer.sent(); model != "acme/large" {
		t.Fatalf("regenerated with %q, want acme/large", model)
	}
	kept, err := service.SendMessage(ctx, owner, "", conversation.ID, "", "", "Merci", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, kept.ID)
	if model, _, _ := completer.sent(); model != "acme/large" {
		t.Fatalf("empty model sent to %q, want the conversation's", model)
	}
}

func TestAMessageChoosesItsCollection(t *testing.T) {
	ctx := context.Background()
	other := domain.Collection{ID: "c-other", Name: "Other"}
	rag := &fakeRAG{collections: []domain.Collection{other, policies}}
	service, store := ragService(t, serviceBindings{"xolo": activeGateway, "rag": ragBinding}, rag)
	conversation, reply, err := service.StartConversation(ctx, owner, "member-token", "acme/small", "", "Bonjour", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, reply.ID)
	if len(rag.accesses) != 0 || len(rag.retrieved()) != 0 {
		t.Fatalf("a conversation without a collection asked RAG")
	}

	// A collection the member may read is read again, then retrieved from
	// with the message as typed.
	linked, err := service.SendMessage(ctx, owner, "member-token", conversation.ID, "acme/small", policies.ID, "Et les frais ?", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, linked.ID)
	retrievals := rag.retrieved()
	if len(rag.accesses) != 1 || len(retrievals) != 1 || retrievals[0].CollectionID != policies.ID || retrievals[0].Query != "Et les frais ?" {
		t.Fatalf("RAG lists %d, retrievals %+v", len(rag.accesses), retrievals)
	}
	stored, messages, err := store.Conversation(ctx, owner, conversation.ID)
	if err != nil || !reflect.DeepEqual(stored.Collection, &policies) || messages[0].Collection != nil || !reflect.DeepEqual(messages[2].Collection, &policies) {
		t.Fatalf("conversation = %+v, messages = %+v, %v", stored, messages, err)
	}

	// The conversation's collection is kept without listing them again.
	again, err := service.SendMessage(ctx, owner, "member-token", conversation.ID, "acme/small", policies.ID, "Et les congés ?", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, again.ID)
	if len(rag.accesses) != 1 || len(rag.retrieved()) != 2 {
		t.Fatalf("kept collection: RAG lists %d, retrievals %d, want 1 and 2", len(rag.accesses), len(rag.retrieved()))
	}

	// A collection the member may not read, or a list that fails, stores
	// nothing.
	if _, err := service.SendMessage(ctx, owner, "member-token", conversation.ID, "acme/small", "c-gone", "Ailleurs", nil); !errors.Is(err, domain.ErrUnknownCollection) {
		t.Fatalf("unreadable collection error = %v", err)
	}
	rag.mu.Lock()
	rag.err = domain.ErrRAGUnavailable
	rag.mu.Unlock()
	if _, err := service.SendMessage(ctx, owner, "member-token", conversation.ID, "acme/small", other.ID, "Ailleurs", nil); !errors.Is(err, domain.ErrRAGUnavailable) {
		t.Fatalf("failed collection list error = %v", err)
	}
	if _, messages, _ := store.Conversation(ctx, owner, conversation.ID); len(messages) != 6 {
		t.Fatalf("refused collections stored %d messages, want none", len(messages)-6)
	}

	// No collection never asks RAG, and unlinks the conversation.
	unlinked, err := service.SendMessage(ctx, owner, "member-token", conversation.ID, "acme/small", "", "Sans source", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, unlinked.ID)
	if len(rag.retrieved()) != 2 {
		t.Fatalf("a message without a collection was retrieved from")
	}
	if stored, _, _ := store.Conversation(ctx, owner, conversation.ID); stored.Collection != nil {
		t.Fatalf("conversation collection = %+v, want none", stored.Collection)
	}
}

func TestAHeldMessageKeepsTheModelItWasPreviewedWith(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	completer := &fakeCompleter{deltas: []string{"Oui"}}
	pseudonymizer := &fakePseudonymizer{}
	service := newPreviewService(t, completer, store, pseudonymizer, previewProfiles{}, nil)
	// acme/small has no pseudonymizer: its message is sent at once.
	conversation, reply, err := service.StartConversation(ctx, owner, "", "acme/small", "", "Je suis Jean", nil)
	if err != nil || reply.Status != domain.StatusPending {
		t.Fatalf("StartConversation() = %+v, %v", reply, err)
	}
	follow(t, service, conversation.ID, reply.ID)

	// acme/large previews it with its own steps and holds it.
	held, err := service.SendMessage(ctx, owner, "", conversation.ID, "acme/large", "", "Et Jean ?", nil)
	if err != nil || held.Status != domain.StatusReview || held.Model != "acme/large" {
		t.Fatalf("SendMessage() = %+v, %v, want a message held for acme/large", held, err)
	}
	if calls := pseudonymizer.recorded(); len(calls) == 0 || len(calls[len(calls)-1].steps) != 2 {
		t.Fatalf("preview calls = %+v, want the steps of acme/large", calls)
	}

	// Withdrawn, it gives its model back, and the conversation takes back
	// the choice of its latest message.
	draft, err := service.WithdrawMessage(ctx, owner, conversation.ID, held.ID)
	if err != nil || draft.Model != "acme/large" || draft.ConversationDeleted {
		t.Fatalf("WithdrawMessage() = %+v, %v", draft, err)
	}
	if stored, _, _ := store.Conversation(ctx, owner, conversation.ID); stored.Model != "acme/small" {
		t.Fatalf("conversation model after withdrawal = %q, want acme/small", stored.Model)
	}

	// Confirmed, it goes to the model it was previewed with.
	held, err = service.SendMessage(ctx, owner, "", conversation.ID, "acme/large", "", "Et Jean ?", nil)
	if err != nil || held.Status != domain.StatusReview {
		t.Fatalf("SendMessage() = %+v, %v", held, err)
	}
	confirmed, err := service.ConfirmMessage(ctx, owner, "", conversation.ID, held.ID)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, confirmed.ID)
	if model, turns, _ := completer.sent(); model != "acme/large" || !strings.Contains(turns[len(turns)-1].Content, "Jean") {
		t.Fatalf("confirmed message sent to %q with %+v, want acme/large as typed", model, turns)
	}
}

func TestAMemberAtTheBoundAsksNothingToCheckAChoice(t *testing.T) {
	ctx := context.Background()
	catalog := &countingCatalog{}
	hold := make(chan struct{})
	service := New(catalog, &fakeCompleter{hold: hold}, newFakeStore(), Options{DefaultModel: "acme/large", MaxMessageBytes: 64})
	t.Cleanup(func() {
		close(hold)
		_ = service.Close(context.Background())
	})
	var last domain.Conversation
	for range MaxConcurrentReplies {
		conversation, _, err := service.StartConversation(ctx, owner, "", "acme/small", "", "Bonjour", nil)
		if err != nil {
			t.Fatal(err)
		}
		last = conversation
	}
	lists := catalog.listed()
	if _, err := service.SendMessage(ctx, owner, "", last.ID, "acme/large", "", "Encore", nil); !errors.Is(err, domain.ErrTooManyReplies) {
		t.Fatalf("SendMessage() at the bound error = %v, want ErrTooManyReplies", err)
	}
	if catalog.listed() != lists {
		t.Fatalf("a member at the bound listed the models")
	}
}
