package httpadapter

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net"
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
	"github.com/beewii/chat/internal/adapter/driven/xolo"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	chatservice "github.com/beewii/chat/internal/core/chat/service"
)

// tenantXolo is the gateway of one tenant: it serves the fake gateway's
// models and replies, answers the quota, and records the token of each
// request, after checking that it reached the endpoint without a Host
// override.
type tenantXolo struct {
	*fakeXolo
	mu          sync.Mutex
	quota       string
	quotaStatus int
	seen        []string
}

func (x *tenantXolo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	x.mu.Lock()
	if r.Host != r.Context().Value(http.LocalAddrContextKey).(net.Addr).String() {
		x.seen = append(x.seen, "Host "+r.Host)
	}
	x.seen = append(x.seen, r.Header.Get("Authorization"))
	status, quota := x.quotaStatus, x.quota
	x.mu.Unlock()
	if r.URL.Path != "/api/v1/quota" {
		x.fakeXolo.ServeHTTP(w, r)
		return
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	_, _ = io.WriteString(w, quota)
}

func (x *tenantXolo) credentials() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]string(nil), x.seen...)
}

type staticGateways struct {
	gateway chatdomain.TenantGateway
	err     error
}

func (g staticGateways) TenantGateway(context.Context, string) (chatdomain.TenantGateway, error) {
	return g.gateway, g.err
}

// memberBudget resets tomorrow, next month and next year in the server's time
// zone, whatever today is: the page names the year of the dates of another year
// only.
func memberBudget() string {
	now := time.Now()
	reset := func(year int, month time.Month, day int) string {
		return time.Date(year, month, day, 0, 0, 0, 0, now.Location()).Format(time.RFC3339)
	}
	return `{"source":"personal","currency":"EUR","periods":{
	"daily":{"budget":1000000,"spent":1000000,"resets_at":"` + reset(now.Year(), now.Month(), now.Day()+1) + `"},
	"monthly":{"budget":5000000,"spent":1500000,"resets_at":"` + reset(now.Year(), now.Month()+1, 1) + `"},
	"yearly":{"spent":1500000,"resets_at":"` + reset(now.Year()+1, time.January, 1) + `"}}}`
}

// memberToken is the session's access token, issued for the chat and the
// gateway's audience, xolo; otherToken is issued for the chat only.
var (
	memberToken = "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(`{"aud":["xolo","chat"],"azp":"chat"}`)) + ".signature"
	otherToken  = "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(`{"aud":"chat"}`)) + ".signature"
)

type delegatedFixture struct {
	chatFixture
	gateway *tenantXolo
}

// newDelegatedFixture serves the chat in delegated mode: the tenant's binding
// comes from gateways, or names the fake Xolo when gateways is nil, and the
// session holds token.
func newDelegatedFixture(t *testing.T, gateways *staticGateways, token string) delegatedFixture {
	t.Helper()
	gateway := &tenantXolo{fakeXolo: &fakeXolo{models: chatModels, reply: "Bonjour"}, quota: memberBudget()}
	server := httptest.NewServer(gateway)
	t.Cleanup(server.Close)
	if gateways == nil {
		gateways = &staticGateways{gateway: chatdomain.TenantGateway{Endpoint: server.URL + "/api/v1", Audience: "xolo", Active: true}}
	}
	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	client := xolo.New("", "", server.Client(), time.Second)
	store := &memoryChatStore{}
	chat := chatservice.New(client, client, store, chatservice.Options{DefaultModel: "acme/large", MaxMessageBytes: 1024, TextExtractor: documents.Extractor{}, MaxDocumentTextBytes: 4096, Logger: logger, Gateways: gateways, Credentials: oidc.AudienceCredentials{}, Quotas: client})
	t.Cleanup(func() { _ = chat.Close(context.Background()) })
	auth, tenancy := defaultFakes()
	auth.identity.GatewayToken = token
	handler := NewHandler(Options{
		Logger: logger, Readiness: fakeReadiness{}, Auth: auth, Tenancy: tenancy, BaseURL: "http://app.localhost:8080",
		SessionTTL: time.Hour, AuthRequestTTL: 10 * time.Minute, AuthHandoffTTL: time.Minute, AuthRateLimitPerClient: 30, AuthRateLimitGlobal: 100, Development: true,
		Chat: chat, MaxAttachmentBytes: testAttachmentBytes, GatewayDelegated: true,
	})
	return delegatedFixture{chatFixture: chatFixture{handler: handler, xolo: gateway.fakeXolo, store: store, logs: logs}, gateway: gateway}
}

