package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// fakePseudonymizer replaces "Jean" and records its calls. It refuses the
// configuration invalid, and fails every call with err.
type fakePseudonymizer struct {
	mu      sync.Mutex
	err     error
	invalid string
	calls   []pseudonymizeCall
}

type pseudonymizeCall struct {
	steps                 []domain.PluginStep
	sample, session, text string
}

const jean = "⟦PERSON_1_x⟧"

func (p *fakePseudonymizer) Pseudonymize(_ context.Context, steps []domain.PluginStep, sample string, session []byte, text string) (domain.Pseudonymized, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, pseudonymizeCall{steps: steps, sample: sample, session: string(session), text: text})
	if p.err != nil {
		return domain.Pseudonymized{}, p.err
	}
	result := domain.Pseudonymized{Text: strings.ReplaceAll(text, "Jean", jean), Session: append(slices.Clone(session), 's')}
	if result.Text != text {
		result.Replacements = []domain.Replacement{{Kind: domain.ReplacementPerson, Original: "Jean", Replacement: jean}}
	}
	return result, nil
}

func (p *fakePseudonymizer) Check(config []byte) error {
	if string(config) == p.invalid {
		return errors.New("invalid configuration")
	}
	return nil
}

func (p *fakePseudonymizer) recorded() []pseudonymizeCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

// previewProfiles pseudonymizes acme/large twice, through a middleware then
// its virtual model, and acme/small not at all; any other model fails.
type previewProfiles struct{ err error }

var pseudonymizerSteps = []domain.PluginStep{
	{Plugin: domain.PluginPseudonymizer, Origin: domain.OriginMiddleware, Source: "compliance", Config: []byte(`{"language":"fr"}`)},
	{Plugin: "audit", Origin: domain.OriginMiddleware, Source: "compliance", Config: []byte(`{}`)},
	{Plugin: domain.PluginPseudonymizer, Origin: domain.OriginVirtualModel, Source: "large", Config: []byte(`{"skip_types":["MISC"]}`)},
}

func (p previewProfiles) ModelProfile(_ context.Context, _ domain.Owner, model string) (domain.ModelProfile, error) {
	switch {
	case p.err != nil:
		return domain.ModelProfile{}, p.err
	case model == "acme/large":
		return domain.ModelProfile{Steps: pseudonymizerSteps, Exact: true}, nil
	case model == "acme/small":
		return domain.ModelProfile{Exact: true}, nil
	}
	return domain.ModelProfile{}, fmt.Errorf("%w: unknown model", domain.ErrProfileUnavailable)
}

func newPreviewService(t *testing.T, completer *fakeCompleter, store *fakeStore, pseudonymizer *fakePseudonymizer, profiles previewProfiles, logs *bytes.Buffer) *Service {
	t.Helper()
	options := Options{DefaultModel: "acme/large", MaxMessageBytes: 64, TextExtractor: fakeExtractor{}, MaxDocumentTextBytes: 64, Profiles: profiles, Pseudonymizer: pseudonymizer, Logger: slog.New(slog.DiscardHandler)}
	if logs != nil {
		options.Logger = slog.New(slog.NewTextHandler(logs, nil))
	}
	service := New(fakeCatalog{models: models}, completer, store, options)
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	return service
}

