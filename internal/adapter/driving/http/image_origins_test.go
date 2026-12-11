package httpadapter

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
	tenantservice "github.com/beewii/chat/internal/core/tenancy/service"
)

// memoryImageOrigins is the store behind the real image origin service, so
// the tests exercise its permission check and normalization.
type memoryImageOrigins struct {
	// mu guards origins between a stream's reads and a test that changes
	// them meanwhile.
	mu      sync.Mutex
	origins []tenantdomain.ImageOrigin
	actor   tenantdomain.Actor
	listErr error
}

func (s *memoryImageOrigins) ListImageOrigins(_ context.Context, tenantID string) ([]tenantdomain.ImageOrigin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	var result []tenantdomain.ImageOrigin
	for _, item := range s.origins {
		if item.TenantID == tenantID {
			result = append(result, item)
		}
	}
	return result, nil
}

func (s *memoryImageOrigins) AddImageOrigin(_ context.Context, actor tenantdomain.Actor, origin string) (tenantdomain.ImageOrigin, bool, error) {
	s.actor = actor
	for _, item := range s.origins {
		if item.TenantID == actor.TenantID && item.Origin == origin {
			return item, false, nil
		}
	}
	if len(s.origins) >= tenantdomain.MaxImageOrigins {
		return tenantdomain.ImageOrigin{}, false, tenantdomain.ErrConflict
	}
	item := tenantdomain.ImageOrigin{TenantID: actor.TenantID, Origin: origin, CreatedBy: actor.UserID, CreatedAt: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)}
	s.origins = append(s.origins, item)
	return item, true, nil
}

func (s *memoryImageOrigins) RemoveImageOrigin(_ context.Context, actor tenantdomain.Actor, origin string) (bool, error) {
	s.actor = actor
	kept := s.origins[:0]
	for _, item := range s.origins {
		if item.Origin != origin {
			kept = append(kept, item)
		}
	}
	removed := len(kept) < len(s.origins)
	s.origins = kept
	return removed, nil
}

func newImageOriginsTestHandler(auth *fakeAuth, tenancy *fakeTenancy, store *memoryImageOrigins) http.Handler {
	return newImageOriginsLoggingHandler(auth, tenancy, store, io.Discard)
}

func newImageOriginsLoggingHandler(auth *fakeAuth, tenancy *fakeTenancy, store *memoryImageOrigins, logs io.Writer) http.Handler {
	return NewHandler(Options{DefaultLocale: "fr", Logger: slog.New(slog.NewTextHandler(logs, nil)), Readiness: fakeReadiness{}, Auth: auth, Tenancy: tenancy,
		BaseURL: "http://app.localhost:8080", SessionTTL: time.Hour, AuthRequestTTL: 10 * time.Minute, AuthHandoffTTL: time.Minute,
		AuthRateLimitPerClient: 30, AuthRateLimitGlobal: 100, Development: true, ImageOrigins: tenantservice.NewImageOrigins(store)})
}

func postImageOrigin(handler http.Handler, path, body string, htmx bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://demo.localhost"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(session())
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestAdminImageOriginsPage(t *testing.T) {
	auth, tenancy := ownerFakes()
	store := &memoryImageOrigins{origins: []tenantdomain.ImageOrigin{{TenantID: httpTenantID, Origin: "https://media.example.com", CreatedAt: time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)}}}
	full, fragment := pageBodies(t, newImageOriginsTestHandler(auth, tenancy, store), "/admin/images")
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			"Images dans les réponses", `href="/admin/images" aria-current="page"`,
			"Chaque origine reçoit des données des conversations",
			"https://media.example.com", "Ajoutée le 2026-12-07",
			`action="/admin/images/remove"`, `name="origin" value="https://media.example.com"`, `aria-label="Retirer https://media.example.com"`,
			`action="/admin/images"`, `id="image-origin"`, `for="image-origin"`)
	}
	empty := &memoryImageOrigins{}
	full, _ = pageBodies(t, newImageOriginsTestHandler(auth, tenancy, empty), "/admin/images")
	assertContains(t, full, "Aucune origine n&#39;est autorisée")
}

