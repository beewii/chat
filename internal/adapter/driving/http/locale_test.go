package httpadapter

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	authdomain "github.com/beewii/chat/internal/core/auth/domain"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

func localizedRequest(t *testing.T, handler http.Handler, rawURL, acceptLanguage string, htmx bool, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, rawURL, nil)
	if acceptLanguage != "" {
		req.Header.Set("Accept-Language", acceptLanguage)
	}
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestPagesRenderInTheNegotiatedLanguage(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, true)
	for _, test := range []struct {
		name, acceptLanguage string
		cookie               *http.Cookie
		lang, signIn         string
	}{
		{name: "default", lang: "fr", signIn: "Continuer avec Example"},
		{name: "english header", acceptLanguage: "en-GB,en;q=0.9", lang: "en", signIn: "Continue with Example"},
		{name: "spanish header", acceptLanguage: "es-419", lang: "es", signIn: "Continuar con Example"},
		{name: "unsupported header", acceptLanguage: "de", lang: "fr", signIn: "Continuer avec Example"},
		{name: "cookie wins", acceptLanguage: "en", cookie: &http.Cookie{Name: developmentLocaleCookieName, Value: "es"}, lang: "es", signIn: "Continuar con Example"},
		{name: "invalid cookie ignored", acceptLanguage: "en", cookie: &http.Cookie{Name: developmentLocaleCookieName, Value: "de"}, lang: "en", signIn: "Continue with Example"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var cookies []*http.Cookie
			if test.cookie != nil {
				cookies = append(cookies, test.cookie)
			}
			full := localizedRequest(t, handler, "http://demo.localhost/sign-in", test.acceptLanguage, false, cookies...)
			body := full.Body.String()
			if full.Code != http.StatusOK || !strings.Contains(body, `<html lang="`+test.lang+`">`) || !strings.Contains(body, test.signIn) {
				t.Fatalf("status=%d body=%s", full.Code, body)
			}
			if got := full.Header().Get("Content-Language"); got != test.lang {
				t.Fatalf("Content-Language=%q", got)
			}
			if vary := full.Header().Values("Vary"); !slices.Contains(vary, "Accept-Language, Cookie") {
				t.Fatalf("Vary=%v", vary)
			}
			fragment := localizedRequest(t, handler, "http://demo.localhost/sign-in", test.acceptLanguage, true, cookies...)
			if !strings.Contains(fragment.Body.String(), test.signIn) {
				t.Fatalf("fragment=%s", fragment.Body.String())
			}
		})
	}
}

func TestTranslatedValuesAreEscaped(t *testing.T) {
	auth, tenancy := defaultFakes()
	auth.providers = []authdomain.Provider{{ID: "oidc", Name: "<b>SSO</b>"}}
	rec := localizedRequest(t, newTestHandler(auth, tenancy, true), "http://demo.localhost/sign-in", "en", false)
	if body := rec.Body.String(); strings.Contains(body, "<b>SSO</b>") || !strings.Contains(body, "Continue with &lt;b&gt;SSO&lt;/b&gt;") {
		t.Fatalf("body=%s", body)
	}
}

func TestAssetsAndHealthAreNotVariedByLanguage(t *testing.T) {
	auth, tenancy := defaultFakes()
	rec := localizedRequest(t, newTestHandler(auth, tenancy, true), "http://demo.localhost/health/live", "en", false)
	if rec.Header().Get("Content-Language") != "" || len(rec.Header().Values("Vary")) != 0 {
		t.Fatalf("headers=%v", rec.Header())
	}
}