func TestAMessageWithReplacedValuesIsHeldForReview(t *testing.T) {
	completer := &fakeCompleter{deltas: []string{"Bonjour"}}
	store := newFakeStore()
	pseudonymizer := &fakePseudonymizer{}
	service := newPreviewService(t, completer, store, pseudonymizer, previewProfiles{}, nil)

	conversation, held, err := service.StartConversation(context.Background(), owner, "", "acme/large", "", "Je suis Jean", []domain.Upload{{Name: "cv.txt", Data: []byte("Jean Dupont")}})
	if err != nil {
		t.Fatalf("StartConversation() error = %v", err)
	}
	if held.Status != domain.StatusReview || held.Content != "Je suis Jean" || held.Preview != "Je suis "+jean || len(held.Replacements) != 1 {
		t.Fatalf("held message = %+v", held)
	}
	if len(held.Documents) != 1 || held.Documents[0].Text != "Jean Dupont" || held.Documents[0].Preview != jean+" Dupont" {
		t.Errorf("held documents = %+v, want their text and preview", held.Documents)
	}

	calls := pseudonymizer.recorded()
	if len(calls) != 2 || calls[0].text != "Je suis Jean" || calls[1].text != "Jean Dupont" || calls[0].session != "" || calls[1].session != "s" {
		t.Fatalf("pseudonymizer calls = %+v, want the message then its document on one session", calls)
	}
	if len(calls[0].steps) != 2 || calls[0].steps[0].Source != "compliance" || calls[0].steps[1].Source != "large" {
		t.Errorf("steps = %+v, want the pseudonymizer steps in run order", calls[0].steps)
	}
	if want := "Je suis Jean\n\n<document index=\"1\" format=\"txt\">\nJean Dupont\n</document>"; calls[0].sample != want {
		t.Errorf("language sample = %q, want the message as the gateway receives it", calls[0].sample)
	}
	if _, _, calls := completer.sent(); calls != 0 {
		t.Fatalf("a held message reached the gateway %d times", calls)
	}
	if _, err := service.SendMessage(context.Background(), owner, "", conversation.ID, "", "", "Autre", nil); !errors.Is(err, domain.ErrReviewPending) {
		t.Errorf("SendMessage() while held error = %v, want ErrReviewPending", err)
	}

	reply, err := service.ConfirmMessage(context.Background(), owner, "", conversation.ID, held.ID)
	if err != nil || reply.Status != domain.StatusPending {
		t.Fatalf("ConfirmMessage() = %+v, %v", reply, err)
	}
	final, _ := follow(t, service, conversation.ID, reply.ID)
	_, turns, _ := completer.sent()
	if final.Status != domain.StatusComplete || len(turns) != 1 || !strings.HasPrefix(turns[0].Content, "Je suis Jean\n\n") || strings.Contains(turns[0].Content, jean) {
		t.Errorf("sent %+v, final %+v, want the texts as typed", turns, final)
	}
	if _, err := service.ConfirmMessage(context.Background(), owner, "", conversation.ID, held.ID); !errors.Is(err, domain.ErrNoReview) {
		t.Errorf("second ConfirmMessage() error = %v, want ErrNoReview", err)
	}
}

func TestAWithdrawnMessageIsGivenBackAsADraft(t *testing.T) {
	store := newFakeStore()
	service := newPreviewService(t, &fakeCompleter{}, store, &fakePseudonymizer{}, previewProfiles{}, nil)
	conversation, held, err := service.StartConversation(context.Background(), owner, "", "acme/large", "", "Je suis Jean", []domain.Upload{{Name: "cv.txt", Data: []byte("CV")}})
	if err != nil || held.Status != domain.StatusReview {
		t.Fatalf("StartConversation() = %+v, %v", held, err)
	}
	draft, err := service.WithdrawMessage(context.Background(), owner, conversation.ID, held.ID)
	if err != nil {
		t.Fatalf("WithdrawMessage() error = %v", err)
	}
	if draft.Content != "Je suis Jean" || draft.Model != "acme/large" || !draft.ConversationDeleted || !slices.Equal(draft.Documents, []string{"cv.txt"}) {
		t.Errorf("draft = %+v", draft)
	}
	if _, err := service.WithdrawMessage(context.Background(), owner, conversation.ID, held.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("second WithdrawMessage() error = %v, want the conversation gone", err)
	}
}

func TestMessagesTheGatewayDoesNotPseudonymizeAreSentAtOnce(t *testing.T) {
	tests := map[string]struct {
		model         string
		profiles      previewProfiles
		pseudonymizer *fakePseudonymizer
		content       string
		logged        string
	}{
		"nothing detected":      {"acme/large", previewProfiles{}, &fakePseudonymizer{}, "Bonjour", ""},
		"no pseudonymizer step": {"acme/small", previewProfiles{}, &fakePseudonymizer{}, "Je suis Jean", ""},
		"unreadable profile":    {"acme/large", previewProfiles{err: fmt.Errorf("%w: status 503", domain.ErrProfileUnavailable)}, &fakePseudonymizer{}, "Je suis Jean", "chat model profile unavailable; sending without preview"},
		"engine error":          {"acme/large", previewProfiles{}, &fakePseudonymizer{err: errors.New("no model for language es")}, "Je suis Jean", "chat message pseudonymization preview failed; sending without preview"},
		"engine not loaded":     {"acme/large", previewProfiles{}, &fakePseudonymizer{err: errors.New("no pseudonymization model for the engine indecis")}, "Je suis Jean", "chat message pseudonymization preview failed; sending without preview"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			completer := &fakeCompleter{deltas: []string{"Bonjour"}}
			service := newPreviewService(t, completer, newFakeStore(), tt.pseudonymizer, tt.profiles, &logs)
			conversation, reply, err := service.StartConversation(context.Background(), owner, "", tt.model, "", tt.content, nil)
			if err != nil || reply.Status != domain.StatusPending {
				t.Fatalf("StartConversation() = %+v, %v, want a pending reply", reply, err)
			}
			if final, _ := follow(t, service, conversation.ID, reply.ID); final.Status != domain.StatusComplete {
				t.Errorf("final reply = %+v", final)
			}
			if !strings.Contains(logs.String(), tt.logged) || strings.Contains(logs.String(), "Jean") {
				t.Errorf("logs = %q, want %q without the message", logs.String(), tt.logged)
			}
		})
	}
}

