package httpadapter

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/beewii/chat/internal/adapter/driven/documents"
	"github.com/beewii/chat/internal/adapter/driven/oidc"
	"github.com/beewii/chat/internal/adapter/driven/rag"
	"github.com/beewii/chat/internal/adapter/driven/xolo"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	chatservice "github.com/beewii/chat/internal/core/chat/service"
)

// ragToken is the session's access token, issued for the chat, the gateway
// and RAG.
var ragToken = "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(`{"aud":["xolo","rag","chat"],"azp":"chat"}`)) + ".signature"

const ragCollections = `{"collections": [{"id": "21111111-2222-4333-8444-555555555555", "name": "Politiques"}, {"id": "31111111-2222-4333-8444-555555555555", "name": "Juridique"}]}`

// tenantRAG answers the collection list with status and body, and records
// the token of each request.
type tenantRAG struct {
	mu     sync.Mutex
	status int
	body   string
	seen   []string
}

func (r *tenantRAG) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.seen = append(r.seen, req.Header.Get("Authorization"))
	status, body := r.status, r.body
	r.mu.Unlock()
	if req.Method != http.MethodGet || !strings.HasSuffix(req.URL.Path, "/collections") {
		status, body = http.StatusNotFound, `{"code": "not_found"}`
	}
	if status != http.StatusOK {
		w.Header().Set("Content-Type", "application/problem+json")
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func (r *tenantRAG) requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.seen...)
}

// serviceGateways holds the bindings of the tenant by service ID.
type serviceGateways map[string]chatdomain.TenantGateway

func (g serviceGateways) Binding(_ context.Context, _, serviceID string) (chatdomain.TenantGateway, error) {
	binding, ok := g[serviceID]
	if !ok {
		return chatdomain.TenantGateway{}, chatdomain.ErrGatewayNotConfigured
	}
	return binding, nil
}

type ragFixture struct {
	chatFixture
	rag *tenantRAG
}

// newRAGFixture serves the chat in delegated mode with RAG: the tenant's RAG
// binding names the fake RAG unless binding changes it (nil: no binding),
// and the session holds token. A message to acme/small naming Jean is held
// for review.
func newRAGFixture(t *testing.T, binding func(chatdomain.TenantGateway) *chatdomain.TenantGateway, token string, ragStatus int, ragBody string) ragFixture {
	t.Helper()
	gateway := &tenantXolo{fakeXolo: &fakeXolo{models: chatModels, reply: "Bonjour"}, quota: memberBudget()}
	gatewayServer := httptest.NewServer(gateway)
	t.Cleanup(gatewayServer.Close)
	ragServer := &tenantRAG{status: ragStatus, body: ragBody}
	server := httptest.NewServer(ragServer)
	t.Cleanup(server.Close)
	bindings := serviceGateways{"xolo": {Endpoint: gatewayServer.URL + "/api/v1", Audience: "xolo", Active: true}}
	ragBinding := chatdomain.TenantGateway{Endpoint: server.URL + "/api/v1", Audience: "rag", Active: true}
	if binding != nil {
		if b := binding(ragBinding); b != nil {
			bindings["rag"] = *b
		}
	} else {
		bindings["rag"] = ragBinding
	}
	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	client := xolo.New("", "", gatewayServer.Client(), time.Second)
	store := &memoryChatStore{}
	chat := chatservice.New(client, client, store, chatservice.Options{DefaultModel: "acme/large", MaxMessageBytes: 1024, TextExtractor: documents.Extractor{}, MaxDocumentTextBytes: 4096, Logger: logger,
		Gateways: bindings, GatewayService: "xolo", Credentials: oidc.AudienceCredentials{}, Quotas: client, RAG: rag.New(server.Client(), time.Second), RAGService: "rag",
		Profiles: fakeProfiles{"acme/small": pseudonymizing, "acme/large": {Exact: true}}, Pseudonymizer: reviewPseudonymizer{}})
	t.Cleanup(func() { _ = chat.Close(context.Background()) })
	auth, tenancy := defaultFakes()
	auth.identity.GatewayToken = token
	handler := NewHandler(Options{DefaultLocale: "fr",
		Logger: logger, Readiness: fakeReadiness{}, Auth: auth, Tenancy: tenancy, BaseURL: "http://app.localhost:8080",
		SessionTTL: time.Hour, AuthRequestTTL: 10 * time.Minute, AuthHandoffTTL: time.Minute, AuthRateLimitPerClient: 30, AuthRateLimitGlobal: 100, Development: true,
		Chat: chat, MaxAttachmentBytes: testAttachmentBytes, GatewayDelegated: true,
	})
	return ragFixture{chatFixture: chatFixture{handler: handler, xolo: gateway.fakeXolo, store: store, logs: logs}, rag: ragServer}
}

