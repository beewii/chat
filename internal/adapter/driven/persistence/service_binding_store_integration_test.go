//go:build integration

package persistence

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	authdomain "github.com/beewii/chat/internal/core/auth/domain"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	"github.com/beewii/chat/internal/core/tenancy/domain"
)

func TestServiceBindingStore(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	provisioner := journalPool(t, f, "chat_provisioner")
	const tenantID = "90000000-0000-0000-0000-000000000071"
	const otherTenant = "90000000-0000-0000-0000-000000000072"
	for _, id := range []string{tenantID, otherTenant} {
		if _, err := NewTenancyStore(provisioner).EnsureTenant(ctx, journalActor, domain.Tenant{ID: id, Slug: "binding-" + id[len(id)-2:], Name: "Binding", Status: domain.StatusActive}, nil); err != nil {
			t.Fatal(err)
		}
	}
	store, public := NewServiceBindingStore(provisioner), NewServiceBindingStore(journalPool(t, f, "chat_app"))
	changes := NewChangeStore(provisioner)
	start, err := changes.CaptureChangePosition(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := public.Binding(ctx, tenantID, "xolo"); !errors.Is(err, chatdomain.ErrGatewayNotConfigured) {
		t.Fatalf("Binding() before provisioning error = %v", err)
	}
	if _, err := store.Read(ctx, tenantID, "xolo"); !errors.Is(err, chatdomain.ErrGatewayNotConfigured) {
		t.Fatalf("Read() before provisioning error = %v", err)
	}
	item := chatdomain.ServiceBinding{TenantID: tenantID, ServiceID: "xolo", Endpoint: "https://acme.xolo.example/api/v1", Audience: "xolo", Status: chatdomain.ServiceBindingActive}
	if _, err := store.Ensure(ctx, journalActor, item, &domain.WriteCondition{Any: true}); !errors.Is(err, domain.ErrPreconditionFailed) {
		t.Fatalf("conditional creation error = %v", err)
	}
	created, err := store.Ensure(ctx, journalActor, item, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := store.Ensure(ctx, journalActor, item, &domain.WriteCondition{UpdatedAtMicros: []int64{created.UpdatedAt.UnixMicro()}}); err != nil || !again.UpdatedAt.Equal(created.UpdatedAt) {
		t.Fatalf("no-op write = %+v, %v", again, err)
	}
	xolo := chatdomain.TenantGateway{Endpoint: item.Endpoint, Audience: item.Audience, Active: true}
	if gateway, err := public.Binding(ctx, tenantID, "xolo"); err != nil || gateway != xolo {
		t.Fatalf("Binding() = %+v, %v", gateway, err)
	}
	if _, err := public.Binding(ctx, otherTenant, "xolo"); !errors.Is(err, chatdomain.ErrGatewayNotConfigured) {
		t.Fatalf("another tenant sees the binding: %v", err)
	}
	// Another provider's binding sits beside it, and each resolves alone.
	search := chatdomain.ServiceBinding{TenantID: tenantID, ServiceID: "search", Endpoint: "https://acme.search.example", Audience: "search", Status: chatdomain.ServiceBindingActive}
	if _, err := store.Ensure(ctx, journalActor, search, nil); err != nil {
		t.Fatal(err)
	}
	searchBinding := chatdomain.TenantGateway{Endpoint: search.Endpoint, Audience: search.Audience, Active: true}
	bindings := func(wantXolo, wantSearch chatdomain.TenantGateway) {
		t.Helper()
		if gateway, err := public.Binding(ctx, tenantID, "xolo"); err != nil || gateway != wantXolo {
			t.Fatalf("Binding(xolo) = %+v, %v, want %+v", gateway, err, wantXolo)
		}
		if gateway, err := public.Binding(ctx, tenantID, "search"); err != nil || gateway != wantSearch {
			t.Fatalf("Binding(search) = %+v, %v, want %+v", gateway, err, wantSearch)
		}
	}
	bindings(xolo, searchBinding)
	if _, err := public.Binding(ctx, tenantID, "rag"); !errors.Is(err, chatdomain.ErrGatewayNotConfigured) {
		t.Fatalf("Binding() of an unbound service error = %v", err)
	}

	item.Status = chatdomain.ServiceBindingSuspended
	if _, err := store.Ensure(ctx, journalActor, item, &domain.WriteCondition{UpdatedAtMicros: []int64{1}}); !errors.Is(err, domain.ErrPreconditionFailed) {
		t.Fatalf("stale write error = %v", err)
	}
	suspended, err := store.Ensure(ctx, journalActor, item, nil)
	if err != nil || !suspended.UpdatedAt.After(created.UpdatedAt) {
		t.Fatalf("suspension = %+v, %v", suspended, err)
	}
	suspendedXolo := xolo
	suspendedXolo.Active = false
	bindings(suspendedXolo, searchBinding)
	if read, err := store.Read(ctx, tenantID, "xolo"); err != nil || read != suspended {
		t.Fatalf("Read() = %+v, %v, want %+v", read, err, suspended)
	}
	missing := item
	missing.TenantID = "90000000-0000-0000-0000-000000000079"
	if _, err := store.Ensure(ctx, journalActor, missing, nil); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing tenant error = %v", err)
	}
	if _, err := store.List(ctx, missing.TenantID, domain.ReadPage{Limit: 10}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing tenant list error = %v", err)
	}
	if items, err := store.List(ctx, tenantID, domain.ReadPage{Limit: 10}); err != nil || len(items) != 2 || items[0].ServiceID != "search" || items[1] != suspended {
		t.Fatalf("List() = %+v, %v", items, err)
	}
	if items, err := store.List(ctx, tenantID, domain.ReadPage{After: "xolo", Limit: 10}); err != nil || len(items) != 0 {
		t.Fatalf("List() after the last binding = %+v, %v", items, err)
	}
	if _, err := public.Ensure(ctx, journalActor, item, nil); err == nil {
		t.Fatal("the application role wrote a binding")
	}

	facts, err := changes.ReadChanges(ctx, start, 100)
	if err != nil {
		t.Fatal(err)
	}
	var published []string
	for _, fact := range facts.Items {
		if fact.ResourceType == "service_binding" {
			published = append(published, fact.Type+" "+fact.Key["service_id"]+" "+fact.Version)
		}
	}
	if len(published) != 3 || !strings.HasPrefix(published[0], "service_binding.updated.v1 xolo ") || !strings.HasPrefix(published[1], "service_binding.updated.v1 search ") ||
		!strings.HasSuffix(published[2], `W/"u-`+strconv.FormatInt(suspended.UpdatedAt.UnixMicro(), 10)+`"`) {
		t.Fatalf("published = %q", published)
	}

	// Suspending the other service leaves the gateway's binding as it is.
	item.Status, search.Status = chatdomain.ServiceBindingActive, chatdomain.ServiceBindingSuspended
	for _, binding := range []chatdomain.ServiceBinding{item, search} {
		if _, err := store.Ensure(ctx, journalActor, binding, nil); err != nil {
			t.Fatal(err)
		}
	}
	suspendedSearch := searchBinding
	suspendedSearch.Active = false
	bindings(xolo, suspendedSearch)

	// The tenant purge removes its bindings through the product hook.
	tx, err := f.owner.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.tenant_id',$1,true)`, tenantID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `SELECT purge_product_resources('tenant',$1,$1)`, tenantID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM tenant_service_bindings WHERE tenant_id=$1`, tenantID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("bindings left after the purge hook: %d %v", left, err)
	}
}

