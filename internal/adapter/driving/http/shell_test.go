package httpadapter

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

// pageRequest gets a tenant page with a valid session, as a full document or
// as an htmx fragment.
func pageRequest(t *testing.T, handler http.Handler, path string, htmx bool, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://demo.localhost"+path, nil)
	req.AddCookie(session())
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// pageBodies returns the full document and the htmx fragment of a page.
func pageBodies(t *testing.T, handler http.Handler, path string) (string, string) {
	t.Helper()
	full, fragment := pageRequest(t, handler, path, false), pageRequest(t, handler, path, true)
	if full.Code != http.StatusOK || fragment.Code != http.StatusOK {
		t.Fatalf("%s status=%d/%d", path, full.Code, fragment.Code)
	}
	if !strings.HasPrefix(full.Body.String(), "<!doctype html>") || strings.Contains(fragment.Body.String(), "<!doctype html>") {
		t.Fatalf("%s document or fragment shape", path)
	}
	return full.Body.String(), fragment.Body.String()
}

func assertContains(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}

func refuteContains(t *testing.T, body string, unwanted ...string) {
	t.Helper()
	for _, value := range unwanted {
		if strings.Contains(body, value) {
			t.Errorf("body contains %q", value)
		}
	}
}

func TestShellFollowsPermissions(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, true)
	full, fragment := pageBodies(t, handler, "/o/main/")
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			`id="app-sidebar"`, `role="navigation"`, `aria-label="Navigation et compte"`, `font-brand`, ">Chat</span>",
			`data-collapsible=""`, `data-templ-collapsible="icon"`, `aria-label="Réduire la barre latérale"`, `aria-label="Afficher la barre latérale"`,
			"data-app-tile", `href="/o/main/"`, "Accueil", `aria-label="Compte de ada"`, `data-slot="avatar"`,
			"ada@example.com", "data-toggle-theme", "Passer en thème sombre", "data-sign-out", `action="/sign-out"`, "Se déconnecter",
			"<noscript>", `aria-label="Afficher la navigation"`,
		)
		// One organization: nothing to switch to.
		refuteContains(t, body, `href="/admin"`, `href="/o/main/members"`, `href="/o/main/teams"`, "Gérer les membres",
			"data-organization-switcher", "Rôle : Membre", `href="/organizations"`, "data-offcanvas")
	}

	auth.identity.TenantRole = "owner"
	auth.identity.DisplayName = "Ada Lovelace"
	tenancy.membershipRole = tenantdomain.OrganizationRoleAdmin
	full, _ = pageBodies(t, handler, "/o/main/")
	assertContains(t, full, `href="/admin"`, "Console du tenant", "Ada Lovelace", `aria-label="Compte de Ada Lovelace"`, `href="/o/main/members"`, "Membres", "Gérer les membres")
	// The management links moved to the account menu.
	menu := full[strings.Index(full, `aria-label="Compte"`):]
	assertContains(t, menu, `href="/o/main/members"`, `href="/admin"`)
}

func TestShellApplicationSwitcherFollowsTheConsoleURL(t *testing.T) {
	auth, tenancy := defaultFakes()
	static := newTestHandler(auth, tenancy, true)
	full, fragment := pageBodies(t, static, "/o/main/")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `font-brand`, ">Chat</span>")
		refuteContains(t, body, "application-menu", "data-application-switcher", "Changer d&#39;application", "data-console-link")
	}

	switcher := NewHandler(Options{DefaultLocale: "fr", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Readiness: fakeReadiness{}, Auth: auth, Tenancy: tenancy, BaseURL: "http://app.localhost:8080", SessionTTL: time.Hour, AuthRequestTTL: 10 * time.Minute, AuthHandoffTTL: time.Minute, AuthRateLimitPerClient: 30, AuthRateLimitGlobal: 100, Development: true, ConsoleURL: "https://console.example.org/", ConsoleName: "BeeWii Console"})
	full, fragment = pageBodies(t, switcher, "/o/main/")
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			"data-application-switcher", `aria-haspopup="menu"`, `aria-label="Changer d&#39;application. Application actuelle : Chat"`,
			`aria-label="Applications"`, ">Applications", `aria-current="page"`, "bg-tint-blue-soft", "bg-tint-slate-soft",
			`href="https://console.example.org/"`, "data-console-link", `hx-boost="false"`, ">BeeWii Console</span>",
		)
		if strings.Index(body, ">Chat</span>") > strings.Index(body, ">BeeWii Console</span>") {
			t.Fatal("the console is listed before the chat")
		}
		// The link is repeated where the menu cannot open.
		noscript := body[strings.Index(body, "<noscript>"):]
		assertContains(t, noscript, `<a href="https://console.example.org/" hx-boost="false">BeeWii Console</a>`)
	}
	refuteContains(t, full, "console.example.org/?", "console.example.org/o/")
}

