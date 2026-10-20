package httpadapter

import (
	"github.com/a-h/templ"

	appcomponents "github.com/beewii/chat/internal/adapter/driving/http/components"
	authdomain "github.com/beewii/chat/internal/core/auth/domain"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

type tenantsState struct {
	Tenants       []authdomain.TenantAccess
	PlatformAdmin bool
}

// View state is passed as one value per page so a template never has to decide
// what the viewer may do. The handler answers that once, from the permissions.

type organizationsState struct {
	TenantName    string
	Shell         appcomponents.Shell
	Organizations []tenantdomain.OrganizationAccess
}

type organizationState struct {
	Shell          appcomponents.Shell
	Access         tenantdomain.OrganizationAccess
	CanManage      bool
	CanManageTeams bool
}

type teamsState struct {
	Shell        appcomponents.Shell
	Organization tenantdomain.Organization
	Teams        []tenantdomain.Team
	Writable     bool
}

// teamState splits writability because teams and their memberships can have
// different owners.
type teamState struct {
	Shell           appcomponents.Shell
	Organization    tenantdomain.Organization
	Team            tenantdomain.Team
	Members         []tenantdomain.TeamMember
	Candidates      []tenantdomain.OrganizationMember
	TeamWritable    bool
	MembersWritable bool
}

func (s teamState) Path() string { return teamPath(s.Organization, s.Team.Slug) }

// candidateLabel names an organization member in the add-member list. A
// suspended organization membership can still join a team, so it is marked.
func candidateLabel(member tenantdomain.OrganizationMember) string {
	label := member.Email
	if member.DisplayName != "" {
		label = member.DisplayName + " (" + member.Email + ")"
	}
	if member.Status != tenantdomain.StatusActive {
		label += " - " + appcomponents.StatusLabel(member.Status)
	}
	return label
}

// teamCandidateOptions lists the members that may join a team, for the
// add-member select.
func teamCandidateOptions(candidates []tenantdomain.OrganizationMember) []selectOption {
	options := make([]selectOption, 0, len(candidates))
	for _, candidate := range candidates {
		options = append(options, selectOption{Value: candidate.UserID, Label: candidateLabel(candidate)})
	}
	return options
}

type adminOrganizationsState struct {
	Shell         appcomponents.Shell
	Organizations []tenantdomain.Organization
	Writable      bool
}

type adminAccountsState struct {
	Shell    appcomponents.Shell
	Accounts []tenantdomain.Account
	Writable bool
}

type adminAuditState struct {
	Shell  appcomponents.Shell
	Events []tenantdomain.Event
}

type membersState struct {
	Shell        appcomponents.Shell
	Organization tenantdomain.Organization
	Members      []tenantdomain.OrganizationMember
	Writable     bool
	// Administrative selects the tenant console form action instead of the
	// organization one, because the two routes carry different authorization.
	Administrative bool
	ManageOwners   bool
	// CurrentUserID marks the viewer's own membership.
	CurrentUserID string
}

func (s membersState) FormAction() string {
	if s.Administrative {
		return "/admin/organizations/" + s.Organization.Slug + "/members"
	}
	return "/o/" + s.Organization.Slug + "/members"
}

func forbiddenAdminPage() templ.Component {
	return noticePage("Action non autorisée", "Action non autorisée", "Votre compte n'a pas le rôle que cette page demande.")
}
func forbiddenAdminMain() templ.Component {
	return noticeMain("Action non autorisée", "Action non autorisée", "Votre compte n'a pas le rôle que cette page demande.")
}

const controlPlaneNotice = "Dans ce déploiement géré, un plan de contrôle externe gère les tenants et les organisations : la console de l'application est en lecture seule."

func controlPlanePage() templ.Component {
	return noticePage("Géré ailleurs", "Géré par le plan de contrôle", controlPlaneNotice)
}
func controlPlaneMain() templ.Component {
	return noticeMain("Géré ailleurs", "Géré par le plan de contrôle", controlPlaneNotice)
}

const lastOwnerNotice = "C'est le dernier propriétaire actif. Nommez un autre propriétaire avant de retirer celui-ci."

func lastOwnerPage() templ.Component {
	return noticePage("Dernier propriétaire", "Dernier propriétaire", lastOwnerNotice)
}
func lastOwnerMain() templ.Component {
	return noticeMain("Dernier propriétaire", "Dernier propriétaire", lastOwnerNotice)
}

func conflictPage() templ.Component {
	return noticePage("Valeur déjà utilisée", "Valeur déjà utilisée", "Cette valeur est déjà utilisée dans ce tenant. Choisissez-en une autre.")
}
func conflictMain() templ.Component {
	return noticeMain("Valeur déjà utilisée", "Valeur déjà utilisée", "Cette valeur est déjà utilisée dans ce tenant. Choisissez-en une autre.")
}

func invalidRequestPage() templ.Component {
	return noticePage("Valeurs invalides", "Valeurs invalides", "Les valeurs envoyées ne sont pas valides. Corrigez-les, puis réessayez.")
}
func invalidRequestMain() templ.Component {
	return noticeMain("Valeurs invalides", "Valeurs invalides", "Les valeurs envoyées ne sont pas valides. Corrigez-les, puis réessayez.")
}

func invalidTenantPage() templ.Component {
	return noticePage("Tenant indisponible", "Tenant indisponible", "Ce tenant est suspendu ou n'est pas lié à votre compte.")
}
func invalidTenantMain() templ.Component {
	return noticeMain("Tenant indisponible", "Tenant indisponible", "Ce tenant est suspendu ou n'est pas lié à votre compte.")
}
