package httpadapter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/beewii/chat/internal/adapter/driven/documents"
	"github.com/beewii/chat/internal/adapter/driven/xolo"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	chatdriven "github.com/beewii/chat/internal/core/chat/port/driven"
	chatservice "github.com/beewii/chat/internal/core/chat/service"
)

// memoryChatStore keeps the conversation store contract in memory.
type memoryChatStore struct {
	// claimErr, finishErr and readErr fail ClaimReply, FinishReply and
	// Conversation, as a database outage would.
	claimErr      error
	finishErr     error
	readErr       error
	mu            sync.Mutex
	conversations []*memoryConversation
	nextID        int64
}

type memoryConversation struct {
	conversation chatdomain.Conversation
	owner        chatdomain.Owner
	messages     []chatdomain.Message
	claimed      map[int64]string
}

func (s *memoryChatStore) pending(conversationID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, stored := range s.conversations {
		if stored.conversation.ID == conversationID {
			return len(stored.messages) > 0 && stored.messages[len(stored.messages)-1].Status == chatdomain.StatusPending
		}
	}
	return false
}

func (s *memoryChatStore) RegenerateReply(_ context.Context, owner chatdomain.Owner, conversationID string, replyID int64) (chatdomain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.find(owner, conversationID)
	if err != nil {
		return chatdomain.Message{}, err
	}
	last := stored.messages[len(stored.messages)-1]
	switch {
	case last.Status == chatdomain.StatusPending:
		return chatdomain.Message{}, chatdomain.ErrReplyInProgress
	case last.ID != replyID || last.Role != chatdomain.RoleAssistant:
		return chatdomain.Message{}, chatdomain.ErrNotLatestReply
	}
	s.nextID++
	reply := chatdomain.Message{ID: s.nextID, Role: chatdomain.RoleAssistant, Status: chatdomain.StatusPending}
	stored.messages[len(stored.messages)-1] = reply
	return reply, nil
}

func (s *memoryChatStore) find(owner chatdomain.Owner, id string) (*memoryConversation, error) {
	for _, stored := range s.conversations {
		if stored.conversation.ID == id && stored.owner == owner {
			return stored, nil
		}
	}
	return nil, chatdomain.ErrNotFound
}

// turn stores a member message and its pending reply, which it returns, or
// a held message alone.
func (s *memoryChatStore) turn(stored *memoryConversation, message chatdomain.MemberMessage) chatdomain.Message {
	stored.conversation.UpdatedAt = time.Now()
	s.nextID++
	member := chatdomain.Message{ID: s.nextID, Role: chatdomain.RoleUser, Status: chatdomain.StatusComplete, Content: message.Content, Documents: message.Documents, Replacements: message.Replacements, Model: message.Model, Collection: message.Collection}
	stored.conversation.Model, stored.conversation.Collection = message.Model, message.Collection
	if message.Held {
		member.Status, member.Preview = chatdomain.StatusReview, message.Preview
		stored.messages = append(stored.messages, member)
		return member
	}
	s.nextID++
	stored.messages = append(stored.messages, member, chatdomain.Message{ID: s.nextID, Role: chatdomain.RoleAssistant, Status: chatdomain.StatusPending})
	return stored.messages[len(stored.messages)-1]
}

func (s *memoryChatStore) CreateConversation(_ context.Context, owner chatdomain.Owner, conversation chatdomain.NewConversation, first chatdomain.MemberMessage) (chatdomain.Conversation, chatdomain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored := &memoryConversation{conversation: chatdomain.Conversation{ID: fmt.Sprintf("00000000-0000-0000-0000-%012d", len(s.conversations)+1), Title: conversation.Title, Model: conversation.Model, Collection: conversation.Collection}, owner: owner, claimed: map[int64]string{}}
	s.conversations = append([]*memoryConversation{stored}, s.conversations...)
	first.Model, first.Collection = conversation.Model, conversation.Collection
	reply := s.turn(stored, first)
	return stored.conversation, reply, nil
}

func (s *memoryChatStore) SubmitMessage(_ context.Context, owner chatdomain.Owner, conversationID string, message chatdomain.MemberMessage) (chatdomain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.find(owner, conversationID)
	if err != nil {
		return chatdomain.Message{}, err
	}
	switch stored.messages[len(stored.messages)-1].Status {
	case chatdomain.StatusPending:
		return chatdomain.Message{}, chatdomain.ErrReplyInProgress
	case chatdomain.StatusReview:
		return chatdomain.Message{}, chatdomain.ErrReviewPending
	}
	return s.turn(stored, message), nil
}

// held returns the held message of a conversation.
func (s *memoryChatStore) held(owner chatdomain.Owner, conversationID string, messageID int64) (*memoryConversation, int, error) {
	stored, err := s.find(owner, conversationID)
	if err != nil {
		return nil, 0, err
	}
	i := slices.IndexFunc(stored.messages, func(message chatdomain.Message) bool {
		return message.ID == messageID && message.Status == chatdomain.StatusReview
	})
	if i < 0 {
		return nil, 0, chatdomain.ErrNoReview
	}
	return stored, i, nil
}

func (s *memoryChatStore) ConfirmMessage(_ context.Context, owner chatdomain.Owner, conversationID string, messageID int64) (chatdomain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, i, err := s.held(owner, conversationID, messageID)
	if err != nil {
		return chatdomain.Message{}, err
	}
	stored.messages[i].Status, stored.messages[i].Preview = chatdomain.StatusComplete, ""
	for j := range stored.messages[i].Documents {
		stored.messages[i].Documents[j].Preview = ""
	}
	s.nextID++
	stored.messages = append(stored.messages, chatdomain.Message{ID: s.nextID, Role: chatdomain.RoleAssistant, Status: chatdomain.StatusPending})
	return stored.messages[len(stored.messages)-1], nil
}

func (s *memoryChatStore) WithdrawMessage(_ context.Context, owner chatdomain.Owner, conversationID string, messageID int64) (chatdomain.Draft, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, i, err := s.held(owner, conversationID, messageID)
	if err != nil {
		return chatdomain.Draft{}, err
	}
	draft := chatdomain.Draft{Content: stored.messages[i].Content, Model: stored.messages[i].Model, Collection: stored.messages[i].Collection}
	for _, document := range stored.messages[i].Documents {
		draft.Documents = append(draft.Documents, document.Name)
	}
	stored.messages = slices.Delete(stored.messages, i, i+1)
	if len(stored.messages) == 0 {
		s.conversations = slices.DeleteFunc(s.conversations, func(c *memoryConversation) bool { return c == stored })
		draft.ConversationDeleted = true
	} else {
		stored.conversation.Model, stored.conversation.Collection = chatdomain.ChoiceOf(stored.messages, stored.messages[len(stored.messages)-1].ID)
	}
	return draft, nil
}

func (s *memoryChatStore) ClaimReply(_ context.Context, owner chatdomain.Owner, conversationID string, replyID int64, _ time.Duration) (chatdomain.Conversation, []chatdomain.Message, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimErr != nil {
		return chatdomain.Conversation{}, nil, "", s.claimErr
	}
	stored, err := s.find(owner, conversationID)
	if err != nil {
		return chatdomain.Conversation{}, nil, "", err
	}
	for _, message := range stored.messages {
		if message.ID == replyID && message.Role == chatdomain.RoleAssistant {
			token := ""
			if message.Status == chatdomain.StatusPending && stored.claimed[replyID] == "" {
				token = fmt.Sprintf("claim-%d", replyID)
				stored.claimed[replyID] = token
			}
			return stored.conversation, append([]chatdomain.Message(nil), stored.messages...), token, nil
		}
	}
	return chatdomain.Conversation{}, nil, "", chatdomain.ErrNotFound
}