func TestShellSwitcherListsOrganizationsWithTheirRole(t *testing.T) {
	auth, tenancy := defaultFakes()
	tenancy.organizations = []tenantdomain.Organization{
		tenancy.resolveOrganization,
		{Slug: "research", Name: "Research Lab", Status: tenantdomain.StatusActive},
	}
	handler := newTestHandler(auth, tenancy, true)
	full, _ := pageBodies(t, handler, "/o/main/")
	// From two organizations, the account menu lists them, the current one
	// checked; the account button names the current one.
	menu := full[strings.Index(full, `aria-label="Compte"`):]
	assertContains(t, menu, ">Organisation", `data-href="/o/main/"`, `data-href="/o/research/"`, "Research Lab", ">RL</span>", "data-organization-name")
	if strings.Count(full, `data-href="/o/main/"`) != 1 || strings.Count(full, "Rôle : Membre") != 2 {
		t.Fatal("the switcher repeats or misses an organization")
	}
	assertContains(t, full, `<span class="truncate text-[12px] text-muted-foreground">Main</span>`, `<li><a href="/organizations">Changer d&#39;organisation</a></li>`)
	refuteContains(t, full, "data-organization-switcher")

	// A failed list keeps the current organization alone, with nothing to
	// switch to, rather than failing the page.
	tenancy.listErr = errors.New("database unavailable")
	full, _ = pageBodies(t, handler, "/o/main/")
	refuteContains(t, full, `data-href="/o/main/"`, `data-href="/o/research/"`, "data-organization-name")
}

func TestShellRestoresTheCollapsedSidebar(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, true)
	expanded := pageRequest(t, handler, "/o/main/", false).Body.String()
	collapsed := pageRequest(t, handler, "/o/main/", false, &http.Cookie{Name: "sidebar_state", Value: "false"}).Body.String()
	if !strings.Contains(expanded, `data-state="expanded"`) || strings.Contains(expanded, `data-collapsible="icon"`) {
		t.Fatal("the sidebar does not start expanded")
	}
	// Collapsed, it is a rail of icons with tooltips.
	if !strings.Contains(collapsed, `data-state="collapsed"`) || !strings.Contains(collapsed, `data-collapsible="icon"`) {
		t.Fatal("the collapsed sidebar cookie is ignored")
	}
}

// The tenant console has no organization switcher, so the account menu is the
// way back to an organization, with and without JavaScript.
func TestTenantConsoleShellLeadsBackToTheOrganizations(t *testing.T) {
	auth, tenancy := ownerFakes()
	handler := newTestHandler(auth, tenancy, true)
	for _, path := range []string{"/admin", "/admin/accounts", "/admin/audit"} {
		full, fragment := pageBodies(t, handler, path)
		for _, body := range []string{full, fragment} {
			assertContains(t, body, `id="app-sidebar"`, `id="contenu"`, `href="/admin/audit"`,
				`<a href="/organizations" data-slot="dropdown-menu-item"`, "Changer d&#39;organisation")
			refuteContains(t, body, "data-organization-switcher", "Accueil")
		}
	}
}

// Below md the sidebar needs its script to open, so the fallback links are
// repeated in the main region, on narrow screens while the sidebar is open.
func TestNoScriptFallbackReachesNarrowScreens(t *testing.T) {
	auth, tenancy := defaultFakes()
	tenancy.membershipRole = tenantdomain.OrganizationRoleAdmin
	handler := newTestHandler(auth, tenancy, true)
	full, _ := pageBodies(t, handler, "/o/main/")
	inset := full[strings.Index(full, `id="contenu"`):]
	fallback := inset[strings.Index(inset, "<noscript>"):strings.Index(inset, "</noscript>")]
	assertContains(t, fallback, `aria-label="Navigation sans JavaScript"`, "md:hidden",
		`href="/o/main/members"`, `action="/sign-out"`)
	refuteContains(t, fallback, `href="/organizations"`)

	// A collapsed sidebar also needs its script to reopen, so the fallback
	// then shows at every width.
	collapsed := pageRequest(t, handler, "/o/main/", false, &http.Cookie{Name: "sidebar_state", Value: "false"}).Body.String()
	inset = collapsed[strings.Index(collapsed, `id="contenu"`):]
	fallback = inset[strings.Index(inset, "<noscript>"):strings.Index(inset, "</noscript>")]
	assertContains(t, fallback, `aria-label="Navigation sans JavaScript"`, `href="/o/main/members"`, `action="/sign-out"`)
	refuteContains(t, fallback, "md:hidden")
}