func TestDelegatedModeReachesTheBoundEndpointWithTheMemberToken(t *testing.T) {
	f := newDelegatedFixture(t, nil, memberToken)
	full, fragment := pageBodies(t, f.handler, "/o/main/chat")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `value="acme/small">Small</option>`, `href="/o/main/chat/usage"`, ">Consommation<")
	}
	path := f.start(t, "Bonjour")
	if body := pageRequest(t, f.handler, path, false).Body.String(); !strings.Contains(body, "Bonjour") {
		t.Fatalf("conversation = %s", body)
	}
	credentials := f.gateway.credentials()
	if len(credentials) < 3 {
		t.Fatalf("the tenant gateway saw %d requests", len(credentials))
	}
	for _, seen := range credentials {
		if seen != "Bearer "+memberToken {
			t.Fatalf("request reached the gateway as %q", seen)
		}
	}
	if strings.Contains(f.logs.String(), memberToken) {
		t.Fatal("the member token reached the logs")
	}
}

func TestDelegatedModeExplainsTenantGatewayProblems(t *testing.T) {
	for name, tt := range map[string]struct {
		gateways *staticGateways
		token    string
		want     string
	}{
		"no gateway":        {&staticGateways{err: chatdomain.ErrGatewayNotConfigured}, memberToken, "Aucune passerelle de modèles n&#39;est active pour ce tenant."},
		"suspended binding": {&staticGateways{gateway: chatdomain.TenantGateway{Endpoint: "https://acme.xolo.example", Audience: "xolo"}}, memberToken, "Aucune passerelle de modèles n&#39;est active pour ce tenant."},
		"no token":          {nil, "", "La passerelle de modèles a refusé votre accès, qui a peut-être expiré. Déconnectez-vous, puis reconnectez-vous pour le renouveler."},
		"another audience":  {nil, otherToken, "La passerelle de modèles a refusé votre accès, qui a peut-être expiré. Déconnectez-vous, puis reconnectez-vous pour le renouveler."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDelegatedFixture(t, tt.gateways, tt.token)
			full, fragment := pageBodies(t, f.handler, "/o/main/chat")
			for _, body := range []string{full, fragment} {
				assertContains(t, body, "Aucun modèle ne peut répondre", tt.want)
			}
			rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Bonjour"}})
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), tt.want) || !strings.Contains(rec.Body.String(), "Bonjour") {
				t.Fatalf("start status=%d body=%s", rec.Code, rec.Body.String())
			}
			if len(f.store.conversations) != 0 {
				t.Fatal("a conversation was stored without a gateway to answer it")
			}
		})
	}
}

func TestChatUsageShowsTheMemberBudget(t *testing.T) {
	f := newDelegatedFixture(t, nil, memberToken)
	full, fragment := pageBodies(t, f.handler, "/o/main/chat/usage")
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			"<title>Consommation - Main - Chat</title>", "Mon budget", "Budget personnel",
			"Aujourd&#39;hui", "1,00 €", "sur 1,00 €", "Limite atteinte : les nouvelles demandes sont refusées jusqu'au renouvellement.",
			"1,50 €", "sur 5,00 €", "Reste 3,50 €", `aria-valuemax="5000000"`, `aria-valuenow="1500000"`,
			"dépensés, sans limite personnelle", "Renouvelé le 1er janvier "+strconv.Itoa(time.Now().Year()+1),
			`<span class="text-[13px] text-destructive-strong">Limite atteinte`,
			"data-active:bg-selected data-active:font-medium", "bg-tint-slate-soft",
		)
	}
	if seen := f.gateway.credentials(); len(seen) != 2 || seen[0] != "Bearer "+memberToken {
		t.Fatalf("quota requests = %q", seen)
	}
}

func TestChatUsageExplainsAMissingBudget(t *testing.T) {
	for name, tt := range map[string]struct {
		gateways *staticGateways
		status   int
		want     string
	}{
		"unknown organization": {nil, http.StatusNotFound, "Votre consommation n&#39;est pas communiquée par la passerelle de modèles pour cette organisation."},
		"gateway down":         {nil, http.StatusBadGateway, "La passerelle de modèles est injoignable."},
		"no gateway":           {&staticGateways{err: chatdomain.ErrGatewayNotConfigured}, 0, "Aucune passerelle de modèles n&#39;est active pour ce tenant."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDelegatedFixture(t, tt.gateways, memberToken)
			f.gateway.quotaStatus = tt.status
			full, fragment := pageBodies(t, f.handler, "/o/main/chat/usage")
			for _, body := range []string{full, fragment} {
				assertContains(t, body, "Mon budget", tt.want)
				refuteContains(t, body, "Budget personnel")
			}
		})
	}
}

func TestChatUsageExistsInDelegatedModeOnly(t *testing.T) {
	f := newChatFixture(t)
	if rec := pageRequest(t, f.handler, "/o/main/chat/usage", false); rec.Code != http.StatusNotFound {
		t.Fatalf("usage status=%d", rec.Code)
	}
	full, _ := pageBodies(t, f.handler, "/o/main/chat")
	refuteContains(t, full, "/o/main/chat/usage", ">Consommation<")
}