func TestSessionKeepsTheGatewayTokenUntilItExpires(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	sessions, handoffs := NewSessionStore(f.store.pool), NewHandoffStore(f.store.pool)
	now := time.Now()
	for _, tt := range []struct {
		name    string
		token   authdomain.GatewayToken
		session time.Duration
	}{
		{"with a gateway token", authdomain.GatewayToken{Raw: "raw-access-token", ExpiresAt: now.Add(10 * time.Minute)}, 10 * time.Minute},
		{"without a gateway token", authdomain.GatewayToken{}, time.Hour},
	} {
		t.Run(tt.name, func(t *testing.T) {
			code, session := []byte("code "+tt.name), []byte("session "+tt.name)
			if err := handoffs.Create(ctx, "", "app.example", f.actor.ID, "oidc", code, []byte("binding"), now.Add(time.Minute), now, tt.token); err != nil {
				t.Fatal(err)
			}
			if err := handoffs.Complete(ctx, authdomain.HandoffCompletion{Hostname: "app.example", CodeHash: code, BindingHash: []byte("binding"), TokenHash: session, Now: time.Now(), ExpiresAt: now.Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
			identity, err := sessions.IdentityByHostTokenHash(ctx, "app.example", "", session, time.Now())
			if err != nil || identity.GatewayToken != tt.token.Raw {
				t.Fatalf("identity = %+v, %v", identity, err)
			}
			if _, err := sessions.IdentityByHostTokenHash(ctx, "app.example", "", session, now.Add(tt.session-time.Second)); err != nil {
				t.Fatalf("session ended early: %v", err)
			}
			if _, err := sessions.IdentityByHostTokenHash(ctx, "app.example", "", session, now.Add(tt.session+time.Second)); !errors.Is(err, authdomain.ErrNotFound) {
				t.Fatalf("session outlived its end: %v", err)
			}
		})
	}
	if _, err := f.owner.ExecContext(ctx, `INSERT INTO sessions(principal_id,hostname,provider_id,token_hash,expires_at,gateway_token) VALUES ($1,'app.example','oidc','\x01',now()+interval '1 hour','token')`, f.actor.ID); err == nil {
		t.Fatal("a gateway token without its expiry was stored")
	}
}

// Migration 000022 refuses to discard a gateway on the way up and a binding
// on the way down, renames the session token columns and discards their
// tokens both ways.
func TestServiceBindingMigrationKeepsProvisionedRows(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	provisioner := journalPool(t, f, "chat_provisioner")
	const tenantID = "90000000-0000-0000-0000-000000000081"
	if _, err := NewTenancyStore(provisioner).EnsureTenant(ctx, journalActor, domain.Tenant{ID: tenantID, Slug: "rollback", Name: "Rollback", Status: domain.StatusActive}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := NewServiceBindingStore(provisioner).Ensure(ctx, journalActor, chatdomain.ServiceBinding{TenantID: tenantID, ServiceID: "xolo", Endpoint: "https://acme.xolo.example", Audience: "xolo", Status: chatdomain.ServiceBindingActive}, nil); err != nil {
		t.Fatal(err)
	}
	engine, _, err := newMigrationEngine(ctx, f.databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	force := func(version int) {
		t.Helper()
		// A refused migration leaves the version dirty, as an operator would find it.
		if err := engine.(interface{ Force(int) error }).Force(version); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrateTestTo(engine, 21); err == nil || !strings.Contains(err.Error(), "tenant service bindings exist") {
		t.Fatalf("rollback with a binding error = %v", err)
	}
	force(22)
	if _, err := f.owner.ExecContext(ctx, `ALTER TABLE tenant_service_bindings NO FORCE ROW LEVEL SECURITY; DELETE FROM tenant_service_bindings; ALTER TABLE tenant_service_bindings FORCE ROW LEVEL SECURITY`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.owner.ExecContext(ctx, `INSERT INTO sessions(principal_id,hostname,provider_id,token_hash,expires_at,gateway_token,gateway_token_expires_at) VALUES ($1,'app.example','oidc','\x02',now()+interval '1 hour','access-token',now()+interval '1 hour')`, f.actor.ID); err != nil {
		t.Fatal(err)
	}
	if err := migrateTestTo(engine, 21); err != nil {
		t.Fatalf("rollback without bindings: %v", err)
	}
	var tokens int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE id_token IS NOT NULL`).Scan(&tokens); err != nil || tokens != 0 {
		t.Fatalf("access tokens kept as ID tokens: %d %v", tokens, err)
	}

	gatewayTx, err := f.owner.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gatewayTx.ExecContext(ctx, `SELECT set_config('app.tenant_id',$1,true)`, tenantID); err != nil {
		t.Fatal(err)
	}
	if _, err := gatewayTx.ExecContext(ctx, `INSERT INTO tenant_gateways (tenant_id, gateway_id, base_url, tenant_host, auth) VALUES ($1,'xolo','https://xolo.example','acme.xolo.example','id_token')`, tenantID); err != nil {
		t.Fatal(err)
	}
	if err := gatewayTx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := migrateTestTo(engine, 22); err == nil || !strings.Contains(err.Error(), "tenant gateways exist") {
		t.Fatalf("migration with a gateway error = %v", err)
	}
	force(21)
	if _, err := f.owner.ExecContext(ctx, `ALTER TABLE tenant_gateways NO FORCE ROW LEVEL SECURITY; DELETE FROM tenant_gateways; ALTER TABLE tenant_gateways FORCE ROW LEVEL SECURITY; UPDATE sessions SET id_token='id-token', id_token_expires_at=now()+interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	if err := migrateTestTo(engine, 22); err != nil {
		t.Fatalf("migrate up without gateways: %v", err)
	}
	var columns int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name IN ('sessions','session_handoffs') AND column_name LIKE 'id_token%'`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("ID token columns left: %d %v", columns, err)
	}
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE gateway_token IS NOT NULL`).Scan(&tokens); err != nil || tokens != 0 {
		t.Fatalf("ID tokens kept as gateway tokens: %d %v", tokens, err)
	}
}

// A first write that commits while Ensure waits on it must not be published
// again when identical.
func TestConcurrentFirstServiceBindingWrites(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	provisioner := journalPool(t, f, "chat_provisioner")
	store, changes := NewServiceBindingStore(provisioner), NewChangeStore(provisioner)
	const tenantID = "90000000-0000-0000-0000-000000000092"
	first := chatdomain.ServiceBinding{TenantID: tenantID, ServiceID: "xolo", Endpoint: "https://acme.xolo.example/api/v1", Audience: "xolo", Status: chatdomain.ServiceBindingActive}
	if _, err := NewTenancyStore(provisioner).EnsureTenant(ctx, journalActor, domain.Tenant{ID: tenantID, Slug: "race-92", Name: "Race", Status: domain.StatusActive}, nil); err != nil {
		t.Fatal(err)
	}
	start, err := changes.CaptureChangePosition(ctx)
	if err != nil {
		t.Fatal(err)
	}
	winner, err := provisioner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer winner.Rollback(ctx)
	var created time.Time
	if _, err := winner.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, tenantID); err != nil {
		t.Fatal(err)
	}
	if err := winner.QueryRow(ctx, `INSERT INTO tenant_service_bindings (tenant_id, service_id, endpoint, audience) VALUES ($1,$2,$3,$4) RETURNING updated_at`,
		tenantID, first.ServiceID, first.Endpoint, first.Audience).Scan(&created); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := store.Ensure(ctx, journalActor, first, nil)
		result <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for waiting := false; !waiting; {
		if err := f.owner.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE 'INSERT INTO tenant_service_bindings%ON CONFLICT%')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("Ensure never waited on the first write")
		}
	}
	if err := winner.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatalf("Ensure() error = %v", err)
	}
	read, err := store.Read(ctx, tenantID, first.ServiceID)
	if err != nil || read.Endpoint != first.Endpoint || !read.UpdatedAt.Equal(created) {
		t.Fatalf("stored binding = %+v, %v", read, err)
	}
	facts, err := changes.ReadChanges(ctx, start, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, fact := range facts.Items {
		if fact.ResourceType == "service_binding" {
			t.Fatalf("published %+v for a write that changed nothing", fact)
		}
	}
}
