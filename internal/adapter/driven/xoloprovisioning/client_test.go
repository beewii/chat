package xoloprovisioning

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// ownerOf is a member of tenant.
func ownerOf(tenant string) domain.Owner {
	return domain.Owner{TenantID: tenant, OrganizationID: "organization", UserID: "member-1"}
}

const (
	tenantID = "11111111-1111-4111-8111-111111111111"
	orgID    = "22222222-2222-4222-8222-222222222222"
	business = "/v1/xolo/tenants/" + tenantID + "/organizations/" + orgID
)

// gateway serves one organization "acme" whose middleware pseudonymizes every
// model, its middlewares split over two pages.
type gateway struct {
	t        *testing.T
	mu       sync.Mutex
	requests []string
	fail     bool
	// incomplete answers the team settings without their items.
	incomplete bool
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, r.URL.Path)
	fail, incomplete := g.fail, g.incomplete
	g.mu.Unlock()
	if r.Method != http.MethodGet || r.Header.Get("X-Request-ID") == "" {
		g.t.Errorf("request %s %s with X-Request-ID %q, want a GET with one", r.Method, r.URL, r.Header.Get("X-Request-ID"))
	}
	if fail {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":"rate_limited","message":"quoted body"}}`))
		return
	}
	query := r.URL.Query()
	switch r.URL.Path {
	case "/v1/xolo/tenants":
		_, _ = w.Write([]byte(`{"items":[{"id":"` + tenantID + `","slug":"` + query.Get("slug") + `"}],"page":1,"limit":1,"total":1}`))
	case "/v1/xolo/tenants/" + tenantID + "/organizations":
		if query.Get("slug") != "acme" {
			_, _ = w.Write([]byte(`{"items":[],"page":1,"limit":1,"total":0}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"id":"` + orgID + `","slug":"acme"}],"page":1,"limit":1,"total":1}`))
	case "/v1/tenants/" + tenantID + "/organizations/" + orgID + "/teams":
		_, _ = w.Write([]byte(`{"items":[{"key":{"tenant_id":"` + tenantID + `","organization_id":"` + orgID + `","team_id":"team-1"},"representation":{"slug":"legal","name":"Legal","status":"active"},"etag":"W/\"1\""}],"next_cursor":null}`))
	case business + "/team-settings":
		if incomplete {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"key":{"tenant_id":"` + tenantID + `","organization_id":"` + orgID + `","resource_id":"team-1"},"representation":{"description":"","share_quota_equally":false,"model_grants":[],"middleware_ids":["mw-team"],"member_roles":[]},"etag":"W/\"2\""}],"next_cursor":null}`))
	case business + "/middlewares":
		if query.Get("limit") != "100" {
			g.t.Errorf("middlewares limit = %q, want 100", query.Get("limit"))
		}
		if query.Get("cursor") == "" {
			_, _ = w.Write([]byte(`{"items":[{"key":{"tenant_id":"` + tenantID + `","organization_id":"` + orgID + `","resource_id":"mw-1"},"representation":{"name":"compliance","description":"","enabled":true,"priority":0,"applies_to_all":true,"targets":[],"graph":{"nodes":[{"id":"gen","type":"generator","position":{"x":0,"y":0},"data":{}},{"id":"model","type":"model","position":{"x":0,"y":0},"data":{"passthrough":true}},{"id":"pseudo","type":"plugin","position":{"x":0,"y":0},"data":{"config":{"skip_types":["MISC"]},"pluginName":"pseudonymizer"}}],"edges":[{"id":"e1","source":"gen","source_port":"request","target":"pseudo","target_port":"request"},{"id":"e2","source":"pseudo","source_port":"request","target":"model","target_port":"request"}]}},"etag":"W/\"3\""}],"next_cursor":"page-2"}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"key":{"tenant_id":"` + tenantID + `","organization_id":"` + orgID + `","resource_id":"mw-team"},"representation":{"name":"team","description":"","enabled":true,"priority":0,"applies_to_all":true,"targets":[],"graph":{"nodes":[{"id":"gen","type":"generator","position":{"x":0,"y":0},"data":{}},{"id":"model","type":"model","position":{"x":0,"y":0},"data":{"passthrough":true}},{"id":"audit","type":"plugin","position":{"x":0,"y":0},"data":{"pluginName":"audit"}}],"edges":[{"id":"e1","source":"gen","source_port":"request","target":"audit","target_port":"request"},{"id":"e2","source":"audit","source_port":"request","target":"model","target_port":"request"}]}},"etag":"W/\"4\""}],"next_cursor":null}`))
	case business + "/llm-models":
		_, _ = w.Write([]byte(`{"items":[` +
			`{"key":{"tenant_id":"` + tenantID + `","organization_id":"` + orgID + `","resource_id":"llm-1"},"representation":{"provider_id":"p-1","proxy_name":"gpt","kind":"completion","enabled":true},"etag":"W/\"5\""},` +
			`{"key":{"tenant_id":"` + tenantID + `","organization_id":"` + orgID + `","resource_id":"llm-2"},"representation":{"provider_id":"p-1","proxy_name":"old","kind":"completion","enabled":false},"etag":"W/\"6\""}` +
			`],"next_cursor":null}`))
	case business + "/virtual-models":
		_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
	case "/v1/xolo/tenants/" + tenantID + "/members/member-1/personal-models":
		_, _ = w.Write([]byte(`{"items":[{"key":{"tenant_id":"` + tenantID + `","member_id":"member-1","resource_id":"pvm-1"},"representation":{"name":"mine","description":"","team_id":"","catalog_overrides":null,"graph":{"nodes":[` +
			`{"id":"gen","type":"generator","position":{"x":0,"y":0},"data":{}},` +
			`{"id":"model","type":"model","position":{"x":0,"y":0},"data":{"proxyName":"acme/gpt"}},` +
			`{"id":"pseudo","type":"plugin","position":{"x":0,"y":0},"data":{"config":{},"pluginName":"pseudonymizer"}}],` +
			`"edges":[{"id":"e1","source":"gen","source_port":"request","target":"pseudo","target_port":"request"},{"id":"e2","source":"pseudo","source_port":"request","target":"model","target_port":"request"}]}},"etag":"W/\"7\""}],"next_cursor":null}`))
	case "/v1/xolo/tenants/" + tenantID + "/members/member-2/personal-models":
		_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
	default:
		g.t.Errorf("unexpected request %s", r.URL)
		http.NotFound(w, r)
	}
}

func (g *gateway) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.requests)
}

func newClient(t *testing.T, tenantSlug string) (*Client, *gateway, *time.Time) {
	t.Helper()
	g := &gateway{t: t}
	server := httptest.NewServer(g)
	t.Cleanup(server.Close)
	now := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	client := New(server.URL+"/", server.Client(), time.Minute, tenantSlug)
	client.now = func() time.Time { return now }
	return client, g, &now
}

func TestModelProfileReadsTheOrganizationOnce(t *testing.T) {
	client, g, now := newClient(t, "")
	ctx := context.Background()

	profile, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt")
	if err != nil {
		t.Fatalf("ModelProfile() error = %v", err)
	}
	steps := profile.StepsOf(domain.PluginPseudonymizer)
	if len(steps) != 1 || steps[0].Source != "compliance" || steps[0].Origin != domain.OriginMiddleware || string(steps[0].Config) != `{"skip_types":["MISC"]}` {
		t.Fatalf("pseudonymizer steps = %+v", steps)
	}
	if len(profile.Steps) != 1 || !profile.Exact {
		t.Errorf("organization model profile = %+v, want the organization middleware alone, exactly", profile)
	}
	reads := g.count()
	if reads != 7 {
		t.Errorf("a snapshot sent %d requests, want 7 (organization, teams, team settings, two middleware pages, LLM models, virtual models)", reads)
	}

	team, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/legal/gpt")
	if err != nil || len(team.Steps) != 2 || team.Steps[1].Plugin != "audit" {
		t.Errorf("team model profile = %+v, %v, want the team middleware after the organization's", team, err)
	}
	if g.count() != reads {
		t.Errorf("a fresh snapshot was read again")
	}

	*now = now.Add(time.Minute)
	if profile, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); err != nil || len(profile.Steps) != 1 {
		t.Errorf("after the time to live: %+v, %v, want the previous snapshot at once", profile, err)
	}
	client.loads.Wait()
	if g.count() != 2*reads {
		t.Errorf("after the time to live: %d requests, want a new read", g.count())
	}
}

func TestModelProfileReadsTheConfiguredTenantOnce(t *testing.T) {
	client, g, now := newClient(t, "default")
	if _, err := client.ModelProfile(context.Background(), ownerOf("chat-tenant"), "acme/gpt"); err != nil {
		t.Fatalf("ModelProfile() error = %v", err)
	}
	*now = now.Add(time.Minute)
	if _, err := client.ModelProfile(context.Background(), ownerOf("another-chat-tenant"), "acme/gpt"); err != nil {
		t.Fatalf("ModelProfile() error = %v", err)
	}
	client.loads.Wait()
	tenantReads := 0
	for _, path := range g.requests {
		if path == "/v1/xolo/tenants" {
			tenantReads++
		}
	}
	if tenantReads != 1 {
		t.Errorf("tenant read %d times, want once", tenantReads)
	}
}

func TestModelProfileKeepsTheLastSnapshotWhenAReadFails(t *testing.T) {
	client, g, now := newClient(t, "")
	ctx := context.Background()
	if _, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); err != nil {
		t.Fatalf("ModelProfile() error = %v", err)
	}
	g.mu.Lock()
	g.fail = true
	g.mu.Unlock()
	*now = now.Add(time.Minute)
	if profile, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); err != nil || len(profile.Steps) != 1 {
		t.Fatalf("stale profile = %+v, %v, want the last snapshot", profile, err)
	}
	client.loads.Wait()
	reads := g.count()
	if _, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); err != nil || g.count() != reads {
		t.Errorf("a failed read was retried at once: %d requests after %d, error %v", g.count(), reads, err)
	}
}

func TestModelProfileFailures(t *testing.T) {
	client, g, now := newClient(t, "")
	ctx := context.Background()

	if _, err := client.ModelProfile(ctx, ownerOf(tenantID), "other/gpt"); !errors.Is(err, domain.ErrProfileUnavailable) {
		t.Errorf("unknown organization error = %v, want ErrProfileUnavailable", err)
	}

	g.mu.Lock()
	g.fail = true
	g.mu.Unlock()
	_, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt")
	if !errors.Is(err, domain.ErrProfileUnavailable) || !strings.Contains(err.Error(), "status 429: rate_limited") || strings.Contains(err.Error(), "quoted") {
		t.Errorf("refused read error = %v, want ErrProfileUnavailable with the status and code only", err)
	}
	reads := g.count()
	g.mu.Lock()
	g.fail = false
	g.mu.Unlock()
	if _, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); !errors.Is(err, domain.ErrProfileUnavailable) || g.count() != reads {
		t.Errorf("a failure was not kept until its retry: error %v", err)
	}
	*now = now.Add(retryDelay)
	if _, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); err != nil {
		t.Errorf("retry error = %v", err)
	}
}

func TestModelProfileOutsideAnOrganizationReadsNothing(t *testing.T) {
	client, g, _ := newClient(t, "")
	for _, model := range []string{"gpt", "/gpt", "acme/"} {
		profile, err := client.ModelProfile(context.Background(), ownerOf(tenantID), model)
		if err != nil || profile.Exact || len(profile.Steps) != 0 {
			t.Errorf("ModelProfile(%q) = %+v, %v, want an empty profile that is not exact", model, profile, err)
		}
	}
	if g.count() != 0 {
		t.Errorf("%d requests, want none", g.count())
	}
}

func TestModelProfileRefusesAnOversizedPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/organizations") {
			_, _ = w.Write([]byte(`{"items":[{"id":"` + orgID + `"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[],"next_cursor":null,"padding":"` + strings.Repeat("x", maxPage) + `"}`))
	}))
	defer server.Close()
	_, err := New(server.URL, server.Client(), time.Minute, "").ModelProfile(context.Background(), ownerOf(tenantID), "acme/gpt")
	if !errors.Is(err, domain.ErrProfileUnavailable) || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("oversized page error = %v", err)
	}
}

func TestModelProfileSharesOneRead(t *testing.T) {
	client, g, _ := newClient(t, "")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := client.ModelProfile(context.Background(), ownerOf(tenantID), "acme/gpt"); err != nil {
				t.Errorf("ModelProfile() error = %v", err)
			}
		})
	}
	wg.Wait()
	if g.count() != 7 {
		t.Errorf("concurrent profiles sent %d requests, want one read of 7", g.count())
	}
}

func TestModelProfileStopsWaitingWithItsCaller(t *testing.T) {
	g := &gateway{t: t}
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		g.ServeHTTP(w, r)
	}))
	client := New(server.URL, server.Client(), time.Minute, "")
	t.Cleanup(func() {
		server.Close()
		client.loads.Wait()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); !errors.Is(err, domain.ErrProfileUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled read error = %v, want ErrProfileUnavailable past the caller's deadline", err)
	}
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := client.ModelProfile(canceled, ownerOf(tenantID), "acme/gpt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("callers waited %v for a stalled read", elapsed)
	}

	// The read goes on without its callers and serves the next one.
	close(release)
	client.loads.Wait()
	reads := g.count()
	if profile, err := client.ModelProfile(context.Background(), ownerOf(tenantID), "acme/gpt"); err != nil || len(profile.Steps) != 1 || g.count() != reads {
		t.Errorf("after the detached read: %+v, %v, %d requests after %d, want its snapshot without a new read", profile, err, g.count(), reads)
	}
}

func TestModelProfileStopsClaimingAfterTwiceTheTimeToLive(t *testing.T) {
	client, g, now := newClient(t, "")
	ctx := context.Background()
	if profile, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); err != nil || !profile.Exact {
		t.Fatalf("first profile = %+v, %v, want an exact one", profile, err)
	}
	g.mu.Lock()
	g.fail = true
	g.mu.Unlock()

	*now = now.Add(2 * time.Minute)
	if profile, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); err != nil || !profile.Exact {
		t.Errorf("profile at twice the time to live = %+v, %v, want the snapshot, exact", profile, err)
	}
	client.loads.Wait()
	*now = now.Add(time.Second)
	profile, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt")
	if err != nil || profile.Exact || len(profile.StepsOf(domain.PluginPseudonymizer)) != 1 {
		t.Errorf("profile past twice the time to live after failed reads = %+v, %v, want its steps, not exact", profile, err)
	}

	g.mu.Lock()
	g.fail = false
	g.mu.Unlock()
	*now = now.Add(retryDelay)
	if profile, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); err != nil || profile.Exact {
		t.Errorf("profile while it is read again = %+v, %v, want the old snapshot, not exact", profile, err)
	}
	client.loads.Wait()
	if profile, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt"); err != nil || !profile.Exact {
		t.Errorf("profile after a successful read = %+v, %v, want an exact one", profile, err)
	}
}

func TestModelProfileRefusesAnOrganizationWhenTheCacheIsFullOfReads(t *testing.T) {
	client, g, _ := newClient(t, "")
	for i := range maxEntries {
		client.entries[entryKey{tenant: tenantID, organization: fmt.Sprint("org-", i)}] = &entry{loading: make(chan struct{})}
	}
	if _, err := client.ModelProfile(context.Background(), ownerOf(tenantID), "acme/gpt"); !errors.Is(err, errCacheFull) || len(client.entries) != maxEntries || g.count() != 0 {
		t.Fatalf("full cache: error %v, %d entries, %d requests, want a refusal without a read", err, len(client.entries), g.count())
	}
	client.entries[entryKey{tenant: tenantID, organization: "org-0"}].loading = nil
	if _, err := client.ModelProfile(context.Background(), ownerOf(tenantID), "acme/gpt"); err != nil {
		t.Fatalf("ModelProfile() once an entry is free: %v", err)
	}
	if len(client.entries) > maxEntries {
		t.Errorf("%d entries, want at most %d", len(client.entries), maxEntries)
	}
}

func TestModelProfileNamesTheMalformedCollection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/organizations") {
			_, _ = w.Write([]byte(`{"items":[{"id":"` + orgID + `"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"key":{},"representation":{}}],"next_cursor":null}`))
	}))
	defer server.Close()
	_, err := New(server.URL, server.Client(), time.Minute, "").ModelProfile(context.Background(), ownerOf(tenantID), "acme/gpt")
	if !errors.Is(err, domain.ErrProfileUnavailable) || !strings.Contains(err.Error(), "read teams: ") || strings.Contains(err.Error(), orgID) {
		t.Errorf("malformed teams error = %v, want ErrProfileUnavailable naming the collection without identifiers", err)
	}
}

// serveCollections answers the organization lookup, then every collection
// with collection.
func serveCollections(t *testing.T, collection func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/organizations") {
			_, _ = w.Write([]byte(`{"items":[{"id":"` + orgID + `"}]}`))
			return
		}
		collection(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestModelProfileRefusesEndlessOrBrokenPages(t *testing.T) {
	var pages sync.Map
	endless := serveCollections(t, func(w http.ResponseWriter, r *http.Request) {
		count, _ := pages.LoadOrStore(r.URL.Path, new(int))
		*count.(*int)++
		_, _ = w.Write([]byte(`{"items":[],"next_cursor":"more"}`))
	})
	_, err := New(endless.URL, endless.Client(), time.Minute, "").ModelProfile(context.Background(), ownerOf(tenantID), "acme/gpt")
	if !errors.Is(err, domain.ErrProfileUnavailable) || !strings.Contains(err.Error(), fmt.Sprintf("more than %d pages", maxPages)) {
		t.Errorf("endless collection error = %v, want the page bound", err)
	}
	pages.Range(func(path, count any) bool {
		if *count.(*int) > maxPages {
			t.Errorf("%s read %d pages, want at most %d", path, *count.(*int), maxPages)
		}
		return true
	})

	empty := serveCollections(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"items":[],"next_cursor":""}`))
	})
	if _, err := New(empty.URL, empty.Client(), time.Minute, "").ModelProfile(context.Background(), ownerOf(tenantID), "acme/gpt"); !errors.Is(err, errMalformed) {
		t.Errorf("empty cursor error = %v, want a malformed configuration", err)
	}
}