func (s *memoryChatStore) FinishReply(_ context.Context, owner chatdomain.Owner, conversationID string, replyID int64, token string, reply chatdomain.Reply) (chatdomain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finishErr != nil {
		return chatdomain.Message{}, s.finishErr
	}
	stored, err := s.find(owner, conversationID)
	if err != nil {
		return chatdomain.Message{}, err
	}
	for i, message := range stored.messages {
		if message.ID == replyID {
			if message.Status == chatdomain.StatusPending && stored.claimed[replyID] == token {
				delete(stored.claimed, replyID)
				message.Status, message.Failure, message.Content, message.Citations, message.ServedModel = reply.Status, reply.Failure, reply.Content, reply.Citations, reply.ServedModel
				stored.messages[i] = message
			}
			return message, nil
		}
	}
	return chatdomain.Message{}, chatdomain.ErrNotFound
}

func (s *memoryChatStore) Conversation(_ context.Context, owner chatdomain.Owner, conversationID string) (chatdomain.Conversation, []chatdomain.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readErr != nil {
		return chatdomain.Conversation{}, nil, s.readErr
	}
	stored, err := s.find(owner, conversationID)
	if err != nil {
		return chatdomain.Conversation{}, nil, err
	}
	return stored.conversation, append([]chatdomain.Message(nil), stored.messages...), nil
}

func (s *memoryChatStore) ListConversations(_ context.Context, owner chatdomain.Owner, limit int) ([]chatdomain.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var conversations []chatdomain.Conversation
	for _, stored := range s.conversations {
		if stored.owner == owner && len(conversations) < limit {
			conversations = append(conversations, stored.conversation)
		}
	}
	return conversations, nil
}

func (s *memoryChatStore) SearchConversations(_ context.Context, owner chatdomain.Owner, query string, limit int) ([]chatdomain.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var conversations []chatdomain.Conversation
	for _, stored := range s.conversations {
		if stored.owner == owner && len(conversations) < limit && strings.Contains(strings.ToLower(stored.conversation.Title), strings.ToLower(query)) {
			conversations = append(conversations, stored.conversation)
		}
	}
	return conversations, nil
}

func (s *memoryChatStore) RenameConversation(_ context.Context, owner chatdomain.Owner, conversationID, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.find(owner, conversationID)
	if err != nil {
		return err
	}
	stored.conversation.Title = title
	return nil
}

func (s *memoryChatStore) DeleteConversation(_ context.Context, owner chatdomain.Owner, conversationID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.find(owner, conversationID)
	if err != nil {
		return err
	}
	s.conversations = slices.DeleteFunc(s.conversations, func(c *memoryConversation) bool { return c == stored })
	return nil
}

// fakeXolo serves a model list and streamed completions. A non-zero
// completionStatus answers completions with that error status instead.
type fakeXolo struct {
	mu               sync.Mutex
	models           string
	modelsStatus     int
	completionStatus int
	reply            string
	// served, when set, is the model its chunks name as serving the reply.
	served string
	// hold, when set, keeps a completion open after its first fragment.
	hold chan struct{}
	// then, when set, is a second fragment sent once hold releases, after
	// which thenHold, when set, keeps the completion open again.
	then       string
	thenHold   chan struct{}
	requests   []string
	modelLists int
}

// update changes the gateway under its lock, since replies run beside the
// test.
func (x *fakeXolo) update(change func(*fakeXolo)) {
	x.mu.Lock()
	defer x.mu.Unlock()
	change(x)
}

func (x *fakeXolo) lastRequest() string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.requests[len(x.requests)-1]
}

func (x *fakeXolo) listed() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.modelLists
}