func postLocale(t *testing.T, handler http.Handler, origin string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://demo.localhost/locale", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestSetLocaleStoresTheChoiceAndRedirectsLocally(t *testing.T) {
	auth, tenancy := defaultFakes()
	for _, test := range []struct{ returnTo, location string }{
		{"/o/main/?q=1", "/o/main/?q=1"},
		{"", "/"},
		{"//evil.example/path", "/"},
		{"https://evil.example/", "/"},
		{"/\\evil.example", "/"},
		{"javascript:alert(1)", "/"},
		{"/ok\r\nSet-Cookie: x=y", "/"},
	} {
		rec := postLocale(t, newTestHandler(auth, tenancy, true), "", url.Values{"locale": {"en"}, "return_to": {test.returnTo}})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != test.location {
			t.Fatalf("return_to %q: status=%d location=%q", test.returnTo, rec.Code, rec.Header().Get("Location"))
		}
		cookies := rec.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != developmentLocaleCookieName || cookies[0].Value != "en" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].MaxAge <= 0 {
			t.Fatalf("cookies=%+v", cookies)
		}
	}
	production := postLocale(t, newTestHandler(auth, tenancy, false), "", url.Values{"locale": {"es"}})
	if cookie := production.Result().Cookies()[0]; cookie.Name != productionLocaleCookieName || !cookie.Secure || cookie.Domain != "" || cookie.Path != "/" {
		t.Fatalf("production cookie=%+v", cookie)
	}
}

func TestSetLocaleRejectsUnsupportedLanguagesAndCrossOriginPosts(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, true)
	for _, locale := range []string{"", "de", "FR", "fr-CA"} {
		if rec := postLocale(t, handler, "", url.Values{"locale": {locale}}); rec.Code != http.StatusBadRequest || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("locale %q: status=%d", locale, rec.Code)
		}
	}
	if rec := postLocale(t, handler, "https://evil.example", url.Values{"locale": {"en"}}); rec.Code != http.StatusForbidden || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("cross-origin status=%d", rec.Code)
	}
}

// The sign-in card offers the switch as a form; the application shell offers
// it in the account menu, which shell.js submits through the hidden form.
func TestLocaleSwitchIsOfferedWhereThePersonIs(t *testing.T) {
	auth, tenancy := defaultFakes()
	tenancy.organizations = []tenantdomain.Organization{tenancy.resolveOrganization}
	handler := newTestHandler(auth, tenancy, true)
	signIn := localizedRequest(t, handler, "http://demo.localhost/sign-in?x=1", "es", false).Body.String()
	for _, want := range []string{`action="/locale"`, `name="return_to" value="/sign-in?x=1"`, `value="es" lang="es" aria-pressed="true"`, `value="fr" lang="fr" aria-pressed="false"`, `title="Français"`} {
		if !strings.Contains(signIn, want) {
			t.Fatalf("sign-in lacks %q", want)
		}
	}
	shell := localizedRequest(t, handler, "http://demo.localhost/o/main/", "en", false, &http.Cookie{Name: developmentSessionCookieName, Value: "valid"})
	body := shell.Body.String()
	for _, want := range []string{`id="locale-form"`, `name="return_to" value="/o/main/"`, `data-locale="es"`, `data-locale="fr"`, `id="client-messages"`} {
		if shell.Code != http.StatusOK || !strings.Contains(body, want) {
			t.Fatalf("shell status=%d lacks %q", shell.Code, want)
		}
	}
}

// dynamicPrefixes are the key groups a caller completes at runtime; every
// other catalog key must appear literally in a template, a Go file or a script.
var dynamicPrefixes = []string{"locale.", "email."}

var (
	translateCall = regexp.MustCompile(`\bt\((?:ctx|r\.Context\(\)), "([^"]*)"`)
	keyLiteral    = regexp.MustCompile(`"([a-z][a-z0-9_]*(?:\.[a-z0-9_]+)+)"`)
)

