package httpadapter

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

func TestOrganizationHomeOffersWhatTheRolePermits(t *testing.T) {
	auth, tenancy := defaultFakes()
	handler := newTestHandler(auth, tenancy, true)
	full, fragment := pageBodies(t, handler, "/o/main/")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "<title>Main - Chat</title>", `class="eyebrow"`, "Organisation", "Vous travaillez dans Main en tant que Membre.")
		refuteContains(t, body, "Gérer les membres", "Gérer les équipes", "make ")
	}
}

// ownerOption matches a role choice that appoints an organization owner.
var ownerOption = regexp.MustCompile(`<option[^>]*value="owner"`)

func TestMembersPagesNameRolesAndTheViewer(t *testing.T) {
	auth, tenancy := defaultFakes()
	tenancy.membershipRole = tenantdomain.OrganizationRoleAdmin
	tenancy.members = []tenantdomain.OrganizationMember{
		{UserID: httpUserID, Email: "ada@example.com", Role: tenantdomain.OrganizationRoleAdmin, Status: tenantdomain.StatusActive},
		{UserID: "00000000-0000-0000-0000-000000000204", Email: "owner@example.com", Role: tenantdomain.OrganizationRoleOwner, Status: tenantdomain.StatusSuspended},
	}
	handler := newTestHandler(auth, tenancy, true)
	full, fragment := pageBodies(t, handler, "/o/main/members")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "Organisation - Main", ">Membres</h1>", "Administrateur", "Propriétaire", "Actif", "Suspendu", "Vous",
			"Ajouter ou modifier une adhésion", `for="membership-user"`, `<select`, `name="role"`, `value="admin"`, ">Administrateur</option>", "Enregistrer l&#39;adhésion")
		// An admin manages members but not owners, nor appoints them.
		if ownerOption.MatchString(body) || strings.Count(body, "Suspendre") != 1 || strings.Contains(body, "Réactiver") {
			t.Fatal("an organization admin may act on owners")
		}
	}

	// The same page lets an organization owner appoint and act on owners, so
	// the assertions above can fail.
	tenancy.membershipRole = tenantdomain.OrganizationRoleOwner
	full, _ = pageBodies(t, handler, "/o/main/members")
	if !ownerOption.MatchString(full) || !strings.Contains(full, "Réactiver") {
		t.Fatal("an organization owner cannot act on owners")
	}
	tenancy.membershipRole = tenantdomain.OrganizationRoleAdmin

	auth.identity.TenantRole = string(tenantdomain.TenantRoleOwner)
	full, _ = pageBodies(t, handler, "/admin/organizations/main/members")
	assertContains(t, full, "Console du tenant", `aria-current="page"`, "Toutes les organisations", `action="/admin/organizations/main/members"`)
	assertContains(t, full, `name="role"`, `value="admin"`)
	if ownerOption.MatchString(full) {
		t.Fatal("the tenant console appoints organization owners")
	}
}

func TestConsolePagesListResourcesInFrench(t *testing.T) {
	auth, tenancy := ownerFakes()
	tenancy.organizations = []tenantdomain.Organization{{Slug: "main", Name: "Main", Status: tenantdomain.StatusActive}}
	tenancy.accounts = []tenantdomain.Account{
		{UserID: httpUserID, Email: "ada@example.com", TenantRole: tenantdomain.TenantRoleOwner, Status: tenantdomain.StatusActive, FirstLoginCompleted: true},
		{UserID: "00000000-0000-0000-0000-000000000204", Email: "bob@example.com", TenantRole: tenantdomain.TenantRoleMember, Status: tenantdomain.StatusSuspended},
	}
	tenancy.events = []tenantdomain.Event{{OccurredAt: time.Date(2026, 10, 7, 8, 2, 11, 0, time.UTC), ActorUserID: httpUserID, Action: "account.created", SubjectType: "account", SubjectID: "x"}}
	handler := newTestHandler(auth, tenancy, true)
	for path, wants := range map[string][]string{
		"/admin":          {"Organisations", `href="/admin/organizations/main/members"`, "Actif", "Suspendre", "Créer une organisation", `placeholder="Ex. : projet-alpha"`},
		"/admin/accounts": {"Comptes", "Propriétaire du tenant", "Membre du tenant", "Connexion effectuée", "Invité", "Retirer le rôle de propriétaire", "Nommer propriétaire du tenant", "Réactiver", "Créer le compte"},
		"/admin/audit":    {"Journal d&#39;audit", "Date (UTC)", "Acteur", "Sujet", "2026-10-07T08:02:11Z", "account.created", "account:x"},
	} {
		full, fragment := pageBodies(t, handler, path)
		for _, body := range []string{full, fragment} {
			assertContains(t, body, append(wants, "Console du tenant", `href="`+path+`" aria-current="page"`)...)
		}
	}
}

func TestAccessEmailStatus(t *testing.T) {
	for status, want := range map[string]string{"": "Aucun", "pending": "En attente", "processing": "Envoi en cours", "sent": "Envoyé", "failed": "Échec de l'envoi", "other": "other"} {
		if got := accessEmailStatus(context.Background(), status); got != want {
			t.Errorf("accessEmailStatus(context.Background(), %q) = %q, want %q", status, got, want)
		}
	}
}

// linkAsButton matches a navigation link announced as a button.
var linkAsButton = regexp.MustCompile(`<a[^>]*role="button"`)

func TestNavigationLinksKeepTheLinkRole(t *testing.T) {
	auth, tenancy := ownerFakes()
	tenancy.membershipRole = tenantdomain.OrganizationRoleOwner
	handler := newTestHandler(auth, tenancy, true)
	for _, path := range []string{"/o/main/", "/admin/organizations/main/members"} {
		full, fragment := pageBodies(t, handler, path)
		for _, body := range []string{full, fragment} {
			assertContains(t, body, `role="link"`)
			if linkAsButton.MatchString(body) {
				t.Errorf("%s renders a link with the button role", path)
			}
		}
	}
	if body := request(t, handler, "GET", "http://demo.localhost/missing", nil).Body.String(); linkAsButton.MatchString(body) || !strings.Contains(body, `role="link"`) {
		t.Error("the not found page renders its way home with the button role")
	}
}