func (x *fakeXolo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	x.mu.Lock()
	switch r.URL.Path {
	case "/api/v1/models":
		x.modelLists++
		status, models := x.modelsStatus, x.models
		x.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		_, _ = io.WriteString(w, models)
	case "/api/v1/chat/completions":
		body, _ := io.ReadAll(r.Body)
		x.requests = append(x.requests, string(body))
		status, reply, hold, served, then, thenHold := x.completionStatus, x.reply, x.hold, x.served, x.then, x.thenHold
		x.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"message":"refused"}}`)
			return
		}
		fields := map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": reply}}}}
		if served != "" {
			fields["model"] = served
		}
		chunk, _ := json.Marshal(fields)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk)
		for _, wait := range []chan struct{}{hold, thenHold} {
			if wait == nil {
				break
			}
			w.(http.Flusher).Flush()
			select {
			case <-wait:
			case <-r.Context().Done():
				return
			}
			if then == "" {
				break
			}
			next, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": then}}}})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", next)
			then = ""
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	default:
		x.mu.Unlock()
		http.NotFound(w, r)
	}
}

// syncBuffer collects the logs that replies write beside the test.
type syncBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

const chatModels = `{"data":[
	{"id":"acme/small","name":"Small","description":"Rapide et économe","context_length":32000,
	 "architecture":{"input_modalities":["text"],"output_modalities":["text"]},"supported_parameters":["tools"],
	 "pricing":{"prompt":0.0001,"completion":0.0003},"xolo":{"capabilities_declared":true,"currency":"EUR"}},
	{"id":"acme/large","name":"Large","architecture":{"output_modalities":["text"]}}
]}`

type chatFixture struct {
	handler http.Handler
	xolo    *fakeXolo
	store   *memoryChatStore
	logs    *syncBuffer
}

func newChatFixture(t *testing.T) chatFixture {
	t.Helper()
	return newChatFixtureWithProfiles(t, nil)
}

// newChatFixtureWithProfiles reads the profiles of the models from profiles
// when it is set.
func newChatFixtureWithProfiles(t *testing.T, profiles chatdriven.ModelProfiles) chatFixture {
	t.Helper()
	return newChatFixtureWithPreview(t, profiles, nil)
}

// newChatFixtureWithPreview also previews messages with pseudonymizer when it
// is set.
func newChatFixtureWithPreview(t *testing.T, profiles chatdriven.ModelProfiles, pseudonymizer chatdriven.Pseudonymizer) chatFixture {
	t.Helper()
	return newChatFixtureWithImages(t, profiles, pseudonymizer, nil)
}

// newChatFixtureWithImages also lets replies show the images of origins when
// it is set.
func newChatFixtureWithImages(t *testing.T, profiles chatdriven.ModelProfiles, pseudonymizer chatdriven.Pseudonymizer, origins imageOriginManager) chatFixture {
	t.Helper()
	gateway := &fakeXolo{models: chatModels, reply: "Bonjour, que puis-je faire ?"}
	server := httptest.NewServer(gateway)
	t.Cleanup(server.Close)
	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	client := xolo.New(server.URL+"/api/v1", "token", server.Client(), time.Second)
	store := &memoryChatStore{}
	chat := chatservice.New(client, client, store, chatservice.Options{DefaultModel: "acme/large", MaxMessageBytes: 1024, TextExtractor: documents.Extractor{}, MaxDocumentTextBytes: 4096, Logger: logger, Profiles: profiles, Pseudonymizer: pseudonymizer})
	t.Cleanup(func() { _ = chat.Close(context.Background()) })
	auth, tenancy := defaultFakes()
	handler := NewHandler(Options{DefaultLocale: "fr",
		Logger: logger, Readiness: fakeReadiness{}, Auth: auth, Tenancy: tenancy, BaseURL: "http://app.localhost:8080",
		SessionTTL: time.Hour, AuthRequestTTL: 10 * time.Minute, AuthHandoffTTL: time.Minute, AuthRateLimitPerClient: 30, AuthRateLimitGlobal: 100, Development: true,
		Chat: chat, MaxAttachmentBytes: testAttachmentBytes, ImageOrigins: origins,
	})
	return chatFixture{handler: handler, xolo: gateway, store: store, logs: logs}
}

func (f chatFixture) post(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://demo.localhost"+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(session())
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

// htmxPost posts form as htmx does for a boosted form.
func (f chatFixture) htmxPost(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://demo.localhost"+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Boosted", "true")
	req.AddCookie(session())
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

// sentLocation is the conversation an accepted message redirects to,
// without the #sent fragment that tells chat.js the draft was stored.
func sentLocation(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	path, sent := strings.CutSuffix(rec.Header().Get("Location"), "#sent")
	if rec.Code != http.StatusSeeOther || !sent {
		t.Fatalf("send status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	return path
}

// start begins a conversation, waits for its reply and returns its path.
func (f chatFixture) start(t *testing.T, message string) string {
	t.Helper()
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {message}})
	location := rec.Header().Get("Location")
	// The fragment tells chat.js that the server stored the draft.
	path, sent := strings.CutSuffix(location, "#sent")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(location, "/o/main/chat/") || !sent {
		t.Fatalf("start status=%d location=%q body=%s", rec.Code, location, rec.Body.String())
	}
	f.settle(t, path)
	return path
}

// settle waits until the conversation at path holds no pending reply.
func (f chatFixture) settle(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for f.store.pending(strings.TrimPrefix(path, "/o/main/chat/")) {
		if time.Now().After(deadline) {
			t.Fatalf("the reply of %s is still pending", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestOrganizationHomeLeadsToTheChat(t *testing.T) {
	f := newChatFixture(t)
	rec := pageRequest(t, f.handler, "/o/main/", false)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/o/main/chat" {
		t.Fatalf("home status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := request(t, f.handler, http.MethodGet, "http://demo.localhost/o/main/chat", nil); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/sign-in") {
		t.Fatalf("anonymous chat status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestNewChatOffersTheGatewayModels(t *testing.T) {
	f := newChatFixture(t)
	full, fragment := pageBodies(t, f.handler, "/o/main/chat")
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			"<title>Nouvelle conversation - Main - Chat</title>", `<h1 id="page-heading" class="sr-text">Nouvelle conversation</h1>`, "Bonjour.",
			"Vos conversations dans Main ne sont visibles que par vous.",
			`action="/o/main/chat"`, `name="message"`, `name="model"`, `value="acme/small">Small</option>`, `value="acme/large" selected>Large</option>`,
			// The menu shows the same data as the select, at the moment of
			// the choice; chat.js reveals it.
			"data-model-select", "data-model-trigger", `aria-label="Modèle : Large. Changer de modèle"`, `aria-haspopup="dialog"`,
			`id="model-dialog"`, "Choisir un modèle", `id="model-search"`, `data-capability-filter="vision"`, "2 modèles disponibles",
			`data-model-option="acme/small"`, `data-capabilities="tools"`, "Aucun modèle ne correspond",
			"Rapide et économe", "Utilise des outils", "Contexte 32 000 tokens", "0,10 € / 0,30 € par million de tokens (entrée / sortie)", "Non communiqué par la passerelle",
			"Le modèle s&#39;applique au message envoyé : vous pouvez en changer avant chaque message.",
			`aria-label="Envoyer"`, `title="Envoyer (Entrée)"`, "rounded-4xl",
			`href="/o/main/chat"`, ">Nouvelle conversation<",
		)
		assertContains(t, body, "Aucune conversation pour l&#39;instant.", `href="/o/main/chat/search"`, `aria-keyshortcuts="Control+K"`)
		refuteContains(t, body, ` href="/o/main/"`, `id="conversations-today"`, "data-model-pseudonymization", "Pseudonymisation", "Comparer les modèles disponibles")
	}

	// A named member is greeted by first name.
	if got := greeting(context.Background(), "Camille"); got != "Bonjour Camille." {
		t.Errorf("greeting = %q", got)
	}
}

func TestConversationGetsItsReplyAndKeepsItsHistory(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour <b>le</b> monde")
	for _, htmx := range []bool{false, true} {
		if cache := pageRequest(t, f.handler, path, htmx).Header().Get("Cache-Control"); cache != "no-store" {
			t.Fatalf("conversation cache control (htmx=%v) = %q", htmx, cache)
		}
	}
	if rec := f.post(t, path+"/messages", url.Values{"message": {""}}); rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("refused send cache control = %q", rec.Header().Get("Cache-Control"))
	}
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			"<title>Bonjour &lt;b&gt;le&lt;/b&gt; monde - Main - Chat</title>", `aria-label="Votre message"`, "Bonjour &lt;b&gt;le&lt;/b&gt; monde",
			`aria-label="Réponse de Small"`, "Bonjour, que puis-je faire ?", `action="`+path+`/messages"`,
			`aria-label="Historique des conversations"`, `id="conversations-today"`, "Aujourd&#39;hui", `href="`+path+`"`, `aria-current="page"`,
			// The next message starts from the conversation's model; another
			// one tells that it receives the whole conversation.
			`id="composer-model" name="model"`, `value="acme/small" selected>Small</option>`, `value="acme/large">Large</option>`,
			`id="composer-switch" role="status" data-switch-from="acme/small" hidden`, "Un autre modèle reçoit toute la conversation, documents compris, avec ses propres règles de pseudonymisation.",
			// Without JavaScript the select changes unseen: a notice says
			// it ahead.
			`<noscript><p class="m-0 flex items-start`, "Si vous choisissez un autre modèle, il reçoit toute la conversation",
		)
		refuteContains(t, body, "<b>le</b>", "Relancer la réponse")
	}

	f.xolo.update(func(x *fakeXolo) { x.reply = "Second" })
	if rec := f.post(t, path+"/messages", url.Values{"message": {"Et ensuite ?"}}); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path+"#sent" {
		t.Fatalf("send status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	f.settle(t, path)
	body := pageRequest(t, f.handler, path, false).Body.String()
	assertContains(t, body, "Et ensuite ?", "Second")
	last := f.xolo.lastRequest()
	for _, want := range []string{`"model":"acme/small"`, `"content":"Bonjour \u003cb\u003ele\u003c/b\u003e monde"`, `"role":"assistant","content":"Bonjour, que puis-je faire ?"`, `"content":"Et ensuite ?"`} {
		if !strings.Contains(last, want) {
			t.Errorf("history sent to the gateway misses %s: %s", want, last)
		}
	}
	if strings.Contains(f.logs.String(), "Bonjour") || strings.Contains(f.logs.String(), "ensuite") {
		t.Fatalf("logs carry message content: %s", f.logs.String())
	}

	// Another model answers the whole conversation; each reply keeps the
	// name of the model it came from, in the page and in the export.
	f.xolo.update(func(x *fakeXolo) { x.reply = "Troisième" })
	if rec := f.post(t, path+"/messages", url.Values{"model": {"acme/large"}, "message": {"Et vous ?"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("switched send status=%d", rec.Code)
	}
	f.settle(t, path)
	last = f.xolo.lastRequest()
	for _, want := range []string{`"model":"acme/large"`, `"content":"Bonjour \u003cb\u003ele\u003c/b\u003e monde"`, `"content":"Second"`, `"content":"Et vous ?"`} {
		if !strings.Contains(last, want) {
			t.Errorf("switched history misses %s: %s", want, last)
		}
	}
	full, fragment = pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		thread := body[strings.Index(body, "data-thread"):]
		if small, large := strings.Count(thread, `aria-label="Réponse de Small"`), strings.Count(thread, `aria-label="Réponse de Large"`); small != 2 || large != 1 {
			t.Errorf("replies of Small = %d, of Large = %d, want 2 and 1", small, large)
		}
		assertContains(t, body, `value="acme/large" selected>Large</option>`, `data-switch-from="acme/large" hidden`)
	}
	assertContains(t, pageRequest(t, f.handler, path+"/export", false).Body.String(), "**Small :**\n\nSecond", "**Large :**\n\nTroisième")

	// A model the gateway does not list keeps the draft and its choice.
	rec := f.post(t, path+"/messages", url.Values{"model": {"acme/gone"}, "message": {"Ailleurs"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown model status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), "Choisissez un modèle proposé par la passerelle.", ">Ailleurs</textarea>", `value="acme/large" selected>Large</option>`)
}

func TestComposerRefusalsKeepTheDraft(t *testing.T) {
	f := newChatFixture(t)
	for name, tt := range map[string]struct {
		form   url.Values
		status int
		want   string
	}{
		"empty":         {url.Values{"model": {"acme/small"}, "message": {"   "}}, http.StatusUnprocessableEntity, "Saisissez un message."},
		"NUL":           {url.Values{"model": {"acme/small"}, "message": {"a\x00b"}}, http.StatusUnprocessableEntity, "Saisissez un message en texte valide."},
		"too long":      {url.Values{"model": {"acme/small"}, "message": {strings.Repeat("a", 1025)}}, http.StatusUnprocessableEntity, "Le message est trop long."},
		"unknown model": {url.Values{"model": {"acme/other"}, "message": {"Brouillon gardé"}}, http.StatusUnprocessableEntity, "Choisissez un modèle proposé par la passerelle."},
	} {
		t.Run(name, func(t *testing.T) {
			rec := f.post(t, "/o/main/chat", tt.form)
			if rec.Code != tt.status {
				t.Fatalf("status=%d", rec.Code)
			}
			assertContains(t, rec.Body.String(), tt.want, `role="alert"`, `aria-invalid="true"`)
			if name == "unknown model" {
				assertContains(t, rec.Body.String(), ">Brouillon gardé</textarea>", `value="acme/large" selected>`)
			}
		})
	}
	small := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {""}})
	assertContains(t, small.Body.String(), `value="acme/small" selected>`)
	if len(f.store.conversations) != 0 {
		t.Fatalf("refused messages created %d conversations", len(f.store.conversations))
	}
}

func TestFailedRepliesExplainTheirKind(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusUnauthorized:          "Demande refusée par la passerelle",
		http.StatusTooManyRequests:       "Quota ou limite de débit atteint",
		http.StatusNotFound:              "Modèle indisponible",
		http.StatusRequestEntityTooLarge: "Conversation trop longue",
		http.StatusBadGateway:            "Réponse impossible",
		http.StatusServiceUnavailable:    "Réponse impossible",
	} {
		t.Run(want, func(t *testing.T) {
			f := newChatFixture(t)
			f.xolo.update(func(x *fakeXolo) { x.completionStatus = status })
			path := f.start(t, "Question confidentielle")
			body := pageRequest(t, f.handler, path, false).Body.String()
			assertContains(t, body, "Question confidentielle", want, `role="alert"`)
			if rec := f.post(t, path+"/messages", url.Values{"message": {"Encore"}}); rec.Code != http.StatusSeeOther {
				t.Fatalf("a failed reply blocks the next message: status=%d", rec.Code)
			}
			if strings.Contains(f.logs.String(), "confidentielle") {
				t.Fatalf("logs carry message content: %s", f.logs.String())
			}
		})
	}
}

