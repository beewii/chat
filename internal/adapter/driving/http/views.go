package httpadapter

import (
	"context"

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
func candidateLabel(ctx context.Context, member tenantdomain.OrganizationMember) string {
	label := member.Email
	if member.DisplayName != "" {
		label = member.DisplayName + " (" + member.Email + ")"
	}
	if member.Status != tenantdomain.StatusActive {
		label += " - " + appcomponents.StatusLabel(ctx, member.Status)
	}
	return label
}

// teamCandidateOptions lists the members that may join a team, for the
// add-member select.
func teamCandidateOptions(ctx context.Context, candidates []tenantdomain.OrganizationMember) []selectOption {
	options := make([]selectOption, 0, len(candidates))
	for _, candidate := range candidates {
		options = append(options, selectOption{Value: candidate.UserID, Label: candidateLabel(ctx, candidate)})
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

type adminPluginsState struct {
	Shell   appcomponents.Shell
	Plugins []PluginInfo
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
	return noticePage("notice.forbidden.title", "notice.forbidden.title", "notice.forbidden.message")
}
func forbiddenAdminMain() templ.Component {
	return noticeMain("notice.forbidden.title", "notice.forbidden.title", "notice.forbidden.message")
}

func controlPlanePage() templ.Component {
	return noticePage("notice.control_plane.title", "notice.control_plane.heading", "notice.control_plane.message")
}
func controlPlaneMain() templ.Component {
	return noticeMain("notice.control_plane.title", "notice.control_plane.heading", "notice.control_plane.message")
}

func lastOwnerPage() templ.Component {
	return noticePage("notice.last_owner.title", "notice.last_owner.title", "notice.last_owner.message")
}
func lastOwnerMain() templ.Component {
	return noticeMain("notice.last_owner.title", "notice.last_owner.title", "notice.last_owner.message")
}

func conflictPage() templ.Component {
	return noticePage("notice.conflict.title", "notice.conflict.title", "notice.conflict.message")
}
func conflictMain() templ.Component {
	return noticeMain("notice.conflict.title", "notice.conflict.title", "notice.conflict.message")
}

func invalidRequestPage() templ.Component {
	return noticePage("notice.invalid_request.title", "notice.invalid_request.title", "notice.invalid_request.message")
}
func invalidRequestMain() templ.Component {
	return noticeMain("notice.invalid_request.title", "notice.invalid_request.title", "notice.invalid_request.message")
}

func pluginUnavailablePage() templ.Component {
	return noticePage("notice.plugin_unavailable.title", "notice.plugin_unavailable.title", "notice.plugin_unavailable.message")
}
func pluginUnavailableMain() templ.Component {
	return noticeMain("notice.plugin_unavailable.title", "notice.plugin_unavailable.title", "notice.plugin_unavailable.message")
}

func pluginUpstreamPage() templ.Component {
	return noticePage("notice.plugin_upstream.title", "notice.plugin_upstream.title", "notice.plugin_upstream.message")
}
func pluginUpstreamMain() templ.Component {
	return noticeMain("notice.plugin_upstream.title", "notice.plugin_upstream.title", "notice.plugin_upstream.message")
}

func invalidTenantPage() templ.Component {
	return noticePage("notice.invalid_tenant.title", "notice.invalid_tenant.title", "notice.invalid_tenant.message")
}
func invalidTenantMain() templ.Component {
	return noticeMain("notice.invalid_tenant.title", "notice.invalid_tenant.title", "notice.invalid_tenant.message")
}
