package httpadapter

import (
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/beewii/chat/internal/adapter/driving/http/brand"
)

func newBrandedTestHandler(t *testing.T) (http.Handler, brand.Pack) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	pack, err := brand.Load(brand.Config{
		Name:           "Acme <Chat>",
		Tagline:        "par Acme",
		SourceURL:      "https://git.example.org/chat",
		LogoFile:       write("logo.svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`),
		FaviconFile:    write("favicon.png", "\x89PNG\r\n\x1a\n"),
		StylesheetFile: write("theme.css", ":root { --palette-brand-600: #0a5bd4; }"),
	})
	if err != nil {
		t.Fatal(err)
	}
	auth, tenancy := defaultFakes()
	return NewHandler(Options{DefaultLocale: "fr", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Readiness: fakeReadiness{}, Auth: auth, Tenancy: tenancy, BaseURL: "http://app.localhost:8080", SessionTTL: time.Hour, AuthRequestTTL: 10 * time.Minute, AuthHandoffTTL: time.Minute, AuthRateLimitPerClient: 30, AuthRateLimitGlobal: 100, TenantConsoleWrites: true, Development: true, Brand: pack}), pack
}

func TestConfiguredBrandRendersOnEveryShell(t *testing.T) {
	handler, pack := newBrandedTestHandler(t)
	brand := pack.Brand()
	full, fragment := pageBodies(t, handler, "/o/main/")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "<title>Main - Acme &lt;Chat&gt;</title>", ">Acme &lt;Chat&gt;</span>", ">par Acme</span>",
			`src="`+brand.LogoURL+`" alt="" aria-hidden="true"`, `href="https://git.example.org/chat"`, "Logiciel libre sous licence AGPL-3.0")
		refuteContains(t, body, ">Chat</span>")
	}
	assertContains(t, full, `<link rel="icon" href="`+brand.FaviconURL+`">`, `<link rel="stylesheet" href="/assets/css/output.css"><link rel="stylesheet" href="`+brand.StylesheetURL+`">`)

	// Without JavaScript the sidebar cannot open on narrow screens, so the
	// fallback links carry the source link too.
	inset := full[strings.Index(full, `id="contenu"`):]
	fallback := inset[strings.Index(inset, "<noscript>"):strings.Index(inset, "</noscript>")]
	assertContains(t, fallback, `href="https://git.example.org/chat"`, "Logiciel libre sous licence AGPL-3.0")

	// A long configured name wraps instead of pushing the controls away.
	assertContains(t, full, `class="flex min-w-0 flex-1 flex-col leading-[1.1]"`, `[overflow-wrap:anywhere]">Acme &lt;Chat&gt;</span>`)

	for _, path := range []string{"/sign-in", "/missing"} {
		body := request(t, handler, http.MethodGet, "http://demo.localhost"+path, nil).Body.String()
		assertContains(t, body, ">Acme &lt;Chat&gt;</span>", " - Acme &lt;Chat&gt;</title>", `href="https://git.example.org/chat"`)
	}
}

func TestDefaultBrandHasNoBrandFiles(t *testing.T) {
	auth, tenancy := defaultFakes()
	full, _ := pageBodies(t, newTestHandler(auth, tenancy, true), "/o/main/")
	assertContains(t, full, "<title>Main - Chat</title>", ">Chat</span>", "Logiciel libre sous licence AGPL-3.0")
	refuteContains(t, full, `rel="icon"`, brand.Prefix, "code source")
}

func TestBrandFilesAreServedOnEveryHostBehindTheMiddleware(t *testing.T) {
	handler, pack := newBrandedTestHandler(t)
	page := request(t, handler, http.MethodGet, "http://demo.localhost/sign-in", nil)
	pagePolicy := page.Header().Get("Content-Security-Policy")
	// A brand stylesheet is held to the page policy: same-origin styles and
	// fonts only.
	for _, directive := range []string{"default-src 'self'", "style-src 'self'", "font-src 'self'", "img-src 'self' data:"} {
		if !strings.Contains(pagePolicy, directive) {
			t.Fatalf("page policy %q lacks %q", pagePolicy, directive)
		}
	}
	for _, host := range []string{"demo.localhost", "app.localhost:8080", "unknown.localhost"} {
		rec := request(t, handler, http.MethodGet, "http://"+host+pack.Brand().LogoURL, nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/svg+xml" {
			t.Fatalf("%s logo status=%d type=%q", host, rec.Code, rec.Header().Get("Content-Type"))
		}
		if policy := rec.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "sandbox") || !strings.Contains(policy, "default-src 'none'") {
			t.Fatalf("%s logo policy = %q", host, policy)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Request-ID") == "" {
			t.Fatalf("%s logo skipped the middleware: %v", host, rec.Header())
		}
	}
	if rec := request(t, handler, http.MethodGet, "http://demo.localhost/brand/missing.css", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing brand file status=%d", rec.Code)
	}
}
