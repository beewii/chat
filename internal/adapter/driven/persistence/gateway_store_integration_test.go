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

func TestTenantGatewayStore(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	provisioner := journalPool(t, f, "chat_provisioner")
	const tenantID = "90000000-0000-0000-0000-000000000071"
	const otherTenant = "90000000-0000-0000-0000-000000000072"
	for _, id := range []string{tenantID, otherTenant} {
		if _, err := NewTenancyStore(provisioner).EnsureTenant(ctx, journalActor, domain.Tenant{ID: id, Slug: "gateway-" + id[len(id)-2:], Name: "Gateway", Status: domain.StatusActive}, nil); err != nil {
			t.Fatal(err)
		}
	}
	store, public := NewGatewayStore(provisioner), NewGatewayStore(journalPool(t, f, "chat_app"))
	changes := NewChangeStore(provisioner)
	start, err := changes.CaptureChangePosition(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := public.TenantGateway(ctx, tenantID); !errors.Is(err, chatdomain.ErrGatewayNotConfigured) {
		t.Fatalf("TenantGateway() before provisioning error = %v", err)
	}
	if _, err := store.Read(ctx, tenantID, "xolo"); !errors.Is(err, chatdomain.ErrGatewayNotConfigured) {
		t.Fatalf("Read() before provisioning error = %v", err)
	}
	item := chatdomain.GatewayConfiguration{TenantID: tenantID, GatewayID: "xolo", BaseURL: "https://xolo.example/api/v1", TenantHost: "acme.xolo.example", Auth: chatdomain.GatewayAuthIDToken, Status: chatdomain.GatewayActive}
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
	if gateway, err := public.TenantGateway(ctx, tenantID); err != nil || gateway != (chatdomain.TenantGateway{BaseURL: item.BaseURL, Host: item.TenantHost, Active: true}) {
		t.Fatalf("TenantGateway() = %+v, %v", gateway, err)
	}
	if _, err := public.TenantGateway(ctx, otherTenant); !errors.Is(err, chatdomain.ErrGatewayNotConfigured) {
		t.Fatalf("another tenant sees the gateway: %v", err)
	}

	item.Status = chatdomain.GatewaySuspended
	if _, err := store.Ensure(ctx, journalActor, item, &domain.WriteCondition{UpdatedAtMicros: []int64{1}}); !errors.Is(err, domain.ErrPreconditionFailed) {
		t.Fatalf("stale write error = %v", err)
	}
	suspended, err := store.Ensure(ctx, journalActor, item, nil)
	if err != nil || !suspended.UpdatedAt.After(created.UpdatedAt) {
		t.Fatalf("suspension = %+v, %v", suspended, err)
	}
	if gateway, err := public.TenantGateway(ctx, tenantID); err != nil || gateway.Active {
		t.Fatalf("suspended TenantGateway() = %+v, %v", gateway, err)
	}
	if read, err := store.Read(ctx, tenantID, "xolo"); err != nil || read != suspended {
		t.Fatalf("Read() = %+v, %v, want %+v", read, err, suspended)
	}
	other := item
	other.GatewayID = "other"
	if _, err := store.Ensure(ctx, journalActor, other, nil); !errors.Is(err, chatdomain.ErrGatewayConflict) {
		t.Fatalf("second gateway error = %v", err)
	}
	missing := item
	missing.TenantID = "90000000-0000-0000-0000-000000000079"
	if _, err := store.Ensure(ctx, journalActor, missing, nil); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing tenant error = %v", err)
	}
	if _, err := store.List(ctx, missing.TenantID, domain.ReadPage{Limit: 10}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing tenant list error = %v", err)
	}
	if items, err := store.List(ctx, tenantID, domain.ReadPage{Limit: 10}); err != nil || len(items) != 1 || items[0] != suspended {
		t.Fatalf("List() = %+v, %v", items, err)
	}
	if items, err := store.List(ctx, tenantID, domain.ReadPage{After: "xolo", Limit: 10}); err != nil || len(items) != 0 {
		t.Fatalf("List() after the last gateway = %+v, %v", items, err)
	}
	if _, err := NewGatewayStore(journalPool(t, f, "chat_app")).Ensure(ctx, journalActor, item, nil); err == nil {
		t.Fatal("the application role wrote a gateway")
	}

	facts, err := changes.ReadChanges(ctx, start, 100)
	if err != nil {
		t.Fatal(err)
	}
	var published []string
	for _, fact := range facts.Items {
		if fact.ResourceType == "gateway" {
			published = append(published, fact.Type+" "+fact.Key["gateway_id"]+" "+fact.Version)
		}
	}
	if len(published) != 2 || !strings.HasPrefix(published[0], "gateway.updated.v1 xolo ") || !strings.HasSuffix(published[1], `W/"u-`+strconv.FormatInt(suspended.UpdatedAt.UnixMicro(), 10)+`"`) {
		t.Fatalf("published = %q", published)
	}

	// The tenant purge removes its gateway through the product hook.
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
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM tenant_gateways WHERE tenant_id=$1`, tenantID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("gateways left after the purge hook: %d %v", left, err)
	}
}

func TestSessionKeepsTheIDTokenUntilItExpires(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	sessions, handoffs := NewSessionStore(f.store.pool), NewHandoffStore(f.store.pool)
	now := time.Now()
	for _, tt := range []struct {
		name    string
		token   authdomain.IDToken
		session time.Duration
	}{
		{"with an ID token", authdomain.IDToken{Raw: "raw-id-token", ExpiresAt: now.Add(10 * time.Minute)}, 10 * time.Minute},
		{"without an ID token", authdomain.IDToken{}, time.Hour},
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
	if _, err := f.owner.ExecContext(ctx, `INSERT INTO sessions(principal_id,hostname,provider_id,token_hash,expires_at,id_token) VALUES ($1,'app.example','oidc','\x01',now()+interval '1 hour','token')`, f.actor.ID); err == nil {
		t.Fatal("an ID token without its expiry was stored")
	}
}

func TestTenantGatewayMigrationRollsBackOnlyWithoutGateways(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	provisioner := journalPool(t, f, "chat_provisioner")
	const tenantID = "90000000-0000-0000-0000-000000000081"
	if _, err := NewTenancyStore(provisioner).EnsureTenant(ctx, journalActor, domain.Tenant{ID: tenantID, Slug: "rollback", Name: "Rollback", Status: domain.StatusActive}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := NewGatewayStore(provisioner).Ensure(ctx, journalActor, chatdomain.GatewayConfiguration{TenantID: tenantID, GatewayID: "xolo", BaseURL: "https://xolo.example", TenantHost: "acme.xolo.example", Auth: chatdomain.GatewayAuthIDToken, Status: chatdomain.GatewayActive}, nil); err != nil {
		t.Fatal(err)
	}
	engine, _, err := newMigrationEngine(ctx, f.databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if err := migrateTestTo(engine, 20); err == nil || !strings.Contains(err.Error(), "tenant gateways exist") {
		t.Fatalf("rollback with a gateway error = %v", err)
	}
	// The refused rollback leaves the version dirty, as an operator would find it.
	if err := engine.(interface{ Force(int) error }).Force(21); err != nil {
		t.Fatal(err)
	}
	if _, err := f.owner.ExecContext(ctx, `ALTER TABLE tenant_gateways NO FORCE ROW LEVEL SECURITY; DELETE FROM tenant_gateways; ALTER TABLE tenant_gateways FORCE ROW LEVEL SECURITY`); err != nil {
		t.Fatal(err)
	}
	if err := migrateTestTo(engine, 20); err != nil {
		t.Fatalf("rollback without gateways: %v", err)
	}
	var columns int
	if err := f.owner.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name IN ('sessions','session_handoffs') AND column_name LIKE 'id_token%'`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("ID token columns left: %d %v", columns, err)
	}
	if err := migrateTestTo(engine, 21); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}