func TestModelProfileOfAnUnprovisionedTenant(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/xolo/tenants" {
			t.Errorf("unexpected request %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"items":[],"page":1,"limit":1,"total":0}`))
	}))
	defer server.Close()
	client := New(server.URL, server.Client(), time.Minute, "missing")
	if _, err := client.ModelProfile(context.Background(), ownerOf("chat-tenant"), "acme/gpt"); !errors.Is(err, domain.ErrProfileUnavailable) || !strings.Contains(err.Error(), "tenant not provisioned") {
		t.Errorf("unprovisioned tenant error = %v", err)
	}
	if client.tenantID != "" {
		t.Errorf("tenant ID %q kept from a failed lookup", client.tenantID)
	}
}

func TestModelProfileRefusesIncompleteCollections(t *testing.T) {
	// A missing key would read as an empty value: team settings without
	// their middlewares would run a team's middleware for the organization.
	for name, body := range map[string]string{
		"no items":            `{"next_cursor":null}`,
		"null items":          `{"items":null,"next_cursor":null}`,
		"no middleware IDs":   `{"items":[{"key":{"team_id":"team-1"},"representation":{"description":""}}],"next_cursor":null}`,
		"null middleware IDs": `{"items":[{"key":{"team_id":"team-1"},"representation":{"middleware_ids":null}}],"next_cursor":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := serveCollections(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/team-settings") {
					_, _ = w.Write([]byte(body))
					return
				}
				_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
			})
			_, err := New(server.URL, server.Client(), time.Minute, "").ModelProfile(context.Background(), ownerOf(tenantID), "acme/gpt")
			if !errors.Is(err, errMalformed) || !strings.Contains(err.Error(), "read team-settings: ") {
				t.Errorf("error = %v, want malformed team settings", err)
			}
		})
	}
	for name, representation := range map[string]string{
		"middleware without graph":       `{"name":"m","description":"","enabled":true,"priority":0,"applies_to_all":true,"targets":[]}`,
		"middleware without targets":     `{"name":"m","description":"","enabled":true,"priority":0,"applies_to_all":true,"graph":{"nodes":[],"edges":[]}}`,
		"middleware with a null enable":  `{"name":"m","description":"","enabled":null,"priority":0,"applies_to_all":true,"targets":[],"graph":{"nodes":[],"edges":[]}}`,
		"middleware graph without nodes": `{"name":"m","description":"","enabled":true,"priority":0,"applies_to_all":true,"targets":[],"graph":{"edges":[]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := serveCollections(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/middlewares") {
					_, _ = w.Write([]byte(`{"items":[{"key":{"resource_id":"mw-1"},"representation":` + representation + `}],"next_cursor":null}`))
					return
				}
				_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
			})
			_, err := New(server.URL, server.Client(), time.Minute, "").ModelProfile(context.Background(), ownerOf(tenantID), "acme/gpt")
			if !errors.Is(err, errMalformed) || !strings.Contains(err.Error(), "read middlewares: ") {
				t.Errorf("error = %v, want a malformed middleware", err)
			}
		})
	}
}

