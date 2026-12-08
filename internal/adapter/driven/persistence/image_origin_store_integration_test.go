//go:build integration

package persistence

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/beewii/chat/internal/adapter/driven/persistence/migrations"
	auth "github.com/beewii/chat/internal/core/auth/domain"
	"github.com/beewii/chat/internal/core/tenancy/domain"
	"github.com/beewii/chat/internal/core/tenancy/service"
)

func TestImageOriginStoreIsolationBoundAndLifecycle(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	provision := journalPool(t, f, "chat_provisioner")
	app := journalPool(t, f, "chat_app")
	owner := journalPool(t, f, "chat")
	worker := journalPool(t, f, "chat_webhook")
	const (
		tenantA = "93000000-0000-0000-0000-00000000000a"
		tenantB = "93000000-0000-0000-0000-00000000000b"
		unknown = "93000000-0000-0000-0000-00000000000c"
		keeper  = "93000000-0000-0000-0000-0000000000a1"
		leaver  = "93000000-0000-0000-0000-0000000000a2"
		ownerB  = "93000000-0000-0000-0000-0000000000b1"
	)
	tenancy := NewTenancyStore(provision)
	users := NewUserStore(provision)
	for _, id := range []string{tenantA, tenantB} {
		if _, err := tenancy.EnsureTenant(ctx, journalActor, domain.Tenant{ID: id, Slug: "images-" + id[len(id)-1:], Name: "Images", Status: domain.StatusActive}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, account := range []struct{ tenant, id, role string }{{tenantA, keeper, "owner"}, {tenantA, leaver, "member"}, {tenantB, ownerB, "owner"}} {
		if _, err := users.EnsureUser(ctx, auth.ProvisioningActor(journalActor), auth.AccountProvisioning{TenantID: account.tenant, UserID: account.id, Email: account.id[len(account.id)-2:] + "@images.test", TenantRole: account.role, Status: auth.AccountActive}, nil); err != nil {
			t.Fatal(err)
		}
	}
	store := NewImageOriginStore(app)
	var _ service.ImageOriginStore = store
	actorA := domain.Actor{TenantID: tenantA, UserID: leaver, RequestID: strings.Repeat("a", 32)}
	actorB := domain.Actor{TenantID: tenantB, UserID: ownerB, RequestID: strings.Repeat("b", 32)}

	// An addition records its author, and a repeated one is a no-op.
	first, added, err := store.AddImageOrigin(ctx, actorA, "https://media.example.com")
	if err != nil || !added || first.CreatedBy != leaver || first.CreatedAt.IsZero() {
		t.Fatalf("add = %+v, %v, %v", first, added, err)
	}
	again, added, err := store.AddImageOrigin(ctx, domain.Actor{TenantID: tenantA, UserID: keeper}, "https://media.example.com")
	if err != nil || added || again.CreatedBy != leaver || !again.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("repeated add = %+v, %v, %v", again, added, err)
	}
	if _, _, err := store.AddImageOrigin(ctx, actorB, "https://other.example.com"); err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListImageOrigins(ctx, tenantA)
	if err != nil || len(listed) != 1 || listed[0].Origin != "https://media.example.com" {
		t.Fatalf("tenant A lists %+v, %v", listed, err)
	}

	// Row-level security: a tenant context sees its own rows only, and the
	// application cannot write into another tenant.
	var visible int
	if err := withTenantReadOnly(ctx, app, tenantB, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM image_origins`).Scan(&visible)
	}); err != nil || visible != 1 {
		t.Fatalf("tenant B sees %d rows, want its own 1: %v", visible, err)
	}
	if err := withTenant(ctx, app, tenantB, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO image_origins (tenant_id, origin) VALUES ($1, 'https://forged.example.com')`, tenantA)
		return err
	}); err == nil {
		t.Fatal("tenant B wrote an origin of tenant A")
	}

	// The schema refuses anything but a bare HTTPS origin, even from the owner.
	for _, origin := range []string{"http://media.example.com", "https://media.example.com/x", "https://Media.example.com", "https://localhost", "https://127.1", "https://0x7f.0.0.1", "https://a.example.com; script-src *"} {
		if _, err := owner.Exec(ctx, `INSERT INTO image_origins (tenant_id, origin) VALUES ($1, $2)`, tenantA, origin); !pgCode(err, "23514") {
			t.Fatalf("schema accepted %q: %v", origin, err)
		}
	}

	// The bound counts the stored origins of the tenant.
	for index := 1; index < domain.MaxImageOrigins; index++ {
		if _, _, err := store.AddImageOrigin(ctx, actorA, fmt.Sprintf("https://m%d.example.com", index)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := store.AddImageOrigin(ctx, actorA, "https://one-more.example.com"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("add past the bound: %v", err)
	}
	if _, _, err := store.AddImageOrigin(ctx, actorA, "https://media.example.com"); err != nil {
		t.Fatalf("repeated add at the bound: %v", err)
	}
	if removed, err := store.RemoveImageOrigin(ctx, actorA, "https://m1.example.com"); err != nil || !removed {
		t.Fatalf("remove = %v, %v", removed, err)
	}
	if removed, err := store.RemoveImageOrigin(ctx, actorA, "https://missing.example.com"); err != nil || removed {
		t.Fatalf("removing a missing origin = %v, %v", removed, err)
	}
	if listed, err = store.ListImageOrigins(ctx, tenantA); err != nil || len(listed) != domain.MaxImageOrigins-1 {
		t.Fatalf("tenant A lists %d origins, %v", len(listed), err)
	}

	// An unknown tenant is not found.
	if _, _, err := store.AddImageOrigin(ctx, domain.Actor{TenantID: unknown, UserID: leaver}, "https://media.example.com"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown tenant add: %v", err)
	}

	// A purged member leaves the origins they added, without their identifier.
	life := NewLifecycleStore(provision)
	deletion, err := life.ScheduleDeletion(ctx, journalActor, "member", tenantA, leaver, nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := life.ConfirmExport(ctx, journalActor, "member", tenantA, leaver, &domain.WriteCondition{UpdatedAtMicros: []int64{deletion.DeletedAt.UnixMicro()}}, strings.Repeat("d", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `UPDATE resource_deletions SET deleted_at=clock_timestamp()-interval '2 hours',purge_after=clock_timestamp()-interval '1 hour' WHERE resource_id=$1`, leaver); err != nil {
		t.Fatal(err)
	}
	if count, err := NewLifecycleStore(worker).PurgeDue(ctx); err != nil || count != 1 {
		t.Fatalf("member purge = %d, %v", count, err)
	}
	if listed, err = store.ListImageOrigins(ctx, tenantA); err != nil || len(listed) != domain.MaxImageOrigins-1 || listed[0].CreatedBy != "" {
		t.Fatalf("after the member purge: %+v, %v", listed, err)
	}

	// A tenant pending deletion keeps its origins readable but frozen, and
	// the purge removes them with the tenant.
	deletion, err = life.ScheduleDeletion(ctx, journalActor, "tenant", tenantB, tenantB, nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AddImageOrigin(ctx, actorB, "https://late.example.com"); !errors.Is(err, domain.ErrDeleted) {
		t.Fatalf("add to a tenant pending deletion: %v", err)
	}
	if _, err := store.RemoveImageOrigin(ctx, actorB, "https://other.example.com"); !errors.Is(err, domain.ErrDeleted) {
		t.Fatalf("remove from a tenant pending deletion: %v", err)
	}
	if listed, err := store.ListImageOrigins(ctx, tenantB); err != nil || len(listed) != 1 {
		t.Fatalf("read of a tenant pending deletion = %+v, %v", listed, err)
	}
	if _, err := life.ConfirmExport(ctx, journalActor, "tenant", tenantB, tenantB, &domain.WriteCondition{UpdatedAtMicros: []int64{deletion.DeletedAt.UnixMicro()}}, strings.Repeat("e", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `UPDATE resource_deletions SET deleted_at=clock_timestamp()-interval '2 hours',purge_after=clock_timestamp()-interval '1 hour' WHERE tenant_id=$1`, tenantB); err != nil {
		t.Fatal(err)
	}
	if count, err := NewLifecycleStore(worker).PurgeDue(ctx); err != nil || count != 1 {
		t.Fatalf("tenant purge = %d, %v", count, err)
	}
	var remaining int
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM image_origins WHERE tenant_id=$1`, tenantB).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("purged tenant keeps %d origins: %v", remaining, err)
	}

	// The down migration drops the table with its rows.
	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	down, err := migrations.Files.ReadFile("000031_image_origins.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(down)); err != nil {
		t.Fatalf("down migration: %v", err)
	}
}
