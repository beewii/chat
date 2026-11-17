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

// tenantRAG answers the collection list with status and body, and a
// retrieval with retrieveStatus and retrieveBody, by default the passages of
// ragPassages; it records the token of each request and each retrieval body.
type tenantRAG struct {
	mu             sync.Mutex
	status         int
	body           string
	retrieveStatus int
	retrieveBody   string
	seen           []string
	retrievals     []string
}

const ragPassages = `{"passages": [
	{"text": "Le voyage se réserve auprès du bureau des voyages.", "score": 0.031, "document": {"id": "d1", "name": "voyage.md", "path": "politiques/voyage.md"}, "source": {"id": "s1", "name": "Documents S3"}, "collection": {"id": "21111111-2222-4333-8444-555555555555", "name": "Politiques"}},
	{"text": "Les frais sont remboursés au forfait.", "score": 0.02, "document": {"id": "d2", "name": "frais.md", "path": "politiques/frais.md"}, "source": {"id": "s1", "name": "Documents S3"}, "collection": {"id": "21111111-2222-4333-8444-555555555555", "name": "Politiques"}}]}`

func (r *tenantRAG) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.seen = append(r.seen, req.Header.Get("Authorization"))
	status, body := r.status, r.body
	if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/retrieve") {
		data, _ := io.ReadAll(req.Body)
		r.retrievals = append(r.retrievals, string(data))
		status, body = r.retrieveStatus, r.retrieveBody
		if status == 0 {
			status, body = http.StatusOK, ragPassages
		}
	} else if req.Method != http.MethodGet || !strings.HasSuffix(req.URL.Path, "/collections") {
		status, body = http.StatusNotFound, `{"code": "not_found"}`
	}
	r.mu.Unlock()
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
		// The next message starts from the conversation's collection.
		assertContains(t, body, `data-conversation-collection>Collection : Politiques</span>`,
			`id="composer-collection" name="collection"`, `value="21111111-2222-4333-8444-555555555555" selected>Politiques</option>`)
	}

	// Without a collection, nothing is linked and RAG is not read at start.
	calls := len(f.rag.requests())
	path = f.start(t, "Sans collection")
	if collections := f.collections(); len(collections) != 2 || collections[0] != nil || len(f.rag.requests()) != calls {
		t.Fatalf("stored collections = %+v, RAG calls %d, want %d", collections, len(f.rag.requests()), calls)
	}
	refuteContains(t, pageRequest(t, f.handler, path, false).Body.String(), "data-conversation-collection")
}