// TestMessageKeysMatchTheSourceCatalog keeps the code and locales/en.json in
// step: every key the code translates exists, and every catalog key is used.
func TestMessageKeysMatchTheSourceCatalog(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "i18n", "locales", "en.json"))
	if err != nil {
		t.Fatal(err)
	}
	var catalog map[string]any
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	var sources []string
	// Bundled plugins render the same catalogs.
	plugins := filepath.Join("..", "..", "..", "..", "plugins")
	for _, pattern := range []string{"*.templ", "*.go", "components/*.templ", "components/*.go", filepath.Join("..", "..", "..", "..", "assets", "js", "*.js"), filepath.Join(plugins, "*", "*.templ"), filepath.Join(plugins, "*", "*.go")} {
		paths, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			if !strings.HasSuffix(path, "_test.go") && !strings.HasSuffix(path, "_templ.go") {
				sources = append(sources, path)
			}
		}
	}
	used := map[string]bool{}
	for _, source := range sources {
		content, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range translateCall.FindAllStringSubmatch(string(content), -1) {
			if key := match[1]; !strings.HasSuffix(key, ".") {
				if _, ok := catalog[key]; !ok {
					t.Errorf("%s: key %q is not in en.json", source, key)
				}
			}
		}
		for _, match := range keyLiteral.FindAllStringSubmatch(string(content), -1) {
			used[match[1]] = true
		}
	}
	// The console builds plugin.<name>.title and .description at runtime, and
	// each bundled plugin must define both.
	mains, _ := filepath.Glob(filepath.Join(plugins, "*", "main.go"))
	for _, main := range mains {
		name := filepath.Base(filepath.Dir(main))
		for _, key := range []string{"plugin." + name + ".title", "plugin." + name + ".description"} {
			if _, ok := catalog[key]; !ok {
				t.Errorf("bundled plugin %q has no %q key", name, key)
			}
			used[key] = true
		}
	}
	for key := range catalog {
		dynamic := slices.ContainsFunc(dynamicPrefixes, func(prefix string) bool { return strings.HasPrefix(key, prefix) })
		if !dynamic && !used[key] {
			t.Errorf("key %q in en.json is unused", key)
		}
	}
}

func TestTheAccountLanguageWinsForASignedInPerson(t *testing.T) {
	session := &http.Cookie{Name: developmentSessionCookieName, Value: "valid"}
	choice := &http.Cookie{Name: developmentLocaleCookieName, Value: "es"}
	for _, test := range []struct{ name, stored, lang string }{
		{name: "no account choice keeps the cookie", lang: "es"},
		{name: "supported", stored: "en", lang: "en"},
		{name: "closest supported", stored: "en-GB", lang: "en"},
		{name: "unsupported falls back to the default", stored: "pt-BR", lang: "fr"},
	} {
		t.Run(test.name, func(t *testing.T) {
			auth, tenancy := defaultFakes()
			tenancy.organizations = []tenantdomain.Organization{tenancy.resolveOrganization}
			auth.identity.Locale = test.stored
			handler := newTestHandler(auth, tenancy, true)
			for _, htmx := range []bool{false, true} {
				rec := localizedRequest(t, handler, "http://demo.localhost/o/main/", "es", htmx, session, choice)
				if rec.Code != http.StatusOK || rec.Header().Get("Content-Language") != test.lang {
					t.Fatalf("htmx=%v status=%d Content-Language=%q", htmx, rec.Code, rec.Header().Get("Content-Language"))
				}
				if !htmx && !strings.Contains(rec.Body.String(), `<html lang="`+test.lang+`">`) {
					t.Fatalf("body=%s", rec.Body.String())
				}
			}
		})
	}
	// Signed out, the cookie alone decides, whatever the account stored.
	auth, tenancy := defaultFakes()
	auth.identity.Locale = "en"
	rec := localizedRequest(t, newTestHandler(auth, tenancy, true), "http://demo.localhost/sign-in", "fr", false, choice)
	if rec.Header().Get("Content-Language") != "es" {
		t.Fatalf("signed out Content-Language=%q", rec.Header().Get("Content-Language"))
	}
}