func TestGatewayTroubleKeepsTheChatReadable(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")

	f.xolo.update(func(x *fakeXolo) { x.modelsStatus = http.StatusBadGateway })
	body := pageRequest(t, f.handler, "/o/main/chat", false).Body.String()
	assertContains(t, body, "Aucun modèle ne peut répondre", "La passerelle de modèles est injoignable.", "Aucun modèle disponible : la saisie est désactivée.", `href="`+path+`"`)
	if !strings.Contains(body, `<textarea id="composer"`) || !strings.Contains(body, "disabled") {
		t.Fatal("composer is not disabled")
	}
	assertContains(t, pageRequest(t, f.handler, path, false).Body.String(), "Bonjour, que puis-je faire ?")
	lists := f.xolo.listed()
	if rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Gardé"}}); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), ">Gardé</textarea>") || !strings.Contains(rec.Body.String(), "est injoignable") {
		t.Fatalf("start during an outage status=%d", rec.Code)
	}
	if asked := f.xolo.listed() - lists; asked != 1 {
		t.Fatalf("a refused start listed the models %d times, want once", asked)
	}

	f.xolo.update(func(x *fakeXolo) { x.modelsStatus = http.StatusUnauthorized })
	assertContains(t, pageRequest(t, f.handler, "/o/main/chat", false).Body.String(), "a refusé les identifiants")
	f.xolo.update(func(x *fakeXolo) { x.modelsStatus, x.models = 0, `{"data":[]}` })
	assertContains(t, pageRequest(t, f.handler, "/o/main/chat", false).Body.String(), "ne propose aucun modèle")
	body = pageRequest(t, f.handler, path, false).Body.String()
	assertContains(t, body, "Le modèle de cette conversation n&#39;est plus disponible.</strong>", "Aucun modèle disponible : la saisie est désactivée.")
	if !regexp.MustCompile(`<textarea[^>]*\sdisabled[\s>]`).MatchString(body) {
		t.Fatal("composer takes input without any model")
	}
}