// Each message chooses its collection, the conversation's preselected: it
// may change, go, or stay while the collections cannot be read.
func TestAMessageChoosesItsCollection(t *testing.T) {
	const juridique = "31111111-2222-4333-8444-555555555555"
	f := newRAGFixture(t, nil, ragToken, http.StatusOK, ragCollections)
	path := f.start(t, "Bonjour")
	if len(f.rag.retrieved()) != 0 {
		t.Fatal("a message without a collection was retrieved from")
	}

	rec := f.post(t, path+"/messages", url.Values{"model": {"acme/large"}, "collection": {juridique}, "message": {"Et le droit ?"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("send status=%d", rec.Code)
	}
	f.settle(t, path)
	if retrievals := f.rag.retrieved(); len(retrievals) != 1 || !strings.Contains(retrievals[0], `"query":"Et le droit ?"`) || !strings.Contains(retrievals[0], `"collection_id":"`+juridique+`"`) {
		t.Fatalf("retrievals = %q", retrievals)
	}
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `data-conversation-collection>Collection : Juridique</span>`, `value="`+juridique+`" selected>Juridique</option>`,
			// chat.js swaps in a pill opening a listbox, which sets the
			// native select.
			"data-collection-select", `role="combobox"`, `aria-haspopup="listbox"`, `aria-label="Collection"`, "data-collection-trigger hidden",
			`role="listbox"`, `data-templ-value="`+juridique+`" data-selected aria-selected="true"`, `data-templ-value="" aria-selected="false"`)
	}

	// A collection the member may not read keeps the draft and its choice.
	rec = f.post(t, path+"/messages", url.Values{"model": {"acme/large"}, "collection": {"41111111-2222-4333-8444-555555555555"}, "message": {"Ailleurs"}})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unreadable collection status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), "Choisissez une collection que vous pouvez lire, ou aucune.", ">Ailleurs</textarea>")

	// While the collections cannot be read, the conversation's stays
	// offered beside none, and another one is refused with the way out.
	f.rag.mu.Lock()
	f.rag.status, f.rag.body = http.StatusServiceUnavailable, `{"code": "unavailable"}`
	f.rag.mu.Unlock()
	body := pageRequest(t, f.handler, path, false).Body.String()
	assertContains(t, body, `id="composer-collection" name="collection"`, `value="">Aucune collection</option>`, `value="`+juridique+`" selected>Juridique</option>`,
		"Vos collections ne peuvent pas être lues pour le moment : seule celle de la conversation reste proposée.")
	refuteContains(t, body, "Politiques</option>")
	rec = f.post(t, path+"/messages", url.Values{"model": {"acme/large"}, "collection": {"21111111-2222-4333-8444-555555555555"}, "message": {"Ailleurs"}})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("collection during an outage status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), "Envoyez sans collection, ou réessayez plus tard.", ">Ailleurs</textarea>", `value="" selected>Aucune collection</option>`)
	f.rag.mu.Lock()
	f.rag.status, f.rag.body = http.StatusOK, ragCollections
	f.rag.mu.Unlock()

	// No collection is never retrieved from, and unlinks the conversation.
	if rec := f.post(t, path+"/messages", url.Values{"model": {"acme/large"}, "collection": {""}, "message": {"Sans source"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("send without a collection status=%d", rec.Code)
	}
	f.settle(t, path)
	if len(f.rag.retrieved()) != 1 {
		t.Fatalf("retrievals = %d, want 1", len(f.rag.retrieved()))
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

func (r *tenantRAG) failRetrievals(status int, body string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.retrieveStatus, r.retrieveBody = status, body
}

func (r *tenantRAG) retrieved() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.retrievals...)
}

// startLinked starts a conversation linked to Politiques, waits for its reply
// and returns its path.
func (f ragFixture) startLinked(t *testing.T, message string) string {
	t.Helper()
	path := sentLocation(t, f.post(t, "/o/main/chat", url.Values{"model": {"acme/large"}, "collection": {"21111111-2222-4333-8444-555555555555"}, "message": {message}}))
	f.settle(t, path)
	return path
}

func TestACitedReplyListsItsSourcesAsText(t *testing.T) {
	f := newRAGFixture(t, nil, ragToken, http.StatusOK, ragCollections)
	f.xolo.update(func(x *fakeXolo) { x.reply = "Réservez auprès du bureau [1], pas [4]." })
	path := f.startLinked(t, "Comment réserver un voyage ?")

	if retrievals := f.rag.retrieved(); len(retrievals) != 1 || !strings.Contains(retrievals[0], `"query":"Comment réserver un voyage ?"`) || !strings.Contains(retrievals[0], `"limit":6`) {
		t.Fatalf("retrievals = %q", retrievals)
	}
	f.xolo.mu.Lock()
	sent := f.xolo.requests[len(f.xolo.requests)-1]
	f.xolo.mu.Unlock()
	if !strings.Contains(sent, `"role":"system"`) || !strings.Contains(sent, "Le voyage se réserve auprès du bureau des voyages.") {
		t.Fatalf("gateway request = %s", sent)
	}

	source := "[1] voyage.md (politiques/voyage.md) - Documents S3, Politiques"
	full, fragment := pageBodies(t, f.handler, path)
	done := f.streamEvents(t, path+"/replies/2/stream", "done")
	for _, body := range []string{full, fragment, done[len(done)-1]} {
		assertContains(t, body,
			`Réservez auprès du bureau <a href="#message-2-source-1" class="citation" aria-label="Source 1 : voyage.md" data-citation="1"><span class="sr-text">[</span>1<span class="sr-text">]</span></a>, pas [4].`,
			`data-sources`, `-sources" class="m-0 text-[13px] leading-[18px] font-medium text-muted-foreground">Sources</h3>`,
			`<li id="message-2-source-1" class="source-card" data-source="1"><span class="source-number">1</span>`,
			`title="voyage.md">voyage.md</span>`, `title="politiques/voyage.md">politiques/voyage.md</span>`, ">Documents S3, Politiques</span>")
		refuteContains(t, body, "frais.md", "Le voyage se réserve", `href="politiques`, `source-2`)
	}

	export := pageRequest(t, f.handler, path+"/export", false).Body.String()
	assertContains(t, export, "Réservez auprès du bureau [1], pas [4].\n\nSources\n\n- "+source+"\n")
	refuteContains(t, export, "Le voyage se réserve", "frais.md")
	if strings.Contains(f.logs.String(), "Comment réserver") || strings.Contains(f.logs.String(), "Le voyage se réserve") {
		t.Fatalf("logs = %s", f.logs.String())
	}
}

func TestARetrievalFailureIsExplainedWithoutReachingTheGateway(t *testing.T) {
	for name, tt := range map[string]struct {
		status      int
		body, title string
		explanation string
	}{
		"RAG unreachable": {http.StatusServiceUnavailable, `{"code": "unavailable"}`, "Collection indisponible", "La collection de cette conversation n&#39;a pas pu être consultée : rien n&#39;a été envoyé au modèle."},
		"access revoked":  {http.StatusNotFound, `{"code": "collection_not_found"}`, "Collection plus accessible", "Vous ne pouvez plus lire la collection de cette conversation, ou votre accès a expiré : rien n&#39;a été envoyé au modèle."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRAGFixture(t, nil, ragToken, http.StatusOK, ragCollections)
			f.rag.failRetrievals(tt.status, tt.body)
			path := f.startLinked(t, "Comment réserver un voyage ?")
			if f.xolo.completions() != 0 {
				t.Fatal("the gateway was asked")
			}
			full, fragment := pageBodies(t, f.handler, path)
			for _, body := range []string{full, fragment} {
				assertContains(t, body, tt.title, tt.explanation, `/regenerate"`)
				refuteContains(t, body, "data-sources")
			}

			// The regeneration retrieves again.
			f.rag.failRetrievals(0, "")
			rec := f.post(t, path+"/replies/2/regenerate", nil)
			if rec.Code != http.StatusSeeOther {
				t.Fatalf("regenerate status=%d", rec.Code)
			}
			f.settle(t, path)
			if len(f.rag.retrieved()) != 2 || f.xolo.completions() != 1 {
				t.Fatalf("retrievals = %d, completions = %d", len(f.rag.retrieved()), f.xolo.completions())
			}
		})
	}
}

func TestTheExportReadsSourceNamesLiterally(t *testing.T) {
	f := newRAGFixture(t, nil, ragToken, http.StatusOK, ragCollections)
	f.rag.failRetrievals(http.StatusOK, `{"passages": [{"text": "Texte", "score": 0.1, "document": {"id": "d", "name": "![x](https://tracker.example/p)\n# Titre <b>&amp;", "path": "a_b/*c*.md"}, "source": {"id": "s", "name": "[S3]"}, "collection": {"id": "c", "name": "Politiques"}}]}`)
	f.xolo.update(func(x *fakeXolo) { x.reply = "Voir [1]." })
	path := f.startLinked(t, "Comment réserver un voyage ?")
	export := pageRequest(t, f.handler, path+"/export", false).Body.String()
	assertContains(t, export, "\n- [1] \\!\\[x\\]\\(https://tracker.example/p\\) \\# Titre \\<b\\>\\&amp; (a\\_b/\\*c\\*.md) - \\[S3\\], Politiques\n")
	refuteContains(t, export, "\n# Titre", "](https://tracker")
}
