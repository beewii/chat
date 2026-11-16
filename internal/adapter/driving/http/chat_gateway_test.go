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

func (g staticGateways) Binding(context.Context, string, string) (chatdomain.TenantGateway, error) {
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
	chat := chatservice.New(client, client, store, chatservice.Options{DefaultModel: "acme/large", MaxMessageBytes: 1024, TextExtractor: documents.Extractor{}, MaxDocumentTextBytes: 4096, Logger: logger, Gateways: gateways, GatewayService: "xolo", Credentials: oidc.AudienceCredentials{}, Quotas: client})
	t.Cleanup(func() { _ = chat.Close(context.Background()) })
	auth, tenancy := defaultFakes()
	auth.identity.GatewayToken = token
	handler := NewHandler(Options{DefaultLocale: "fr",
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
			"Tel que la passerelle de modèles le communique à l&#39;ouverture de la page.",
			"Aujourd&#39;hui", "1,00 €", "sur 1,00 €", "</span> Limite atteinte</span>", "Les nouvelles demandes sont refusées jusqu&#39;au renouvellement.",
			`aria-label="100 % du budget du jour utilisés"`, "stroke-destructive",
			"1,50 €", "sur 5,00 €", `Reste <strong class="font-semibold tabular-nums">3,50 €</strong>`,
			`aria-label="30 % du budget du mois utilisés"`, `stroke-dasharray="226.2"`, `stroke-dashoffset="158.3"`,
			"dépensés, sans limite personnelle", "Renouvelé le 1er janvier "+strconv.Itoa(time.Now().Year()+1),
			"Votre rythme en ", "par jour en moyenne depuis le 1er ", "avant le renouvellement du 1er ",
			"Tarifs des modèles disponibles", "Prix par million de tokens", ">Small</span>", "Entrée 0,10 €", "Sortie 0,30 €",
			`<rect width="33" height="6"`, `<rect width="100" height="6"`, ">Large</span>", "Tarif non communiqué par la passerelle",
			"data-active:bg-selected data-active:font-medium", "bg-tint-slate-soft",
			`hx-get="/o/main/chat/usage/today?current"`, `hx-trigger="load"`,
		)
		// The gauges are drawn with SVG attributes, which the CSP allows.
		refuteContains(t, body, `style="stroke`, `style="width`)
	}
	for _, seen := range f.gateway.credentials() {
		if seen != "Bearer "+memberToken {
			t.Fatalf("gateway request = %q", seen)
		}
	}
}

func TestChatUsageRendersWithoutTheModelPrices(t *testing.T) {
	f := newDelegatedFixture(t, nil, memberToken)
	f.xolo.modelsStatus = http.StatusBadGateway
	full, fragment := pageBodies(t, f.handler, "/o/main/chat/usage")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "Mon budget", `aria-label="30 % du budget du mois utilisés"`)
		refuteContains(t, body, "Tarifs des modèles disponibles")
	}
}

func TestSidebarPreviewsTheDayBudget(t *testing.T) {
	f := newDelegatedFixture(t, nil, memberToken)
	full, fragment := pageBodies(t, f.handler, "/o/main/chat")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `hx-get="/o/main/chat/usage/today"`, `hx-trigger="load"`, "data-usage-today-slot")
		refuteContains(t, body, "?current", "data-usage-today ")
	}

	rec := pageRequest(t, f.handler, "/o/main/chat/usage/today", true)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || strings.Contains(body, "<!doctype") {
		t.Fatalf("today status=%d headers=%v body=%s", rec.Code, rec.Header(), body)
	}
	assertContains(t, body, `href="/o/main/chat/usage"`, "Budget du jour", "1,00 € / 1,00 €",
		`aria-label="Budget du jour atteint : 1,00 € sur 1,00 €. Voir ma consommation"`, "Limite atteinte jusqu&#39;au renouvellement", "fill-destructive")
	refuteContains(t, body, `aria-current`, "style=")

	// The rail shows the preview as an icon with the same label.
	assertContains(t, body, "group-data-[collapsible=icon]:grid", `title="Budget du jour atteint : 1,00 € sur 1,00 €. Voir ma consommation"`)

	current := pageRequest(t, f.handler, "/o/main/chat/usage/today?current", true).Body.String()
	assertContains(t, current, `aria-current="page"`)
}

func TestSidebarDayBudgetStates(t *testing.T) {
	for name, tt := range map[string]struct {
		quota string
		want  []string
	}{
		"limited": {`{"source":"personal","currency":"EUR","periods":{"daily":{"budget":2000000,"spent":420000,"resets_at":"2030-01-02T00:00:00Z"},"monthly":{"spent":0,"resets_at":"2030-02-01T00:00:00Z"},"yearly":{"spent":0,"resets_at":"2031-01-01T00:00:00Z"}}}`,
			[]string{"0,42 € / 2,00 €", `aria-label="Budget du jour : 0,42 € sur 2,00 €. Voir ma consommation"`, `<rect width="21" height="4"`, "fill-brand"}},
		"unlimited": {`{"source":"none","currency":"EUR","periods":{"daily":{"spent":420000,"resets_at":"2030-01-02T00:00:00Z"},"monthly":{"spent":0,"resets_at":"2030-02-01T00:00:00Z"},"yearly":{"spent":0,"resets_at":"2031-01-01T00:00:00Z"}}}`,
			[]string{">0,42 €<", "Sans limite personnelle", `aria-label="Budget du jour : 0,42 € dépensés, sans limite. Voir ma consommation"`}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDelegatedFixture(t, nil, memberToken)
			f.gateway.quota = tt.quota
			body := pageRequest(t, f.handler, "/o/main/chat/usage/today", true).Body.String()
			assertContains(t, body, tt.want...)
		})
	}
}

func TestSidebarDayBudgetDisappearsWhenUnreported(t *testing.T) {
	for name, status := range map[string]int{"unknown organization": http.StatusNotFound, "gateway down": http.StatusBadGateway} {
		t.Run(name, func(t *testing.T) {
			f := newDelegatedFixture(t, nil, memberToken)
			f.gateway.quotaStatus = status
			rec := pageRequest(t, f.handler, "/o/main/chat/usage/today", true)
			if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
				t.Fatalf("today status=%d body=%q", rec.Code, rec.Body.String())
			}
		})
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
	if rec := pageRequest(t, f.handler, "/o/main/chat/usage/today", true); rec.Code != http.StatusNotFound {
		t.Fatalf("today status=%d", rec.Code)
	}
	full, _ := pageBodies(t, f.handler, "/o/main/chat")
	refuteContains(t, full, "/o/main/chat/usage", ">Consommation<")
}