func TestOnlyTheConfigurationsTheGatewayUsesArePreviewed(t *testing.T) {
	// The gateway passes a request through a pseudonymizer it cannot
	// configure: only the virtual model's step is left to preview.
	pseudonymizer := &fakePseudonymizer{invalid: `{"language":"fr"}`}
	service := newPreviewService(t, &fakeCompleter{}, newFakeStore(), pseudonymizer, previewProfiles{}, nil)
	if _, held, err := service.StartConversation(context.Background(), owner, "", "acme/large", "", "Je suis Jean", nil); err != nil || held.Status != domain.StatusReview {
		t.Fatalf("StartConversation() = %+v, %v", held, err)
	}
	if calls := pseudonymizer.recorded(); len(calls) != 1 || len(calls[0].steps) != 1 || calls[0].steps[0].Source != "large" {
		t.Errorf("calls = %+v, want the usable step only", calls)
	}
}

func TestSendMessagePreviewsWithTheConversationsModelAndHistory(t *testing.T) {
	store := newFakeStore()
	pseudonymizer := &fakePseudonymizer{}
	service := newPreviewService(t, &fakeCompleter{deltas: []string{"Oui"}}, store, pseudonymizer, previewProfiles{}, nil)
	conversation, reply, err := service.StartConversation(context.Background(), owner, "", "acme/large", "", "Bonjour", nil)
	if err != nil {
		t.Fatal(err)
	}
	follow(t, service, conversation.ID, reply.ID)

	held, err := service.SendMessage(context.Background(), owner, "", conversation.ID, "", "", "Et Jean ?", nil)
	if err != nil || held.Status != domain.StatusReview {
		t.Fatalf("SendMessage() = %+v, %v, want a held message", held, err)
	}
	calls := pseudonymizer.recorded()
	if last := calls[len(calls)-1]; last.sample != "Bonjour\nEt Jean ?" {
		t.Errorf("language sample = %q, want the member turns of the conversation", last.sample)
	}
}

func TestModelChoiceSaysAProfileWithARefusedConfigurationIsNotExact(t *testing.T) {
	service := newPreviewService(t, &fakeCompleter{}, newFakeStore(), &fakePseudonymizer{invalid: `{"language":"fr"}`}, previewProfiles{}, nil)
	choice, err := service.ModelChoice(context.Background(), owner, "")
	if err != nil {
		t.Fatal(err)
	}
	if large := choice.Profiles["acme/large"]; large.Exact || len(large.StepsOf(domain.PluginPseudonymizer)) != 2 {
		t.Errorf("acme/large profile = %+v, want its steps, not exact", large)
	}
	if small := choice.Profiles["acme/small"]; !small.Exact {
		t.Errorf("acme/small profile = %+v, want an exact one", small)
	}
}

func TestThePreviewRunsOnlyWithinTheMembersAllowance(t *testing.T) {
	hold := make(chan struct{})
	defer close(hold)
	pseudonymizer := &fakePseudonymizer{}
	service := newPreviewService(t, &fakeCompleter{hold: hold}, newFakeStore(), pseudonymizer, previewProfiles{}, nil)
	for range MaxConcurrentReplies {
		if _, _, err := service.StartConversation(context.Background(), owner, "", "acme/small", "", "Bonjour", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := service.StartConversation(context.Background(), owner, "", "acme/large", "", "Je suis Jean", nil); !errors.Is(err, domain.ErrTooManyReplies) {
		t.Fatalf("StartConversation() beyond the allowance error = %v, want ErrTooManyReplies", err)
	}
	if calls := pseudonymizer.recorded(); len(calls) != 0 {
		t.Errorf("the preview ran %d times beyond the allowance", len(calls))
	}
}

func TestAHeldMessageGivesItsPlaceBack(t *testing.T) {
	pseudonymizer := &fakePseudonymizer{}
	service := newPreviewService(t, &fakeCompleter{}, newFakeStore(), pseudonymizer, previewProfiles{}, nil)
	var conversation domain.Conversation
	for range MaxConcurrentReplies + 1 {
		started, held, err := service.StartConversation(context.Background(), owner, "", "acme/large", "", "Je suis Jean", nil)
		if err != nil || held.Status != domain.StatusReview {
			t.Fatalf("StartConversation() = %+v, %v, want a held message within the allowance", held, err)
		}
		conversation = started
	}
	calls := len(pseudonymizer.recorded())
	if _, err := service.SendMessage(context.Background(), owner, "", conversation.ID, "", "", "Et Jean ?", nil); !errors.Is(err, domain.ErrReviewPending) {
		t.Fatalf("SendMessage() while held error = %v, want ErrReviewPending", err)
	}
	if len(pseudonymizer.recorded()) != calls {
		t.Error("the preview ran for a conversation whose message is held")
	}
}