// A conversation whose model the gateway withdrew goes on with another one,
// preselected, which receives the whole conversation.
func TestAConversationWhoseModelIsGoneGoesOnWithAnother(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	f.xolo.update(func(x *fakeXolo) {
		x.models = `{"data":[{"id":"acme/large","name":"Large","architecture":{"output_modalities":["text"]}}]}`
	})
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "Le modèle de cette conversation n&#39;est plus disponible.</strong>",
			"La passerelle ne propose plus le modèle acme/small. Choisissez-en un autre pour continuer : il recevra toute la conversation.",
			"Le modèle de cette conversation n&#39;est plus disponible : choisissez-en un autre.",
			`<input type="hidden" name="model" value="acme/large">`, `id="composer-switch" role="status" data-switch-from="acme/small" class=`,
			`aria-label="Réponse de small"`)
		if regexp.MustCompile(`<textarea[^>]*\sdisabled[\s>]`).MatchString(body) {
			t.Fatal("the composer refuses input")
		}
	}
	if rec := f.post(t, path+"/messages", url.Values{"model": {"acme/large"}, "message": {"Encore"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("send status=%d", rec.Code)
	}
	f.settle(t, path)
	if last := f.xolo.lastRequest(); !strings.Contains(last, `"model":"acme/large"`) || !strings.Contains(last, `"content":"Bonjour"`) {
		t.Fatalf("request = %s, want the whole conversation for acme/large", last)
	}
	// With its one model, no switch is possible: no notice says one.
	refuteContains(t, pageRequest(t, f.handler, path, false).Body.String(), "n&#39;est plus disponible", `id="composer-switch"`, "Si vous choisissez un autre modèle")
}

func TestPendingReplyCanBeResumed(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	conversationID := strings.TrimPrefix(path, "/o/main/chat/")
	owner := f.store.conversations[0].owner
	reply, err := f.store.SubmitMessage(context.Background(), owner, conversationID, chatdomain.MemberMessage{Content: "Resté sans réponse", Model: "acme/small"})
	if err != nil {
		t.Fatal(err)
	}
	full, fragment := pageBodies(t, f.handler, path)
	replyPath := fmt.Sprintf("%s/replies/%d", path, reply.ID)
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `sse-connect="`+replyPath+`/stream"`, `hx-ext="sse,morph"`, `sse-swap="text"`, `hx-swap="morph:innerHTML"`, `aria-busy="true"`,
			`<p role="status" class="reply-progress">`, `<span class="reply-progress-label">Génération en cours</span>`,
			"<noscript>", "Relancer la réponse", `action="`+replyPath+`/generate"`,
			`formaction="`+replyPath+`/stop"`, "Arrêter", "Une réponse est en cours : arrêtez-la")
	}
	assertContains(t, full, `<noscript><meta http-equiv="refresh" content="3"></noscript>`,
		`<script defer src="/assets/vendor/htmx-ext-sse.min.js"></script><script defer src="/assets/vendor/htmx-ext-morph.min.js"></script>`)
	refuteContains(t, pageRequest(t, f.handler, "/o/main/chat", false).Body.String(), `http-equiv="refresh"`)
	rec := f.post(t, path+"/messages", url.Values{"message": {"Trop tôt"}})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), ">Trop tôt</textarea>") {
		t.Fatalf("send during a pending reply status=%d", rec.Code)
	}
	// A refresh would lose the draft the refusal gives back.
	refuteContains(t, rec.Body.String(), `http-equiv="refresh"`)
	if rec := f.post(t, replyPath+"/generate", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
		t.Fatalf("resume status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	f.settle(t, path)
	body := pageRequest(t, f.handler, path, false).Body.String()
	refuteContains(t, body, "Relancer la réponse", "sse-connect", `http-equiv="refresh"`)
	for _, invalid := range []string{"/replies/0/generate", "/replies/abc/generate", "/replies/999/generate"} {
		if rec := f.post(t, path+invalid, nil); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s status=%d", invalid, rec.Code)
		}
	}
}

func TestConversationsArePrivate(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	f.store.conversations[0].owner.UserID = "someone-else"
	for _, rec := range []*httptest.ResponseRecorder{
		pageRequest(t, f.handler, path, false),
		f.post(t, path+"/messages", url.Values{"message": {"x"}}),
		f.post(t, path+"/replies/2/regenerate", nil),
		f.post(t, path+"/replies/2/stop", nil),
		pageRequest(t, f.handler, "/o/main/chat/not-a-conversation", false),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("status=%d", rec.Code)
		}
	}
	refuteContains(t, pageRequest(t, f.handler, "/o/main/chat", false).Body.String(), path)
	// A stream ends with a notice instead, which tells nothing of the
	// conversation.
	events := f.streamEvents(t, path+"/replies/2/stream", "done")
	assertContains(t, events[len(events)-1], "La réponse n&#39;a pas pu être suivie.")
	refuteContains(t, events[len(events)-1], "Bonjour", `id="composer-form"`)
}