func TestAdminImageOriginsAreTheTenantOwnersAlone(t *testing.T) {
	auth, tenancy := defaultFakes()
	store := &memoryImageOrigins{}
	handler := newImageOriginsTestHandler(auth, tenancy, store)
	if rec := pageRequest(t, handler, "/admin/images", false); rec.Code != http.StatusForbidden {
		t.Fatalf("member read status=%d", rec.Code)
	}
	for _, path := range []string{"/admin/images", "/admin/images/remove"} {
		if rec := postImageOrigin(handler, path, "origin=https%3A%2F%2Fmedia.example.com", false); rec.Code != http.StatusForbidden {
			t.Fatalf("member POST %s status=%d", path, rec.Code)
		}
	}
	if len(store.origins) != 0 || store.actor.UserID != "" {
		t.Fatalf("a member reached the store: %+v", store)
	}
}

func TestAdminImageOriginsAddAndRemove(t *testing.T) {
	auth, tenancy := ownerFakes()
	store := &memoryImageOrigins{}
	handler := newImageOriginsTestHandler(auth, tenancy, store)
	rec := postImageOrigin(handler, "/admin/images", "origin=HTTPS%3A%2F%2FMedia.Example.com%2F", false)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/images" {
		t.Fatalf("add status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if len(store.origins) != 1 || store.origins[0].Origin != "https://media.example.com" || store.actor.UserID != httpUserID || store.actor.TenantID != httpTenantID {
		t.Fatalf("stored %+v by %+v", store.origins, store.actor)
	}
	rec = postImageOrigin(handler, "/admin/images/remove", "origin=https%3A%2F%2Fmedia.example.com", false)
	if rec.Code != http.StatusSeeOther || len(store.origins) != 0 {
		t.Fatalf("remove status=%d origins=%+v", rec.Code, store.origins)
	}
}

func TestAdminImageOriginsLogOnlyActualChanges(t *testing.T) {
	auth, tenancy := ownerFakes()
	store := &memoryImageOrigins{}
	var logs bytes.Buffer
	handler := newImageOriginsLoggingHandler(auth, tenancy, store, &logs)
	for range 2 {
		if rec := postImageOrigin(handler, "/admin/images", "origin=https%3A%2F%2Fmedia.example.com", false); rec.Code != http.StatusSeeOther {
			t.Fatalf("add status=%d", rec.Code)
		}
	}
	if got := strings.Count(logs.String(), `msg="image origin added"`); got != 1 || len(store.origins) != 1 {
		t.Fatalf("logged %d additions for %d origins:\n%s", got, len(store.origins), logs.String())
	}
	for range 2 {
		if rec := postImageOrigin(handler, "/admin/images/remove", "origin=https%3A%2F%2Fmedia.example.com", false); rec.Code != http.StatusSeeOther {
			t.Fatalf("remove status=%d", rec.Code)
		}
	}
	if got := strings.Count(logs.String(), `msg="image origin removed"`); got != 1 || len(store.origins) != 0 {
		t.Fatalf("logged %d removals, %d origins left:\n%s", got, len(store.origins), logs.String())
	}
}

func TestAdminImageOriginsExplainARefusedOrigin(t *testing.T) {
	auth, tenancy := ownerFakes()
	store := &memoryImageOrigins{}
	handler := newImageOriginsTestHandler(auth, tenancy, store)
	for _, htmx := range []bool{false, true} {
		rec := postImageOrigin(handler, "/admin/images", "origin=http%3A%2F%2Fmedia.example.com%2Fgifs", htmx)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("htmx=%v status=%d", htmx, rec.Code)
		}
		assertContains(t, rec.Body.String(), `value="http://media.example.com/gifs"`, `aria-invalid="true"`, `aria-describedby="image-origin-error"`,
			`id="image-origin-error" role="alert"`, "Saisissez une origine HTTPS")
		if htmx == strings.HasPrefix(rec.Body.String(), "<!doctype html>") {
			t.Fatalf("htmx=%v answered the wrong shape", htmx)
		}
	}
	for range tenantdomain.MaxImageOrigins {
		store.origins = append(store.origins, tenantdomain.ImageOrigin{TenantID: httpTenantID, Origin: "https://x.example.com"})
	}
	rec := postImageOrigin(handler, "/admin/images", "origin=https%3A%2F%2Fmedia.example.com", false)
	if rec.Code != http.StatusConflict {
		t.Fatalf("bounded add status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), "Le tenant autorise déjà 20 origines.")
}

func TestPagesAllowTheTenantImageOriginsInTheirPolicy(t *testing.T) {
	auth, tenancy := ownerFakes()
	store := &memoryImageOrigins{origins: []tenantdomain.ImageOrigin{
		{TenantID: httpTenantID, Origin: "https://media.example.com"},
		{TenantID: httpTenantID, Origin: "https://bad.example.com; script-src *"},
	}}
	handler := newImageOriginsTestHandler(auth, tenancy, store)
	for _, path := range []string{"/admin", "/admin/images"} {
		policy := pageRequest(t, handler, path, false).Header().Get("Content-Security-Policy")
		if !strings.Contains(policy, "img-src 'self' data: https://media.example.com;") || strings.Contains(policy, "bad.example.com") {
			t.Fatalf("%s policy = %q", path, policy)
		}
	}
	// A visitor who is not signed in gets the policy without them.
	signIn := request(t, handler, http.MethodGet, "http://demo.localhost/sign-in", nil)
	if policy := signIn.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "img-src 'self' data:;") {
		t.Fatalf("sign-in policy = %q", policy)
	}
}

