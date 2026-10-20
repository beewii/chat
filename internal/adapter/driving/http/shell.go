package httpadapter

import (
	"net/http"
	"strings"

	appcomponents "github.com/beewii/chat/internal/adapter/driving/http/components"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

var organizationRoleLabels = map[tenantdomain.OrganizationRole]string{
	tenantdomain.OrganizationRoleOwner:  "Propriétaire",
	tenantdomain.OrganizationRoleAdmin:  "Administrateur",
	tenantdomain.OrganizationRoleMember: "Membre",
}

// shell builds the navigation around a signed-in tenant page. access is the
// zero value outside an organization, which leaves out the organization
// switcher and the organization links.
func (h *handler) shell(r *http.Request, access tenantdomain.OrganizationAccess) appcomponents.Shell {
	identity := identityFromRequest(r)
	collapsed := false
	if cookie, err := r.Cookie(appcomponents.SidebarCookie); err == nil {
		collapsed = cookie.Value == "false"
	}
	shell := appcomponents.Shell{
		Collapsed: collapsed,
		User: appcomponents.UserMenu{
			Name:          displayName(identity.DisplayName, identity.Email),
			Email:         identity.Email,
			TenantConsole: actorFromRequest(r).TenantRole.Permits(tenantdomain.PermissionManageOrganizations),
		},
	}
	if access.Organization.Slug == "" {
		return shell
	}
	shell.OrganizationSlug = access.Organization.Slug
	shell.OrganizationName = access.Organization.Name
	shell.Organizations = h.organizationOptions(r, access)
	if access.Role.Permits(tenantdomain.PermissionManageOrganizationMembers) {
		shell.User.MembersHref = "/o/" + access.Organization.Slug + "/members"
	}
	if h.teamConsole != nil && access.Role.Permits(tenantdomain.PermissionManageTeams) {
		shell.User.TeamsHref = "/o/" + access.Organization.Slug + "/teams"
	}
	return shell
}

// organizationOptions lists the member's organizations with their role in
// each for the switcher, from one query. It degrades to the current
// organization alone when the list cannot be read, and always includes the
// current one, which the request has just resolved.
func (h *handler) organizationOptions(r *http.Request, current tenantdomain.OrganizationAccess) []appcomponents.OrganizationOption {
	only := []appcomponents.OrganizationOption{organizationOption(current)}
	tenant, identity := tenantFromRequest(r), identityFromRequest(r)
	accessible, err := h.tenancy.ListAccessibleOrganizations(r.Context(), tenant.ID, identity.ID)
	if err != nil {
		h.logger.WarnContext(r.Context(), "list organizations for the switcher", "error", err)
		return only
	}
	options := make([]appcomponents.OrganizationOption, 0, len(accessible)+1)
	listed := false
	for _, access := range accessible {
		listed = listed || access.Organization.Slug == current.Organization.Slug
		options = append(options, organizationOption(access))
	}
	if !listed {
		options = append(only, options...)
	}
	return options
}

func organizationOption(access tenantdomain.OrganizationAccess) appcomponents.OrganizationOption {
	return appcomponents.OrganizationOption{Slug: access.Organization.Slug, Name: access.Organization.Name, Role: organizationRoleLabels[access.Role]}
}

// displayName is the name shown for a member: the identity's display name,
// or the local part of the email when the provider gave none.
func displayName(name, email string) string {
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	return name
}