func TestChatWithoutGatewaySaysSo(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, true)
	full, fragment := pageBodies(t, handler, "/o/main/chat")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "Aucune passerelle de modèles n&#39;est configurée", ` href="/o/main/"`, "Accueil")
	}
	if rec := request(t, handler, http.MethodPost, "http://demo.localhost/o/main/chat", strings.NewReader("model=a&message=b"), session()); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("start without gateway status=%d", rec.Code)
	}
	if rec := pageRequest(t, handler, "/o/main/", false); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("home without gateway status=%d cache=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

// Xolo lists a model under each name that grants it. A conversation keeps
// working under the name it started with, while a new one offers the model
// once.
func TestModelAliasesStayServedButAreOfferedOnce(t *testing.T) {
	f := newChatFixture(t)
	f.xolo.update(func(x *fakeXolo) { x.models = `{"data":[{"id":"acme/team/default","name":"default"}]}` })
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/team/default"}, "message": {"Bonjour"}})
	path := sentLocation(t, rec)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("start status=%d", rec.Code)
	}
	f.settle(t, path)

	f.xolo.update(func(x *fakeXolo) {
		x.models = `{"data":[{"id":"acme/default","name":"default"},{"id":"acme/team/default","name":"default"}]}`
	})
	conversation := pageRequest(t, f.handler, path, false).Body.String()
	refuteContains(t, conversation, "plus disponible")
	if rec := f.post(t, path+"/messages", url.Values{"message": {"Encore"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("send on an alias status=%d", rec.Code)
	}
	f.settle(t, path)
	picker := pageRequest(t, f.handler, "/o/main/chat", false).Body.String()
	assertContains(t, picker, `value="acme/default"`)
	refuteContains(t, picker, `value="acme/team/default"`)
	if rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/team/default"}, "message": {"Alias"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("start on an alias status=%d", rec.Code)
	}
}

// The message is stored before the reply: when the reply cannot be stored,
// the conversation shows it pending, with its resume action.
func TestStoreFailureLeavesTheReplyPending(t *testing.T) {
	f := newChatFixture(t)
	f.store.mu.Lock()
	f.store.finishErr = errors.New("database unavailable")
	f.store.mu.Unlock()
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Gardé"}})
	path := sentLocation(t, rec)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(path, "/o/main/chat/") {
		t.Fatalf("status=%d location=%q", rec.Code, path)
	}
	waitUntil(t, func() bool { return strings.Contains(f.logs.String(), "chat reply generation") })
	if strings.Contains(f.logs.String(), "Gardé") {
		t.Fatalf("logs = %s", f.logs.String())
	}
	assertContains(t, pageRequest(t, f.handler, path, false).Body.String(), "Gardé", "Relancer la réponse")
}

func waitUntil(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// streamEvents reads a reply stream through a real connection, as a browser
// does, until the "done" event, and returns the events in order.
func (f chatFixture) streamEvents(t *testing.T, path string, until string) []string {
	t.Helper()
	server := httptest.NewServer(f.handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
	req.Host = "demo.localhost"
	req.AddCookie(session())
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("stream status=%d headers=%v", response.StatusCode, response.Header)
	}
	var events []string
	var event strings.Builder
	scanner := bufio.NewScanner(response.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if line != "" {
			event.WriteString(line + "\n")
			continue
		}
		events = append(events, event.String())
		if strings.HasPrefix(event.String(), "event: "+until+"\n") {
			return events
		}
		event.Reset()
	}
	t.Fatalf("stream ended before %q: %q", until, events)
	return nil
}

func TestReplyStreamsItsFragmentsThenTheFinishedMessage(t *testing.T) {
	f := newChatFixture(t)
	hold := make(chan struct{})
	f.xolo.update(func(x *fakeXolo) { x.reply, x.hold = "**Gras** <script>alert(1)</script>", hold })
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Bonjour"}})
	path := sentLocation(t, rec)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("start status=%d", rec.Code)
	}
	conversationID := strings.TrimPrefix(path, "/o/main/chat/")
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()
	stream := fmt.Sprintf("/o/main/chat/%s/replies/%d/stream", conversationID, replyID)

	// The text so far arrives as sanitized Markdown while the reply is still
	// generating.
	first := f.streamEvents(t, stream, "text")
	if want := "event: text\ndata: <p><strong>Gras</strong> &lt;script&gt;alert(1)&lt;/script&gt;</p>\n"; first[len(first)-1] != want {
		t.Fatalf("first event = %q, want %q", first[len(first)-1], want)
	}
	close(hold)
	events := f.streamEvents(t, stream, "done")
	done := events[len(events)-1]
	for _, want := range []string{
		"<strong>Gras</strong>", "&lt;script&gt;alert(1)&lt;/script&gt;", `id="message-`, `aria-busy="false"`, "Régénérer",
		`id="composer-form"`, `hx-swap-oob="true"`, "Envoyer", "group-[.htmx-request]/composer:block",
	} {
		if !strings.Contains(done, want) {
			t.Errorf("done event misses %q: %s", want, done)
		}
	}
	if strings.Contains(done, "<script>") {
		t.Fatalf("done event carries active markup: %s", done)
	}

	// A finished reply streams its final state at once.
	if again := f.streamEvents(t, stream, "done"); len(again) != 1 {
		t.Fatalf("finished reply events = %q", again)
	}
}

// A stream that cannot start, for a conversation that is gone or unreadable,
// still ends with "done": an HTTP error would make the browser reconnect to
// it in a loop.
func TestStreamThatCannotStartEndsWithANotice(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	conversationID := strings.TrimPrefix(path, "/o/main/chat/")
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()
	for _, stream := range []string{"/o/main/chat/" + conversationID + "/replies/0/stream", fmt.Sprintf("/o/main/chat/missing/replies/%d/stream", replyID)} {
		events := f.streamEvents(t, stream, "done")
		assertContains(t, events[len(events)-1], "La réponse n&#39;a pas pu être suivie.")
		refuteContains(t, events[len(events)-1], `id="composer-form"`)
	}
	if strings.Contains(f.logs.String(), "level=ERROR") {
		t.Fatalf("logs = %s", f.logs.String())
	}

	f.store.mu.Lock()
	f.store.readErr = errors.New("database unavailable")
	f.store.mu.Unlock()
	events := f.streamEvents(t, fmt.Sprintf("%s/replies/%d/stream", path, replyID), "done")
	assertContains(t, events[len(events)-1], fmt.Sprintf(`id="message-%d"`, replyID), "La réponse n&#39;a pas pu être suivie.", `href="`+path+`"`,
		"La réponse continue d&#39;être générée sur le serveur : rechargez la conversation pour la retrouver.", "Recharger la conversation", `data-slot="alert"`)
	assertContains(t, f.logs.String(), "level=ERROR", "read streamed conversation")
}

// A reply that is gone before its stream connects, such as one regenerated
// from another tab, ends the stream with a notice: a plain 404 would make
// the browser reconnect to it in a loop.
func TestStreamOfAReplacedReplyEndsWithANotice(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()
	if rec := f.post(t, fmt.Sprintf("%s/replies/%d/regenerate", path, replyID), nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("regenerate status=%d", rec.Code)
	}
	f.settle(t, path)

	events := f.streamEvents(t, fmt.Sprintf("%s/replies/%d/stream", path, replyID), "done")
	if len(events) != 1 {
		t.Fatalf("events = %q", events)
	}
	assertContains(t, events[0], fmt.Sprintf(`id="message-%d"`, replyID), "La réponse n&#39;a pas pu être suivie.", `href="`+path+`"`, `hx-swap-oob="true"`, "data-send")
	refuteContains(t, events[0], "/stop")
	if strings.Contains(f.logs.String(), "level=ERROR") {
		t.Fatalf("logs = %s", f.logs.String())
	}
}

// A member who leaves before the first event ends the stream quietly: the
// cancelled request is no server error.
func TestStreamLeftBeforeItsFirstEventIsNoError(t *testing.T) {
	f := newChatFixture(t)
	hold := make(chan struct{})
	defer close(hold)
	f.xolo.update(func(x *fakeXolo) { x.reply, x.hold = "", hold })
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Bonjour"}})
	path := sentLocation(t, rec)
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()

	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		f.handler.ServeHTTP(w, r)
	}))
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s%s/replies/%d/stream", server.URL, path, replyID), nil)
	req.Host = "demo.localhost"
	req.AddCookie(session())
	requested := make(chan struct{})
	go func() {
		defer close(requested)
		if response, err := server.Client().Do(req); err == nil {
			_ = response.Body.Close()
		}
	}()
	<-entered
	cancel()
	<-requested
	// Close waits for the stream handler to return.
	server.Close()
	if logs := f.logs.String(); strings.Contains(logs, "level=ERROR") {
		t.Fatalf("logs = %s", logs)
	}
}