func TestModelProfileKeepsTheLastSnapshotOverAnIncompleteRead(t *testing.T) {
	client, g, now := newClient(t, "")
	ctx := context.Background()
	if _, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/legal/gpt"); err != nil {
		t.Fatalf("ModelProfile() error = %v", err)
	}
	g.mu.Lock()
	g.incomplete = true
	g.mu.Unlock()
	*now = now.Add(time.Minute)
	_, _ = client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt")
	client.loads.Wait()
	// The team middleware stays the team's: the incomplete read replaced
	// nothing.
	profile, err := client.ModelProfile(ctx, ownerOf(tenantID), "acme/gpt")
	if err != nil || len(profile.Steps) != 1 || profile.Steps[0].Source != "compliance" || !profile.Exact {
		t.Errorf("organization profile after an incomplete read = %+v, %v, want the organization middleware alone, exactly", profile, err)
	}
}

func TestModelProfileLooksTheConfiguredTenantUpOnceForConcurrentReads(t *testing.T) {
	client, g, _ := newClient(t, "default")
	var wg sync.WaitGroup
	for _, org := range []string{"acme", "beta", "gamma"} {
		wg.Go(func() { _, _ = client.ModelProfile(context.Background(), ownerOf("chat-tenant"), org+"/gpt") })
	}
	wg.Wait()
	client.loads.Wait()
	g.mu.Lock()
	defer g.mu.Unlock()
	if lookups := slices.Index(g.requests, "/v1/xolo/tenants"); lookups < 0 || slices.Contains(g.requests[lookups+1:], "/v1/xolo/tenants") {
		t.Errorf("requests %v, want one tenant lookup", g.requests)
	}
}