func TestRepliesShowImagesOfTheTenantOriginsOnly(t *testing.T) {
	store := &memoryImageOrigins{origins: []tenantdomain.ImageOrigin{{TenantID: httpTenantID, Origin: "https://media.example.com"}}}
	fixture := newChatFixtureWithImages(t, nil, nil, tenantservice.NewImageOrigins(store))
	fixture.xolo.update(func(x *fakeXolo) {
		x.reply = "Voici :\n\n![Arthur](https://media.example.com/arthur.gif) ![Pistage](https://evil.example/pixel.gif)"
	})
	path := fixture.start(t, "Un GIF ?")
	rec := pageRequest(t, fixture.handler, path, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("conversation status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), `<img src="https://media.example.com/arthur.gif" alt="Arthur" referrerpolicy="no-referrer" loading="lazy" decoding="async"/>`,
		`Pistage <span class="image-blocked">Contenu tiers provenant de evil.example retiré conformément à la politique de sécurité.</span>`)
	refuteContains(t, rec.Body.String(), "evil.example/pixel.gif")
	if policy := rec.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "img-src 'self' data: https://media.example.com;") {
		t.Fatalf("conversation policy = %q", policy)
	}

	without := newChatFixture(t)
	without.xolo.update(func(x *fakeXolo) { x.reply = "![Arthur](https://media.example.com/arthur.gif)" })
	body := pageRequest(t, without.handler, without.start(t, "Un GIF ?"), false).Body.String()
	assertContains(t, body, `Arthur <span class="image-blocked">Contenu tiers provenant de media.example.com retiré`)
	refuteContains(t, body, "<img")
}