// A first write that commits while Ensure waits on it must neither be
// overwritten by another gateway ID nor published again when identical.
func TestConcurrentFirstGatewayWrites(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	provisioner := journalPool(t, f, "chat_provisioner")
	store, changes := NewGatewayStore(provisioner), NewChangeStore(provisioner)
	first := chatdomain.GatewayConfiguration{GatewayID: "xolo", BaseURL: "https://first.example/api/v1", TenantHost: "acme.first.example", Auth: chatdomain.GatewayAuthIDToken, Status: chatdomain.GatewayActive}
	for name, tt := range map[string]struct {
		tenantID string
		second   chatdomain.GatewayConfiguration
		want     error
	}{
		"another gateway ID": {"90000000-0000-0000-0000-000000000091", chatdomain.GatewayConfiguration{GatewayID: "other", BaseURL: "https://second.example/api/v1", TenantHost: "acme.second.example", Auth: chatdomain.GatewayAuthIDToken, Status: chatdomain.GatewayActive}, chatdomain.ErrGatewayConflict},
		"the same gateway":   {"90000000-0000-0000-0000-000000000092", first, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewTenancyStore(provisioner).EnsureTenant(ctx, journalActor, domain.Tenant{ID: tt.tenantID, Slug: "race-" + tt.tenantID[len(tt.tenantID)-2:], Name: "Race", Status: domain.StatusActive}, nil); err != nil {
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
			if _, err := winner.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, tt.tenantID); err != nil {
				t.Fatal(err)
			}
			if err := winner.QueryRow(ctx, `INSERT INTO tenant_gateways (tenant_id, gateway_id, base_url, tenant_host, auth) VALUES ($1,$2,$3,$4,$5) RETURNING updated_at`,
				tt.tenantID, first.GatewayID, first.BaseURL, first.TenantHost, first.Auth).Scan(&created); err != nil {
				t.Fatal(err)
			}
			second := tt.second
			second.TenantID = tt.tenantID
			result := make(chan error, 1)
			go func() {
				_, err := store.Ensure(ctx, journalActor, second, nil)
				result <- err
			}()
			deadline := time.Now().Add(5 * time.Second)
			for waiting := false; !waiting; {
				if err := f.owner.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE 'INSERT INTO tenant_gateways%ON CONFLICT%')`).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if time.Now().After(deadline) {
					t.Fatal("Ensure never waited on the first write")
				}
			}
			if err := winner.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-result; !errors.Is(err, tt.want) {
				t.Fatalf("Ensure() error = %v, want %v", err, tt.want)
			}
			read, err := store.Read(ctx, tt.tenantID, first.GatewayID)
			if err != nil || read.BaseURL != first.BaseURL || read.TenantHost != first.TenantHost || !read.UpdatedAt.Equal(created) {
				t.Fatalf("stored gateway = %+v, %v", read, err)
			}
			facts, err := changes.ReadChanges(ctx, start, 100)
			if err != nil {
				t.Fatal(err)
			}
			for _, fact := range facts.Items {
				if fact.ResourceType == "gateway" {
					t.Fatalf("published %+v for a write that changed nothing", fact)
				}
			}
		})
	}
}