func TestStopKeepsThePartialReply(t *testing.T) {
	f := newChatFixture(t)
	f.xolo.update(func(x *fakeXolo) { x.reply, x.hold = "Début de réponse", make(chan struct{}) })
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Bonjour"}})
	path := sentLocation(t, rec)
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()
	f.streamEvents(t, fmt.Sprintf("%s/replies/%d/stream", path, replyID), "text")

	if rec := f.post(t, fmt.Sprintf("%s/replies/%d/stop", path, replyID), nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
		t.Fatalf("stop status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	// Stop returns once the stopped reply is stored.
	if f.store.pending(strings.TrimPrefix(path, "/o/main/chat/")) {
		t.Fatal("the reply is still pending after Stop")
	}
	assertContains(t, pageRequest(t, f.handler, path, false).Body.String(), "Début de réponse", "Génération interrompue : la réponse est partielle.", "Régénérer")
}

// A send refused while a reply generates keeps the draft read-only, so Stop
// posts it and the conversation gives it back, ready to send.
func TestStopAfterARefusedSendKeepsTheDraft(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	hold := make(chan struct{})
	defer close(hold)
	f.xolo.update(func(x *fakeXolo) { x.hold = hold })
	if rec := f.post(t, path+"/messages", url.Values{"message": {"Encore"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("send status=%d", rec.Code)
	}
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[3].ID
	f.store.mu.Unlock()

	rec := f.post(t, path+"/messages", url.Values{"message": {"Brouillon gardé"}})
	if rec.Code != http.StatusConflict {
		t.Fatalf("refused send status=%d", rec.Code)
	}
	// The draft stays editable while the reply runs; only sending waits.
	readOnly, disabled := regexp.MustCompile(`<textarea[^>]*\sreadonly[\s>]`), regexp.MustCompile(`<textarea[^>]*\sdisabled[\s>]`)
	if body := rec.Body.String(); readOnly.MatchString(body) || disabled.MatchString(body) || strings.Contains(body, "data-send") {
		t.Fatalf("pending composer textarea = %s", regexp.MustCompile(`<textarea[^>]*>`).FindString(body))
	}
	// The composer posts multipart; Stop sends its fields alone, as the
	// request below does.
	assertContains(t, rec.Body.String(), ">Brouillon gardé</textarea>", fmt.Sprintf(`formaction="%s/replies/%d/stop" formenctype="application/x-www-form-urlencoded"`, path, replyID),
		`aria-label="Arrêter la génération"`, "bg-primary text-primary-foreground")

	rec = f.post(t, fmt.Sprintf("%s/replies/%d/stop", path, replyID), url.Values{"message": {"Brouillon gardé"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("stop status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	body := rec.Body.String()
	assertContains(t, body, ">Brouillon gardé</textarea>", "Génération interrompue : la réponse est partielle.", "data-send")
	refuteContains(t, body, "/stop", `http-equiv="refresh"`)
	if readOnly.MatchString(body) || disabled.MatchString(body) {
		t.Fatalf("composer textarea after Stop = %s", regexp.MustCompile(`<textarea[^>]*>`).FindString(body))
	}
}

// A Stop that leaves a reply pending, such as one from a stale tab, still
// gives back its draft, which the refresh of the page without JavaScript
// would lose.
func TestStopWithADraftWhileAReplyIsPendingDoesNotRefresh(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	hold := make(chan struct{})
	defer close(hold)
	f.xolo.update(func(x *fakeXolo) { x.hold = hold })
	if rec := f.post(t, path+"/messages", url.Values{"message": {"Encore"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("send status=%d", rec.Code)
	}
	f.store.mu.Lock()
	finishedID, pendingID := f.store.conversations[0].messages[1].ID, f.store.conversations[0].messages[3].ID
	f.store.mu.Unlock()

	rec := f.post(t, fmt.Sprintf("%s/replies/%d/stop", path, finishedID), url.Values{"message": {"Brouillon gardé"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("stop status=%d", rec.Code)
	}
	body := rec.Body.String()
	assertContains(t, body, ">Brouillon gardé</textarea>", fmt.Sprintf(`formaction="%s/replies/%d/stop"`, path, pendingID))
	refuteContains(t, body, `http-equiv="refresh"`)
	if refresh := pageRequest(t, f.handler, path, false).Body.String(); !strings.Contains(refresh, `http-equiv="refresh"`) {
		t.Fatal("a pending reply without a draft no longer refreshes the page")
	}
}

func TestRegenerateReplacesTheLatestReply(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body, fmt.Sprintf(`action="%s/replies/%d/regenerate"`, path, replyID), `data-copy-message`,
			// A copy shows a check for a moment.
			"group/copy", "hidden text-success group-data-copied/copy:block")
	}
	body := full

	f.xolo.update(func(x *fakeXolo) { x.reply = "Une autre réponse" })
	if rec := f.post(t, fmt.Sprintf("%s/replies/%d/regenerate", path, replyID), nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("regenerate status=%d", rec.Code)
	}
	f.settle(t, path)
	body = pageRequest(t, f.handler, path, false).Body.String()
	assertContains(t, body, "Une autre réponse")
	refuteContains(t, body, "Bonjour, que puis-je faire ?")

	// An older reply is left as it is.
	if rec := f.post(t, path+"/messages", url.Values{"message": {"Encore"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("send status=%d", rec.Code)
	}
	f.settle(t, path)
	if rec := f.post(t, fmt.Sprintf("%s/replies/%d/regenerate", path, replyID), nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("stale regenerate status=%d", rec.Code)
	}
	assertContains(t, pageRequest(t, f.handler, path, false).Body.String(), "Une autre réponse")
	if got := strings.Count(pageRequest(t, f.handler, path, false).Body.String(), "/regenerate"); got != 1 {
		t.Fatalf("regenerate forms = %d, want one for the latest reply", got)
	}
}

// Every connection follows the reply from its start: a reconnecting browser
// gets the whole text again, in place of what it showed.
func TestEveryStreamConnectionStartsFromTheBeginning(t *testing.T) {
	f := newChatFixture(t)
	hold := make(chan struct{})
	f.xolo.update(func(x *fakeXolo) { x.reply, x.hold = "Texte complet", hold })
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Bonjour"}})
	path := sentLocation(t, rec)
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()
	stream := fmt.Sprintf("%s/replies/%d/stream", path, replyID)
	want := "event: text\ndata: <p>Texte complet</p>\n"
	for range 2 {
		if events := f.streamEvents(t, stream, "text"); events[len(events)-1] != want {
			t.Fatalf("events = %q", events)
		}
	}
	close(hold)
	f.settle(t, path)
}

// A long reply renders less often, so a stream sends about as many bytes per
// second whatever its length.
func TestStreamRendersLongRepliesLessOften(t *testing.T) {
	for _, tc := range []struct {
		size int
		want time.Duration
	}{
		{0, chatStreamRender},
		{chatStreamRenderBytes, chatStreamRender},
		{2 * chatStreamRenderBytes, 2 * chatStreamRender},
		{64 * chatStreamRenderBytes, 64 * chatStreamRender},
	} {
		if got := chatStreamRenderDelay(tc.size); got != tc.want {
			t.Errorf("delay(%d) = %v, want %v", tc.size, got, tc.want)
		}
	}
}

// A stream that fails once started still ends with "done", so the browser
// does not reconnect to the same failure.
func TestFailedStreamEndsWithANotice(t *testing.T) {
	f := newChatFixture(t)
	hold := make(chan struct{})
	f.xolo.update(func(x *fakeXolo) { x.reply, x.hold = "Début", hold })
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Bonjour"}})
	path := sentLocation(t, rec)
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.finishErr = errors.New("database unavailable")
	f.store.mu.Unlock()

	server := httptest.NewServer(f.handler)
	defer server.Close()
	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("%s%s/replies/%d/stream", server.URL, path, replyID), nil)
	req.Host = "demo.localhost"
	req.AddCookie(session())
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	if line, _ := reader.ReadString('\n'); line != "event: text\n" {
		t.Fatalf("first line = %q", line)
	}
	close(hold)
	rest, _ := io.ReadAll(reader)
	for _, want := range []string{"event: done\n", fmt.Sprintf(`id="message-%d"`, replyID), "La réponse n&#39;a pas pu être suivie.", `href="` + path + `"`, `id="composer-form"`, `hx-swap-oob="true"`} {
		if !strings.Contains(string(rest), want) {
			t.Errorf("stream end misses %q: %s", want, rest)
		}
	}
}

// A reply the store cannot claim is never asked of the gateway, and its
// stream ends with a notice.
func TestStreamOfAnUnclaimableReplyEndsWithANotice(t *testing.T) {
	f := newChatFixture(t)
	f.store.mu.Lock()
	f.store.claimErr = errors.New("database unavailable")
	f.store.mu.Unlock()
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Bonjour"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("start status=%d", rec.Code)
	}
	path := sentLocation(t, rec)
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()

	events := f.streamEvents(t, fmt.Sprintf("%s/replies/%d/stream", path, replyID), "done")
	assertContains(t, events[len(events)-1], "La réponse n&#39;a pas pu être suivie.", `href="`+path+`"`)
	f.xolo.mu.Lock()
	defer f.xolo.mu.Unlock()
	if len(f.xolo.requests) != 0 {
		t.Fatalf("the gateway was asked %d times", len(f.xolo.requests))
	}
}

// The composer a finished stream swaps in is the conversation's as it now
// stands, as a reload renders it.
func TestFinishedStreamSwapsInTheComposerOfTheConversation(t *testing.T) {
	for name, tt := range map[string]struct {
		models, help string
		disabled     bool
	}{
		"model withdrawn": {`{"data":[{"id":"acme/large","name":"Large","architecture":{"output_modalities":["text"]}}]}`, "Le modèle de cette conversation n&#39;est plus disponible : choisissez-en un autre.", false},
		"no model":        {`{"data":[]}`, "Aucun modèle disponible : la saisie est désactivée.", true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newChatFixture(t)
			path := f.start(t, "Bonjour")
			f.store.mu.Lock()
			replyID := f.store.conversations[0].messages[1].ID
			f.store.mu.Unlock()
			f.xolo.update(func(x *fakeXolo) { x.models = tt.models })

			events := f.streamEvents(t, fmt.Sprintf("%s/replies/%d/stream", path, replyID), "done")
			done := events[len(events)-1]
			assertContains(t, done, `hx-swap-oob="true"`, tt.help)
			if disabled := regexp.MustCompile(`<textarea[^>]*\sdisabled[\s>]`).MatchString(done); disabled != tt.disabled {
				t.Fatalf("composer disabled = %v, want %v: %s", disabled, tt.disabled, done)
			}
		})
	}

	t.Run("another reply pending", func(t *testing.T) {
		f := newChatFixture(t)
		path := f.start(t, "Bonjour")
		hold := make(chan struct{})
		f.xolo.update(func(x *fakeXolo) { x.hold = hold })
		if rec := f.post(t, path+"/messages", url.Values{"message": {"Encore"}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("send status=%d", rec.Code)
		}
		f.store.mu.Lock()
		replyID, pendingID := f.store.conversations[0].messages[1].ID, f.store.conversations[0].messages[3].ID
		f.store.mu.Unlock()

		events := f.streamEvents(t, fmt.Sprintf("%s/replies/%d/stream", path, replyID), "done")
		done := events[len(events)-1]
		// The newer message and its pending reply follow, and the reply streams
		// in this tab.
		assertContains(t, done,
			fmt.Sprintf(`id="message-%d"`, replyID), "Bonjour, que puis-je faire ?", "Encore",
			fmt.Sprintf(`id="message-%d"`, pendingID), fmt.Sprintf(`sse-connect="%s/replies/%d/stream"`, path, pendingID),
			fmt.Sprintf(`formaction="%s/replies/%d/stop"`, path, pendingID), "Une réponse est en cours : arrêtez-la, ou attendez sa fin pour écrire.",
		)
		refuteContains(t, done, "/regenerate")
		close(hold)
		f.settle(t, path)
	})
}

// Beyond the replies a member may generate at once, a new one is refused and
// the draft is given back.
func TestRepliesBeyondTheBoundAreRefusedWithTheDraft(t *testing.T) {
	f := newChatFixture(t)
	first := f.start(t, "Bonjour")
	f.store.mu.Lock()
	firstReply := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()
	hold := make(chan struct{})
	f.xolo.update(func(x *fakeXolo) { x.hold = hold })
	var generating []string
	for range chatservice.MaxConcurrentReplies {
		rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Encore"}})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("start status=%d", rec.Code)
		}
		generating = append(generating, sentLocation(t, rec))
	}

	refused := "Trop de réponses sont en cours de génération."
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Brouillon gardé"}})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("start status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), refused, "Brouillon gardé")
	rec = f.post(t, first+"/messages", url.Values{"message": {"Autre brouillon"}})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("send status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), refused, "Autre brouillon")
	rec = f.post(t, fmt.Sprintf("%s/replies/%d/regenerate", first, firstReply), nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("regenerate status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), refused)

	// A finished reply streams as stored, without a place of its own.
	events := f.streamEvents(t, fmt.Sprintf("%s/replies/%d/stream", first, firstReply), "done")
	assertContains(t, events[len(events)-1], fmt.Sprintf(`id="message-%d"`, firstReply), "Bonjour, que puis-je faire ?")

	close(hold)
	for _, path := range generating {
		f.settle(t, path)
	}
}

func TestAReplyNamesTheModelThatServedIt(t *testing.T) {
	f := newChatFixture(t)
	f.xolo.update(func(x *fakeXolo) { x.served = "qwen3:8b" })
	path := f.start(t, "Salut, ça va ?")
	full, fragment := pageBodies(t, f.handler, path)
	done := f.streamEvents(t, path+"/replies/2/stream", "done")
	for _, body := range []string{full, fragment, done[len(done)-1]} {
		assertContains(t, body, `aria-label="Réponse de Small, servie par qwen3:8b"`, `title="qwen3:8b" data-served-model>via qwen3:8b</span>`, "data-reply-icon")
	}
	assertContains(t, pageRequest(t, f.handler, path+"/export", false).Body.String(), "**Small via qwen3:8b :**\n\n")

	// A served model reads literally in the export.
	f.xolo.update(func(x *fakeXolo) { x.served = "x](https://evil.example)*" })
	path = f.start(t, "Lien")
	export := pageRequest(t, f.handler, path+"/export", false).Body.String()
	assertContains(t, export, "**Small via x\\]\\(https://evil.example\\)\\* :**")
	refuteContains(t, export, "](https://evil.example)")

	// A gateway that names the requested model, or none, adds nothing.
	for _, served := range []string{"acme/small", "small", "Small", ""} {
		f.xolo.update(func(x *fakeXolo) { x.served = served })
		path := f.start(t, "Encore")
		body := pageRequest(t, f.handler, path, false).Body.String()
		refuteContains(t, body, "data-served-model", "servie par")
		assertContains(t, body, `aria-label="Réponse de Small"`)
	}
}

// An htmx post of the composer swaps the conversation in without a page
// load: the server answers with where to go and the event that tells chat.js
// it stored the draft.
func TestHTMXSendSwapsInTheConversation(t *testing.T) {
	f := newChatFixture(t)
	sent := func(rec *httptest.ResponseRecorder) string {
		t.Helper()
		var location struct{ Path, Target, Swap string }
		if err := json.Unmarshal([]byte(rec.Header().Get("HX-Location")), &location); err != nil {
			t.Fatalf("HX-Location = %q: %v", rec.Header().Get("HX-Location"), err)
		}
		if rec.Code != http.StatusNoContent || rec.Header().Get("HX-Trigger") != `{"chat-sent":{"path":"`+location.Path+`"}}` || rec.Header().Get("Location") != "" ||
			location.Target != "body" || location.Swap != "innerHTML transition:true" || !strings.HasPrefix(location.Path, "/o/main/chat/") {
			t.Fatalf("status=%d headers=%v", rec.Code, rec.Header())
		}
		return location.Path
	}
	path := sent(f.htmxPost(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Bonjour"}}))
	f.settle(t, path)
	if again := sent(f.htmxPost(t, path+"/messages", url.Values{"message": {"Encore"}})); again != path {
		t.Fatalf("send location = %q, want %q", again, path)
	}
	f.settle(t, path)

	// A refusal answers with the conversation, the draft given back, at the
	// address the member was on.
	rec := f.htmxPost(t, path+"/messages", url.Values{"model": {"acme/missing"}, "message": {"Refusé"}})
	if rec.Code != http.StatusUnprocessableEntity || rec.Header().Get("HX-Push-Url") != "false" || rec.Header().Get("HX-Trigger") != "" {
		t.Fatalf("refusal status=%d headers=%v", rec.Code, rec.Header())
	}
	assertContains(t, rec.Body.String(), ">Refusé</textarea>", `<a href="#contenu"`)
	refuteContains(t, rec.Body.String(), "<html")

	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `hx-swap="innerHTML transition:true" hx-sync="this:drop" enctype="multipart/form-data"`,
			`/regenerate" hx-swap="innerHTML transition:true"`, "group-aria-busy/composer:block")
		// The body swap keeps the skip link, once.
		if strings.Count(body, `<a href="#contenu"`) != 1 {
			t.Errorf("skip links = %d, want 1", strings.Count(body, `<a href="#contenu"`))
		}
		refuteContains(t, body, `id="composer-form" method="post" action="`+path+`/messages" hx-boost="false"`)
	}
}