// collections are the collections of the stored conversations, newest
// first.
func (f ragFixture) collections() []*chatdomain.Collection {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	var collections []*chatdomain.Collection
	for _, stored := range f.store.conversations {
		collections = append(collections, stored.conversation.Collection)
	}
	return collections
}

const collectionsNotice = "Vos collections ne peuvent pas être lues pour le moment. Vous pouvez écrire sans collection."

func TestNewChatOffersTheReadableCollections(t *testing.T) {
	f := newRAGFixture(t, nil, ragToken, http.StatusOK, ragCollections)
	full, fragment := pageBodies(t, f.handler, "/o/main/chat")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `id="composer-collection"`, `name="collection"`, `<label for="composer-collection" class="sr-text">Collection</label>`,
			`value="" selected>Aucune collection</option>`, `value="21111111-2222-4333-8444-555555555555">Politiques</option>`, `>Juridique</option>`,
			`value="acme/small">Small</option>`)
		refuteContains(t, body, collectionsNotice)
	}
	for _, seen := range f.rag.requests() {
		if seen != "Bearer "+ragToken {
			t.Fatalf("RAG request = %q", seen)
		}
	}
	if strings.Contains(f.logs.String(), ragToken) {
		t.Fatal("the member token reached the logs")
	}
}

func TestNewChatHidesTheCollections(t *testing.T) {
	missing := func(chatdomain.TenantGateway) *chatdomain.TenantGateway { return nil }
	suspended := func(b chatdomain.TenantGateway) *chatdomain.TenantGateway { b.Active = false; return &b }
	for name, tt := range map[string]struct {
		binding  func(chatdomain.TenantGateway) *chatdomain.TenantGateway
		token    string
		status   int
		body     string
		explains bool
	}{
		"no RAG binding":       {binding: missing, token: ragToken, status: http.StatusOK, body: ragCollections},
		"suspended binding":    {binding: suspended, token: ragToken, status: http.StatusOK, body: ragCollections},
		"empty list":           {token: ragToken, status: http.StatusOK, body: `{"collections": []}`},
		"RAG unreachable":      {token: ragToken, status: http.StatusServiceUnavailable, body: `{"code": "unavailable"}`, explains: true},
		"RAG refuses":          {token: ragToken, status: http.StatusForbidden, body: `{"code": "forbidden"}`, explains: true},
		"token without RAG":    {token: memberToken, status: http.StatusOK, body: ragCollections, explains: true},
		"malformed collection": {token: ragToken, status: http.StatusOK, body: `{"collections": `, explains: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRAGFixture(t, tt.binding, tt.token, tt.status, tt.body)
			for _, fragment := range []bool{false, true} {
				rec := pageRequest(t, f.handler, "/o/main/chat", fragment)
				body := rec.Body.String()
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d", rec.Code)
				}
				// The member still writes, to the model, without a collection.
				assertContains(t, body, `value="acme/small">Small</option>`, `data-send`)
				refuteContains(t, body, `name="collection"`, "Aucun modèle ne peut répondre")
				if strings.Contains(body, collectionsNotice) != tt.explains {
					t.Fatalf("notice shown = %v, want %v", !tt.explains, tt.explains)
				}
			}
			if tt.token == memberToken && len(f.rag.requests()) != 0 {
				t.Fatal("RAG was called with a token issued for another audience")
			}
		})
	}
}