func TestSignedOutPagesUseTheCenteredShell(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, false)
	for _, path := range []string{"/sign-in", "/missing"} {
		body := request(t, handler, http.MethodGet, "http://demo.localhost"+path, nil).Body.String()
		assertContains(t, body, `id="contenu"`, ">Chat</span>", `lang="fr"`, "Aller au contenu")
		refuteContains(t, body, `id="app-sidebar"`)
	}
}

func TestLayoutLoadsTheShellScriptsOnce(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, true)
	full, fragment := pageBodies(t, handler, "/o/main/")
	for _, script := range []string{`src="/assets/js/theme.js"`, `src="/assets/js/shell.js"`, `src="/assets/vendor/htmx.min.js"`, `src="/assets/js/ui/shadcn-templ-`} {
		if strings.Count(full, script) != 1 {
			t.Errorf("document loads %s %d times", script, strings.Count(full, script))
		}
		refuteContains(t, fragment, script)
	}
	refuteContains(t, full, `src="/components/`)
	assertContains(t, full, `"historyCacheSize":0`, `"refreshOnHistoryMiss":true`)
}

func TestEmbeddedAssetsServeWhatTheLayoutLoads(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, false)
	body := request(t, handler, http.MethodGet, "http://demo.localhost/sign-in", nil).Body.String()
	bundle := regexp.MustCompile(`src="(/assets/js/ui/shadcn-templ-[0-9a-f]+\.js)"`).FindStringSubmatch(body)
	if bundle == nil {
		t.Fatal("the layout loads no component bundle")
	}
	for _, path := range []string{bundle[1], "/assets/js/theme.js", "/assets/js/shell.js", "/assets/css/output.css", "/assets/vendor/htmx.min.js"} {
		if rec := request(t, handler, http.MethodGet, "http://demo.localhost"+path, nil); rec.Code != http.StatusOK {
			t.Errorf("GET %s status=%d", path, rec.Code)
		}
	}
}

func TestStylesheetCarriesTheDesignSystemTokens(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, false)
	css := request(t, handler, http.MethodGet, "http://demo.localhost/assets/css/output.css", nil).Body.String()
	assertContains(t, css,
		"font-family:Schibsted Grotesk", "../vendor/fonts/schibsted-grotesk-latin-wght-normal.woff2",
		"--palette-brand-600:", "--palette-neutral-0:", "--palette-dark-950:", "--palette-honey-500:",
		"--primary:var(--palette-neutral-900)", "--brand:var(--palette-brand-600)", "--selected:var(--brand-soft)",
		"--destructive-soft:", "--highlight:", "--ring-soft:", "--tint-blue-soft:", "--shadow-composer:",
	)
	refuteContains(t, css, "--palette-primary-", "--palette-surface-", "--palette-white", "--link:", "geist-latin-wght-normal")
}