// The Markdown a reply streams goes through the same image filter as the
// stored reply.
func TestStreamedRepliesShowImagesOfTheTenantOriginsOnly(t *testing.T) {
	store := &memoryImageOrigins{origins: []tenantdomain.ImageOrigin{{TenantID: httpTenantID, Origin: "https://media.example.com"}}}
	fixture := newChatFixtureWithImages(t, nil, nil, tenantservice.NewImageOrigins(store))
	hold := make(chan struct{})
	fixture.xolo.update(func(x *fakeXolo) {
		x.reply, x.hold = "![Arthur](https://media.example.com/arthur.gif) ![Pistage](https://evil.example/pixel.gif)", hold
	})
	path := sentLocation(t, fixture.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Un GIF ?"}}))
	fixture.store.mu.Lock()
	replyID := fixture.store.conversations[0].messages[1].ID
	fixture.store.mu.Unlock()

	events := fixture.streamEvents(t, fmt.Sprintf("%s/replies/%d/stream", path, replyID), "text")
	text := events[len(events)-1]
	close(hold)
	assertContains(t, text, `<img src="https://media.example.com/arthur.gif" alt="Arthur" referrerpolicy="no-referrer" loading="lazy" decoding="async"/>`,
		`Pistage <span class="image-blocked">Contenu tiers provenant de evil.example retiré`)
	refuteContains(t, text, "evil.example/pixel.gif")
	fixture.settle(t, path)
}

// An origin removed while a reply generates no longer shows in the text it
// streams next, nor in its final rendering: each one reads the origins again.
func TestStreamedReplyFollowsTheOriginsAsTheyNowStand(t *testing.T) {
	store := &memoryImageOrigins{origins: []tenantdomain.ImageOrigin{{TenantID: httpTenantID, Origin: "https://media.example.com"}}}
	fixture := newChatFixtureWithImages(t, nil, nil, tenantservice.NewImageOrigins(store))
	hold, thenHold := make(chan struct{}), make(chan struct{})
	fixture.xolo.update(func(x *fakeXolo) {
		x.reply, x.hold = "![Avant](https://media.example.com/avant.gif)", hold
		x.then, x.thenHold = " ![Arthur](https://media.example.com/arthur.gif)", thenHold
	})
	path := sentLocation(t, fixture.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {"Un GIF ?"}}))
	fixture.store.mu.Lock()
	replyID := fixture.store.conversations[0].messages[1].ID
	fixture.store.mu.Unlock()

	server := httptest.NewServer(fixture.handler)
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
	nextEvent := func() string {
		t.Helper()
		var event strings.Builder
		for !strings.HasSuffix(event.String(), "\n\n") {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("stream ended within an event: %q", event.String())
			}
			event.WriteString(line)
		}
		return event.String()
	}
	assertContains(t, nextEvent(), "event: text\n", `<img src="https://media.example.com/avant.gif"`)

	store.mu.Lock()
	store.origins = nil
	store.mu.Unlock()
	close(hold)
	next := nextEvent()
	assertContains(t, next, "event: text\n", `Arthur <span class="image-blocked">Contenu tiers provenant de media.example.com retiré`)
	refuteContains(t, next, "<img")

	close(thenHold)
	rest, _ := io.ReadAll(reader)
	assertContains(t, string(rest), "event: done\n", `Arthur <span class="image-blocked">Contenu tiers provenant de media.example.com retiré`)
	refuteContains(t, string(rest), "<img")
}

func TestRepliesShowNoImageWhenTheOriginsCannotBeRead(t *testing.T) {
	store := &memoryImageOrigins{
		origins: []tenantdomain.ImageOrigin{{TenantID: httpTenantID, Origin: "https://media.example.com"}},
		listErr: errors.New("database unavailable"),
	}
	fixture := newChatFixtureWithImages(t, nil, nil, tenantservice.NewImageOrigins(store))
	fixture.xolo.update(func(x *fakeXolo) { x.reply = "Voici le GIF : ![Arthur](https://media.example.com/arthur.gif)" })
	rec := pageRequest(t, fixture.handler, fixture.start(t, "Un GIF ?"), false)
	if rec.Code != http.StatusOK {
		t.Fatalf("conversation status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), "Voici le GIF :", `Arthur <span class="image-blocked">Contenu tiers provenant de media.example.com retiré`)
	refuteContains(t, rec.Body.String(), "<img", "media.example.com/arthur.gif")
	if policy := rec.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "img-src 'self' data:;") {
		t.Fatalf("conversation policy = %q", policy)
	}
}

func TestPluginPagesAllowTheTenantImageOriginsInTheirPolicy(t *testing.T) {
	upstream := newPluginUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><main>document</main>")
	})
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := uint32(closed.Addr().(*net.TCPAddr).Port)
	_ = closed.Close()
	store := &memoryImageOrigins{origins: []tenantdomain.ImageOrigin{{TenantID: httpTenantID, Origin: "https://media.example.com"}}}
	for name, port := range map[string]uint32{"page": upstream.port(t), "upstream down": closedPort} {
		auth, tenancy := ownerFakes()
		handler := NewHandler(Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Readiness: fakeReadiness{}, Auth: auth, Tenancy: tenancy,
			Plugins: &fakePluginHost{target: PluginTarget{Port: port, Token: "t"}}, ImageOrigins: tenantservice.NewImageOrigins(store),
			BaseURL: "http://app.localhost:8080", SessionTTL: time.Hour, AuthRequestTTL: 10 * time.Minute, AuthHandoffTTL: time.Minute,
			AuthRateLimitPerClient: 30, AuthRateLimitGlobal: 100, Development: true})
		policy := serve(handler, pluginRequest(http.MethodGet, "/plugins/example/", nil, false)).Header().Get("Content-Security-Policy")
		if !strings.Contains(policy, "img-src 'self' data: https://media.example.com;") || strings.Count(policy, "media.example.com") != 1 {
			t.Fatalf("%s policy = %q", name, policy)
		}
	}
}