func postLocaleSignedIn(t *testing.T, handler http.Handler, locale string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://demo.localhost/locale", strings.NewReader(url.Values{"locale": {locale}, "return_to": {"/o/main/"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: developmentSessionCookieName, Value: "valid"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// The locale is the one member field a person changes in Chat whoever owns
// the member family: under control-plane ownership every other account write
// stays refused, and this one still reaches the account.
func TestSetLocaleWritesTheAccountOfASignedInPerson(t *testing.T) {
	for _, consoleWrites := range []bool{false, true} {
		auth, tenancy := defaultFakes()
		handler := newTestHandlerWithConsole(auth, tenancy, true, consoleWrites)
		rec := postLocaleSignedIn(t, handler, "en")
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/o/main/" {
			t.Fatalf("consoleWrites=%v status=%d", consoleWrites, rec.Code)
		}
		want := authdomain.LocaleChange{TenantID: httpTenantID, UserID: httpUserID, RequestID: rec.Header().Get("X-Request-ID"), Locale: "en"}
		if len(auth.locales) != 1 || auth.locales[0] != want || len(want.RequestID) != 32 {
			t.Fatalf("consoleWrites=%v locales=%+v want %+v", consoleWrites, auth.locales, want)
		}
		if cookies := rec.Result().Cookies(); len(cookies) != 1 || cookies[0].Name != developmentLocaleCookieName || cookies[0].Value != "en" {
			t.Fatalf("cookies=%+v", cookies)
		}
		if !consoleWrites {
			refused := request(t, handler, http.MethodPost, "http://demo.localhost/admin/accounts/"+httpUserID+"/status", strings.NewReader("status=suspended"), &http.Cookie{Name: developmentSessionCookieName, Value: "valid"})
			if refused.Code == http.StatusSeeOther || tenancy.writes != 0 {
				t.Fatalf("managed account status write status=%d writes=%d", refused.Code, tenancy.writes)
			}
		}
	}
}

func TestSetLocaleKeepsTheCookieOnlyWhenSignedOut(t *testing.T) {
	auth, tenancy := defaultFakes()
	rec := postLocale(t, newTestHandler(auth, tenancy, true), "", url.Values{"locale": {"es"}})
	if rec.Code != http.StatusSeeOther || len(rec.Result().Cookies()) != 1 || len(auth.locales) != 0 {
		t.Fatalf("status=%d cookies=%v locales=%+v", rec.Code, rec.Result().Cookies(), auth.locales)
	}
}

func TestSetLocaleFailsWithoutTheCookieWhenTheAccountWriteFails(t *testing.T) {
	auth, tenancy := defaultFakes()
	auth.localeErr = errors.New("database unavailable")
	rec := postLocaleSignedIn(t, newTestHandler(auth, tenancy, true), "en")
	if rec.Code != http.StatusInternalServerError || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("status=%d cookies=%v", rec.Code, rec.Result().Cookies())
	}
	if rec := postLocaleSignedIn(t, newTestHandler(auth, tenancy, true), "pt-BR"); rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported choice status=%d", rec.Code)
	}
}

func TestSetLocaleFailsWithoutTheCookieWhenTheSessionLookupFails(t *testing.T) {
	auth, tenancy := defaultFakes()
	auth.resolveErr = errors.New("database unavailable")
	rec := postLocaleSignedIn(t, newTestHandler(auth, tenancy, true), "en")
	if rec.Code != http.StatusInternalServerError || len(rec.Result().Cookies()) != 0 || len(auth.locales) != 0 {
		t.Fatalf("status=%d cookies=%v locales=%+v", rec.Code, rec.Result().Cookies(), auth.locales)
	}
}

func TestSetLocaleKeepsTheCookieOnlyForAnUnknownSession(t *testing.T) {
	auth, tenancy := defaultFakes()
	req := httptest.NewRequest(http.MethodPost, "http://demo.localhost/locale", strings.NewReader(url.Values{"locale": {"es"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: developmentSessionCookieName, Value: "expired"})
	rec := httptest.NewRecorder()
	newTestHandler(auth, tenancy, true).ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || len(rec.Result().Cookies()) != 1 || len(auth.locales) != 0 {
		t.Fatalf("status=%d cookies=%v locales=%+v", rec.Code, rec.Result().Cookies(), auth.locales)
	}
}
