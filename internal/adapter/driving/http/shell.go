package httpadapter

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	appcomponents "github.com/beewii/chat/internal/adapter/driving/http/components"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

// organizationRoleLabels holds message keys.
var organizationRoleLabels = map[tenantdomain.OrganizationRole]string{
	tenantdomain.OrganizationRoleOwner:  "organizations.role.owner",
	tenantdomain.OrganizationRoleAdmin:  "organizations.role.admin",
	tenantdomain.OrganizationRoleMember: "organizations.role.member",
}

const (
	developmentLastOrganizationCookieName = "last_organization"
	productionLastOrganizationCookieName  = "__Host-last_organization"
	lastOrganizationCookieTTL             = 365 * 24 * time.Hour
)

func lastOrganizationCookieName(development bool) string {
	if development {
		return developmentLastOrganizationCookieName
	}
	return productionLastOrganizationCookieName
}

// organizationShell is shell for a page of the organization of access, which
// it remembers for the pages outside an organization. Only the page handlers
// of an organization call it once they have found what they show, so a
// background fragment or a missing resource remembers nothing.
func (h *handler) organizationShell(w http.ResponseWriter, r *http.Request, access tenantdomain.OrganizationAccess) appcomponents.Shell {
	h.rememberOrganization(w, r, access.Organization.Slug)
	return h.shell(r, access)
}

// rememberOrganization keeps the slug of an organization the request has been
// authorized for. Only GET requests write it, and only when it changes.
func (h *handler) rememberOrganization(w http.ResponseWriter, r *http.Request, slug string) {
	if r.Method != http.MethodGet {
		return
	}
	if cookie, err := r.Cookie(h.lastOrganizationCookieName); err == nil && cookie.Value == slug {
		return
	}
	h.setCookie(w, h.lastOrganizationCookieName, slug, lastOrganizationCookieTTL)
}

// lastVisitedOrganization is the organization the sidebar shows on a page
// outside one: the remembered one while the person is still a member, else
// the first they can access, else none. Both lookups are membership-scoped,
// so a tenant owner without a membership gets none. The sidebar is a
// convenience: a failed lookup leaves it out.
func (h *handler) lastVisitedOrganization(r *http.Request) tenantdomain.OrganizationAccess {
	tenant, identity := tenantFromRequest(r), identityFromRequest(r)
	if cookie, err := r.Cookie(h.lastOrganizationCookieName); err == nil && cookie.Value != "" {
		access, err := h.tenancy.ResolveAccessibleOrganization(r.Context(), tenant.ID, identity.ID, cookie.Value)
		if err == nil {
			return access
		}
		if !errors.Is(err, tenantdomain.ErrNotFound) {
			h.logger.WarnContext(r.Context(), "resolve the last organization for the sidebar", "error", err)
		}
	}
	accessible, err := h.tenancy.ListAccessibleOrganizations(r.Context(), tenant.ID, identity.ID)
	if err != nil {
		h.logger.WarnContext(r.Context(), "list organizations for the sidebar", "error", err)
		return tenantdomain.OrganizationAccess{}
	}
	if len(accessible) == 0 {
		return tenantdomain.OrganizationAccess{}
	}
	return accessible[0]
}

// shell builds the navigation around a signed-in tenant page. access is the
// organization of the page, or the zero value outside an organization: the
// sidebar then shows the last visited organization, else the first
// accessible one, and without any membership it leaves out the organization
// switcher and the organization links.
func (h *handler) shell(r *http.Request, access tenantdomain.OrganizationAccess) appcomponents.Shell {
	identity := identityFromRequest(r)
	collapsed := false
	if cookie, err := r.Cookie(appcomponents.SidebarCookie); err == nil {
		collapsed = cookie.Value == "false"
	}
	shell := appcomponents.Shell{
		Collapsed: collapsed,
		Console:   h.console,
		User: appcomponents.UserMenu{
			ID:            identity.ID,
			Name:          displayName(identity.DisplayName, identity.Email),
			FirstName:     appcomponents.FirstName(identity.DisplayName),
			Email:         identity.Email,
			TenantConsole: actorFromRequest(r).TenantRole.Permits(tenantdomain.PermissionManageOrganizations),
		},
	}
	if access.Organization.Slug == "" {
		access = h.lastVisitedOrganization(r)
	}
	if access.Organization.Slug == "" {
		return shell
	}
	shell.OrganizationSlug = access.Organization.Slug
	shell.OrganizationName = access.Organization.Name
	shell.Organizations = h.organizationOptions(r, access)
	shell.HomeHref = "/o/" + access.Organization.Slug + "/"
	if access.Role.Permits(tenantdomain.PermissionUseChat) {
		shell.ChatHref = chatPath(access.Organization.Slug)
		if h.chat != nil {
			// The organization home leads to the chat.
			shell.HomeHref = ""
			shell.SearchHref = searchPath(access.Organization.Slug)
			shell.ConversationGroups = h.conversationGroups(r, access)
			if h.gatewayDelegated {
				shell.User.UsageHref = usagePath(access.Organization.Slug)
			}
		}
	}
	if access.Role.Permits(tenantdomain.PermissionManageOrganizationMembers) {
		shell.User.MembersHref = "/o/" + access.Organization.Slug + "/members"
	}
	if h.teamConsole != nil && access.Role.Permits(tenantdomain.PermissionManageTeams) {
		shell.User.TeamsHref = "/o/" + access.Organization.Slug + "/teams"
	}
	return shell
}

// conversationGroups lists the member's recent conversations for the
// sidebar, grouped by recency in the server's time zone. The list is a
// convenience: the page renders without it when it cannot be read.
func (h *handler) conversationGroups(r *http.Request, access tenantdomain.OrganizationAccess) []appcomponents.ConversationGroup {
	owner := chatdomain.Owner{TenantID: tenantFromRequest(r).ID, OrganizationID: access.Organization.ID, UserID: identityFromRequest(r).ID}
	conversations, err := h.chat.ListConversations(r.Context(), owner)
	if err != nil {
		h.logger.WarnContext(r.Context(), "list conversations for the sidebar", "error", err)
		return nil
	}
	return appcomponents.GroupConversations(r.Context(), conversations, time.Now(), func(id string) string {
		return conversationPath(access.Organization.Slug, id)
	})
}

// organizationOptions lists the member's organizations with their role in
// each for the switcher, from one query. It degrades to the current
// organization alone when the list cannot be read, and always includes the
// current one, which the request has just resolved.
func (h *handler) organizationOptions(r *http.Request, current tenantdomain.OrganizationAccess) []appcomponents.OrganizationOption {
	only := []appcomponents.OrganizationOption{organizationOption(r.Context(), current)}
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
		options = append(options, organizationOption(r.Context(), access))
	}
	if !listed {
		options = append(only, options...)
	}
	return options
}

func organizationOption(ctx context.Context, access tenantdomain.OrganizationAccess) appcomponents.OrganizationOption {
	return appcomponents.OrganizationOption{Slug: access.Organization.Slug, Name: access.Organization.Name, Role: t(ctx, organizationRoleLabels[access.Role])}
}

// displayName is the name shown for a member: the identity's display name,
// or the local part of the email when the provider gave none.
func displayName(name, email string) string {
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	return name
}