func lastOrganizationCookie(t *testing.T, response *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

// An organization page remembers its organization once the membership-scoped
// lookup has authorized it, and nothing else does.
func TestOrganizationPagesRememberTheOrganization(t *testing.T) {
	auth, tenancy := ownerFakes()
	tenancy.membershipRole = tenantdomain.OrganizationRoleAdmin
	for _, development := range []bool{true, false} {
		handler := newTestHandler(auth, tenancy, development)
		name := lastOrganizationCookieName(development)
		sessionCookie := &http.Cookie{Name: sessionCookieName(development), Value: "valid"}
		get := func(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
			return request(t, handler, http.MethodGet, "http://demo.localhost"+path, nil, append(cookies, sessionCookie)...)
		}
		for _, path := range []string{"/o/main/", "/o/main/members"} {
			response := get(path)
			cookie := lastOrganizationCookie(t, response, name)
			if response.Code != http.StatusOK || cookie == nil || cookie.Value != "main" || cookie.Path != "/" || cookie.Domain != "" || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Secure == development || cookie.MaxAge <= 0 {
				t.Fatalf("development=%v %s: status %d, cookie %+v", development, path, response.Code, cookie)
			}
			if again := get(path, &http.Cookie{Name: name, Value: "main"}); lastOrganizationCookie(t, again, name) != nil {
				t.Fatalf("development=%v %s rewrites an unchanged organization", development, path)
			}
		}
		for _, path := range []string{"/o/unknown/", "/o/unknown/members", "/admin", "/admin/accounts", "/admin/organizations/main/members", "/organizations"} {
			if cookie := lastOrganizationCookie(t, get(path), name); cookie != nil {
				t.Fatalf("development=%v %s remembers %+v", development, path, cookie)
			}
		}
	}

	// A member without the route permission gets the 403, which remembers
	// nothing; a write remembers nothing either.
	tenancy.membershipRole = tenantdomain.OrganizationRoleMember
	handler := newTestHandler(auth, tenancy, true)
	if response := pageRequest(t, handler, "/o/main/members", false); response.Code != http.StatusForbidden || lastOrganizationCookie(t, response, developmentLastOrganizationCookieName) != nil {
		t.Fatalf("403: status %d, cookies %v", response.Code, response.Result().Cookies())
	}
	tenancy.membershipRole = tenantdomain.OrganizationRoleAdmin
	post := request(t, handler, http.MethodPost, "http://demo.localhost/o/main/members", strings.NewReader("user_id="+httpUserID+"&role=member&status=active"), session())
	if lastOrganizationCookie(t, post, developmentLastOrganizationCookieName) != nil {
		t.Fatal("a POST remembers the organization")
	}
}

// Pages outside an organization show the last visited one in the sidebar,
// else the first the person can access, never one they are not a member of.
func TestPagesOutsideAnOrganizationShowTheLastVisitedOne(t *testing.T) {
	second := tenantdomain.Organization{ID: "00000000-0000-0000-0000-000000000103", TenantID: httpTenantID, Slug: "second", Name: "Second", Status: tenantdomain.StatusActive}
	pages := []string{"/organizations", "/admin", "/admin/accounts", "/admin/audit", "/admin/plugins", "/admin/organizations/main/members"}
	for _, test := range []struct {
		name       string
		cookie     string
		resolveErr error
		want       string
	}{
		{name: "remembered", cookie: "main", want: "main"},
		{name: "no cookie falls back to the first accessible", want: "second"},
		{name: "stale cookie falls back", cookie: "gone", want: "second"},
		{name: "failed lookup falls back", cookie: "main", resolveErr: errors.New("database down"), want: "second"},
	} {
		t.Run(test.name, func(t *testing.T) {
			auth, tenancy := ownerFakes()
			tenancy.organizations = []tenantdomain.Organization{second}
			tenancy.resolveErr = test.resolveErr
			handler := newTestHandler(auth, tenancy, true)
			var cookies []*http.Cookie
			if test.cookie != "" {
				cookies = append(cookies, &http.Cookie{Name: developmentLastOrganizationCookieName, Value: test.cookie})
			}
			for _, path := range pages {
				for _, htmx := range []bool{false, true} {
					response := pageRequest(t, handler, path, htmx, cookies...)
					if response.Code != http.StatusOK {
						t.Fatalf("%s htmx=%v: status %d", path, htmx, response.Code)
					}
					assertContains(t, response.Body.String(), `href="/o/`+test.want+`/"`)
				}
			}
			if tenancy.gotTenant != httpTenantID || tenancy.gotUser != httpUserID {
				t.Fatalf("membership lookups for tenant %q user %q", tenancy.gotTenant, tenancy.gotUser)
			}
		})
	}

	// A tenant owner without a membership sees no organization, even with a
	// cookie naming one of the tenant.
	auth, tenancy := ownerFakes()
	tenancy.resolveOrganization = tenantdomain.Organization{}
	handler := newTestHandler(auth, tenancy, true)
	for _, path := range []string{"/admin", "/admin/plugins", "/admin/organizations/main/members"} {
		body := pageRequest(t, handler, path, false, &http.Cookie{Name: developmentLastOrganizationCookieName, Value: "main"}).Body.String()
		refuteContains(t, body, `href="/o/main/"`, "Accueil")
	}

	// An organization page shows its own organization, whatever is remembered.
	auth, tenancy = defaultFakes()
	tenancy.organizations = []tenantdomain.Organization{second}
	body := pageRequest(t, newTestHandler(auth, tenancy, true), "/o/main/", false, &http.Cookie{Name: developmentLastOrganizationCookieName, Value: "second"}).Body.String()
	assertContains(t, body, `href="/o/main/"`, `text-muted-foreground">Main</span>`)
	refuteContains(t, body, `text-muted-foreground">Second</span>`)
}

// Only an organization page remembers its organization: not the redirect of
// the organization home, a missing conversation, nor the day's budget the
// sidebar of a console page loads in the background.
func TestOnlyOrganizationPagesRememberTheOrganization(t *testing.T) {
	f := newDelegatedFixture(t, nil, memberToken)
	name := developmentLastOrganizationCookieName
	if cookie := lastOrganizationCookie(t, pageRequest(t, f.handler, "/o/main/chat", false), name); cookie == nil || cookie.Value != "main" {
		t.Fatalf("chat page cookie = %+v", cookie)
	}
	for _, path := range []string{"/o/main/", "/o/main/chat/00000000-0000-0000-0000-0000000000ff", "/o/main/chat/usage/today"} {
		response := pageRequest(t, f.handler, path, true)
		if cookie := lastOrganizationCookie(t, response, name); cookie != nil {
			t.Errorf("%s (status %d) remembers %+v", path, response.Code, cookie)
		}
	}
}

// A team page whose candidate lookup fails, and a search that refreshes its
// results as one types, remember nothing; the search page itself does.
func TestPagesRememberTheOrganizationOnlyOnceTheyAnswer(t *testing.T) {
	name := developmentLastOrganizationCookieName
	auth, tenancy, teams := teamFixtures(tenantdomain.OrganizationRoleAdmin)
	teams.candidatesErr = tenantdomain.ErrNotFound
	response := pageRequest(t, newTeamTestHandler(auth, tenancy, teams, nil), "/o/main/teams/platform", false)
	if response.Code != http.StatusNotFound || lastOrganizationCookie(t, response, name) != nil {
		t.Fatalf("failed team page: status %d, cookies %v", response.Code, response.Result().Cookies())
	}

	f := newChatFixture(t)
	results := httptest.NewRequest(http.MethodGet, "http://demo.localhost/o/main/chat/search?q=bonjour", nil)
	results.AddCookie(session())
	results.Header.Set("HX-Request", "true")
	results.Header.Set("HX-Target", searchResultsID)
	refresh := httptest.NewRecorder()
	f.handler.ServeHTTP(refresh, results)
	if refresh.Code != http.StatusOK || lastOrganizationCookie(t, refresh, name) != nil {
		t.Fatalf("search refresh: status %d, cookies %v", refresh.Code, refresh.Result().Cookies())
	}
	if cookie := lastOrganizationCookie(t, pageRequest(t, f.handler, "/o/main/chat/search?q=bonjour", false), name); cookie == nil || cookie.Value != "main" {
		t.Fatalf("search page cookie = %+v", cookie)
	}
}

// A usage page whose budget cannot be read answers its error without
// remembering the organization; the page that answers does.
func TestUsagePageRemembersTheOrganizationOnlyWhenItAnswers(t *testing.T) {
	name := developmentLastOrganizationCookieName
	failing := newDelegatedFixture(t, &staticGateways{err: errors.New("binding store down")}, memberToken)
	response := pageRequest(t, failing.handler, "/o/main/chat/usage", false)
	if response.Code == http.StatusOK || lastOrganizationCookie(t, response, name) != nil {
		t.Fatalf("failed usage page: status %d, cookies %v", response.Code, response.Result().Cookies())
	}
	f := newDelegatedFixture(t, nil, memberToken)
	if cookie := lastOrganizationCookie(t, pageRequest(t, f.handler, "/o/main/chat/usage", false), name); cookie == nil || cookie.Value != "main" {
		t.Fatalf("usage page cookie = %+v", cookie)
	}
}

// Without a configured chat, the conversation and search URLs answer 503 and
// remember nothing.
func TestUnconfiguredChatErrorsRememberNothing(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, true)
	for _, path := range []string{"/o/main/chat/00000000-0000-0000-0000-0000000000ff", "/o/main/chat/search?q=bonjour"} {
		response := pageRequest(t, handler, path, false, &http.Cookie{Name: developmentLastOrganizationCookieName, Value: "other"})
		if response.Code != http.StatusServiceUnavailable || lastOrganizationCookie(t, response, developmentLastOrganizationCookieName) != nil {
			t.Errorf("%s: status %d, cookies %v", path, response.Code, response.Result().Cookies())
		}
	}
}