func TestModelProfileKeepsTheChatTenantsApart(t *testing.T) {
	// In delegated mode each chat tenant reads its own gateway tenant: one
	// tenant's snapshot never serves another.
	var mu sync.Mutex
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		if tenant, found := strings.CutPrefix(r.URL.Path, "/v1/xolo/tenants/"); found && strings.HasSuffix(tenant, "/organizations") {
			_, _ = w.Write([]byte(`{"items":[{"id":"org-of-` + strings.TrimSuffix(tenant, "/organizations") + `"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
	}))
	defer server.Close()
	client := New(server.URL, server.Client(), time.Minute, "")
	for _, tenant := range []string{"tenant-a", "tenant-b", "tenant-a"} {
		if _, err := client.ModelProfile(context.Background(), ownerOf(tenant), "acme/gpt"); err != nil {
			t.Fatalf("ModelProfile(%s) error = %v", tenant, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, tenant := range []string{"tenant-a", "tenant-b"} {
		want := []string{
			"/v1/xolo/tenants/" + tenant + "/organizations",
			"/v1/tenants/" + tenant + "/organizations/org-of-" + tenant + "/teams",
			"/v1/xolo/tenants/" + tenant + "/organizations/org-of-" + tenant + "/middlewares",
		}
		for _, path := range want {
			if count := len(slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return p != path })); count != 1 {
				t.Errorf("%s read %d times, want once", path, count)
			}
		}
	}
}

func TestModelProfileOfAPersonalModel(t *testing.T) {
	client, g, _ := newClient(t, "")
	ctx := context.Background()
	member := ownerOf(tenantID)

	profile, err := client.ModelProfile(ctx, member, "~/mine")
	if err != nil || !profile.Exact || len(profile.Steps) != 1 || profile.Steps[0].Origin != domain.OriginPersonalModel || profile.Steps[0].Source != "mine" {
		t.Fatalf("personal profile = %+v, %v, want its pseudonymizer, exactly", profile, err)
	}

	// Another member never gets the first member's personal models.
	other := member
	other.UserID = "member-2"
	if profile, err := client.ModelProfile(ctx, other, "~/mine"); err != nil || profile.Exact || len(profile.Steps) != 0 {
		t.Errorf("another member's profile of ~/mine = %+v, %v, want none of the first member's", profile, err)
	}
	g.mu.Lock()
	personalReads := 0
	for _, path := range g.requests {
		if strings.HasSuffix(path, "/personal-models") {
			personalReads++
		}
	}
	g.mu.Unlock()
	if personalReads != 2 {
		t.Errorf("personal models read %d times, want once per member", personalReads)
	}
}

func TestModelProfileOfAPersonalModelWithTheApplicationsToken(t *testing.T) {
	// With the application's token, the personal models are its owner's,
	// whom the chat does not know.
	client, g, _ := newClient(t, "default")
	if profile, err := client.ModelProfile(context.Background(), ownerOf("chat-tenant"), "~/mine"); err != nil || profile.Exact || len(profile.Steps) != 0 || g.count() != 0 {
		t.Errorf("profile = %+v, %v, %d requests, want an inexact profile without a read", profile, err, g.count())
	}
}