func TestStartLinksTheChosenCollection(t *testing.T) {
	f := newRAGFixture(t, nil, ragToken, http.StatusOK, ragCollections)
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "collection": {"21111111-2222-4333-8444-555555555555"}, "message": {"Bonjour"}})
	path := sentLocation(t, rec)
	f.settle(t, path)
	if collections := f.collections(); len(collections) != 1 || collections[0] == nil || *collections[0] != (chatdomain.Collection{ID: "21111111-2222-4333-8444-555555555555", Name: "Politiques"}) {
		t.Fatalf("stored collections = %+v", collections)
	}
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `data-conversation-collection>Collection : Politiques</span>`)
		refuteContains(t, body, `name="collection"`)
	}

	// Without a collection, nothing is linked and RAG is not read at start.
	calls := len(f.rag.requests())
	path = f.start(t, "Sans collection")
	if collections := f.collections(); len(collections) != 2 || collections[0] != nil || len(f.rag.requests()) != calls {
		t.Fatalf("stored collections = %+v, RAG calls %d, want %d", collections, len(f.rag.requests()), calls)
	}
	refuteContains(t, pageRequest(t, f.handler, path, false).Body.String(), "data-conversation-collection")
}

func TestStartRefusesACollectionThatCannotBeLinked(t *testing.T) {
	for name, tt := range map[string]struct {
		status     int
		body       string
		collection string
		code       int
		want       string
	}{
		"not readable": {http.StatusOK, ragCollections, "41111111-2222-4333-8444-555555555555", http.StatusUnprocessableEntity, "Choisissez une collection que vous pouvez lire, ou aucune."},
		"RAG fails":    {http.StatusServiceUnavailable, `{"code": "unavailable"}`, "21111111-2222-4333-8444-555555555555", http.StatusServiceUnavailable, "La collection ne peut pas être lue pour le moment. Envoyez sans collection, ou réessayez plus tard."},
		"RAG refuses":  {http.StatusUnauthorized, `{"code": "unauthorized"}`, "21111111-2222-4333-8444-555555555555", http.StatusServiceUnavailable, "La collection ne peut pas être lue pour le moment. Envoyez sans collection, ou réessayez plus tard."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRAGFixture(t, nil, ragToken, tt.status, tt.body)
			rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "collection": {tt.collection}, "message": {"Bonjour"}})
			body := rec.Body.String()
			if rec.Code != tt.code {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.code, body)
			}
			// The draft and the model stay, and the composer stays usable.
			assertContains(t, body, tt.want, "Bonjour", `value="acme/small" selected>Small</option>`)
			refuteContains(t, body, "Aucun modèle ne peut répondre")
			if len(f.store.conversations) != 0 {
				t.Fatal("a conversation was stored")
			}
		})
	}
}

func TestTheComposerFormLinksTheCollection(t *testing.T) {
	f := newRAGFixture(t, nil, ragToken, http.StatusOK, ragCollections)
	rec := f.postMultipart(t, "/o/main/chat", map[string]string{"model": "acme/small", "collection": "31111111-2222-4333-8444-555555555555", "message": "Bonjour"})
	f.settle(t, sentLocation(t, rec))
	if collections := f.collections(); len(collections) != 1 || collections[0] == nil || collections[0].Name != "Juridique" {
		t.Fatalf("stored collections = %+v", collections)
	}
}

func TestAHeldFirstMessageIsGivenBackWithItsCollection(t *testing.T) {
	f := newRAGFixture(t, nil, ragToken, http.StatusOK, ragCollections)
	path := sentLocation(t, f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "collection": {"21111111-2222-4333-8444-555555555555"}, "message": {"Je suis Jean"}}))
	held := f.heldMessage(t, path)
	rec := f.post(t, path+"/messages/"+strconv.FormatInt(held.ID, 10)+"/edit", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("edit status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), ">Je suis Jean</textarea>", `value="acme/small" selected>Small</option>`, `value="21111111-2222-4333-8444-555555555555" selected>Politiques</option>`)
}
