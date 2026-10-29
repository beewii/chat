//go:build integration

package persistence

import (
	"errors"
	"fmt"
	"testing"

	authdomain "github.com/beewii/chat/internal/core/auth/domain"
	"github.com/beewii/chat/internal/core/tenancy/domain"
)

func TestMemberLocaleProvisioningAndLocalChoice(t *testing.T) {
	f := newPlatformStoreFixture(t)
	provision := journalPool(t, f, "chat_provisioner")
	app := journalPool(t, f, "chat_app")
	ctx := t.Context()
	const tenantID = "91000000-0000-0000-0000-000000000001"
	const userID = "91000000-0000-0000-0000-000000000003"
	if _, err := NewTenancyStore(provision).EnsureTenant(ctx, journalActor, domain.Tenant{ID: tenantID, Slug: "locale", Name: "Locale", Status: domain.StatusActive}, nil); err != nil {
		t.Fatal(err)
	}
	controlPlane := NewUserStore(provision)
	member := authdomain.AccountProvisioning{Identity: &authdomain.ExternalIdentity{Issuer: "https://idp.example", Subject: "locale-subject"}, TenantID: tenantID, UserID: userID, Email: "locale@example.test", Locale: "pt-BR", TenantRole: "owner", Status: authdomain.AccountActive}
	events := func() int {
		t.Helper()
		var count int
		if err := f.owner.QueryRow(`SELECT count(*) FROM change_publication WHERE resource_type='member'`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	etag := func() string {
		t.Helper()
		account, err := NewProvisioningReadStore(provision).ReadMember(ctx, tenantID, userID)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf(`W/"u-%d"`, account.UpdatedAt.UnixMicro())
	}

	created, err := controlPlane.EnsureUser(ctx, authdomain.ProvisioningActor(journalActor), member, nil)
	if err != nil || created.Locale != "pt-BR" || events() != 1 {
		t.Fatalf("created=%+v events=%d error=%v", created, events(), err)
	}
	// An identical PUT keeps its version and publishes nothing.
	same, err := controlPlane.EnsureUser(ctx, authdomain.ProvisioningActor(journalActor), member, nil)
	if err != nil || !same.UpdatedAt.Equal(created.UpdatedAt) || events() != 1 {
		t.Fatalf("identical PUT version=%v events=%d error=%v", same.UpdatedAt, events(), err)
	}
	read, err := NewProvisioningReadStore(provision).ReadMember(ctx, tenantID, userID)
	if err != nil || read.Locale != "pt-BR" {
		t.Fatalf("read=%+v error=%v", read, err)
	}
	var principalID, resolved string
	if err := f.owner.QueryRow(`SELECT principal_id::text FROM users WHERE id=$1`, userID).Scan(&principalID); err != nil {
		t.Fatal(err)
	}
	if err := app.QueryRow(ctx, `SELECT locale FROM resolve_active_principal_account($1, $2)`, principalID, tenantID).Scan(&resolved); err != nil || resolved != "pt-BR" {
		t.Fatalf("session locale=%q error=%v", resolved, err)
	}

	// A person's own choice writes only the locale, as the person, with the
	// application's request ID, and publishes one member.updated.v1.
	const localRequestID = "fedcba9876543210fedcba9876543210"
	local := NewUserStore(app)
	if err := local.SetLocale(ctx, authdomain.LocaleChange{TenantID: tenantID, UserID: userID, RequestID: localRequestID, Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	read, err = NewProvisioningReadStore(provision).ReadMember(ctx, tenantID, userID)
	if err != nil || read.Locale != "en" || read.Email != member.Email || read.TenantRole != domain.TenantRoleOwner || read.Status != domain.StatusActive || read.IdentityIssuer != member.Identity.Issuer || read.UpdatedAt.Equal(created.UpdatedAt) || events() != 2 {
		t.Fatalf("after local choice read=%+v events=%d error=%v", read, events(), err)
	}
	var matches bool
	if err := f.owner.QueryRow(`SELECT p.event_type='member.updated.v1' AND p.resource_key=$1::jsonb AND p.etag=$2 AND p.request_id=$3 AND e.actor_user_id=$4::uuid AND e.actor_uri IS NULL AND e.action='account.updated'
		FROM change_publication p JOIN tenancy_events e USING (id, sequence) WHERE p.resource_type='member' ORDER BY p.sequence DESC LIMIT 1`,
		`{"tenant_id":"`+tenantID+`","member_id":"`+userID+`"}`, etag(), localRequestID, userID).Scan(&matches); err != nil || !matches {
		t.Fatalf("local choice publication mismatch: %v", err)
	}
	// Choosing the stored value again changes nothing.
	before := read.UpdatedAt
	if err := local.SetLocale(ctx, authdomain.LocaleChange{TenantID: tenantID, UserID: userID, RequestID: localRequestID, Locale: "en"}); err != nil {
		t.Fatal(err)
	}
	if read, err = NewProvisioningReadStore(provision).ReadMember(ctx, tenantID, userID); err != nil || !read.UpdatedAt.Equal(before) || events() != 2 {
		t.Fatalf("repeated choice version=%v events=%d error=%v", read.UpdatedAt, events(), err)
	}
	if err := local.SetLocale(ctx, authdomain.LocaleChange{TenantID: tenantID, UserID: "91000000-0000-0000-0000-000000000009", RequestID: localRequestID, Locale: "en"}); !errors.Is(err, authdomain.ErrNotFound) {
		t.Fatalf("missing account error=%v", err)
	}

	// A failed publication rolls the locale and its audit fact back.
	if _, err := f.owner.Exec(`CREATE FUNCTION reject_publication() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected publication failure'; END $$; CREATE TRIGGER reject_publication BEFORE INSERT ON change_publication FOR EACH ROW EXECUTE FUNCTION reject_publication()`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.owner.Exec(`DROP TRIGGER IF EXISTS reject_publication ON change_publication; DROP FUNCTION IF EXISTS reject_publication()`)
	})
	snapshot := `SELECT jsonb_build_array((SELECT jsonb_agg(u ORDER BY id) FROM users u),(SELECT jsonb_agg(e ORDER BY sequence) FROM tenancy_events e),(SELECT jsonb_agg(p ORDER BY sequence) FROM change_publication p))::text`
	var stored, after string
	if err := f.owner.QueryRow(snapshot).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if err := local.SetLocale(ctx, authdomain.LocaleChange{TenantID: tenantID, UserID: userID, RequestID: localRequestID, Locale: "es"}); err == nil {
		t.Fatal("publication failure did not abort the locale change")
	}
	if err := f.owner.QueryRow(snapshot).Scan(&after); err != nil || stored != after {
		t.Fatalf("rollback exposed the locale change: %v", err)
	}
	if _, err := f.owner.Exec(`DROP TRIGGER reject_publication ON change_publication; DROP FUNCTION reject_publication()`); err != nil {
		t.Fatal(err)
	}

	// A later control-plane PUT replaces the locale; omitting it clears it.
	member.Locale = ""
	cleared, err := controlPlane.EnsureUser(ctx, authdomain.ProvisioningActor(journalActor), member, nil)
	if err != nil || cleared.Locale != "" || events() != 3 {
		t.Fatalf("cleared=%+v events=%d error=%v", cleared, events(), err)
	}
	if _, err := f.owner.Exec(`UPDATE users SET locale='fr-fr' WHERE id=$1`, userID); err == nil {
		t.Fatal("the database accepted a non-canonical locale")
	}
}
