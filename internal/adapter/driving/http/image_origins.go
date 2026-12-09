package httpadapter

import (
	"context"
	"errors"
	"net/http"
	"strings"

	appcomponents "github.com/beewii/chat/internal/adapter/driving/http/components"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

type imageOriginManager interface {
	List(context.Context, tenantdomain.Actor) ([]tenantdomain.ImageOrigin, error)
	Allowed(context.Context, string) ([]string, error)
	Add(context.Context, tenantdomain.Actor, string) (tenantdomain.ImageOrigin, bool, error)
	Remove(context.Context, tenantdomain.Actor, string) (bool, error)
}

type adminImageOriginsState struct {
	Shell   appcomponents.Shell
	Origins []tenantdomain.ImageOrigin
	// Draft and FieldError keep a refused origin in the form with the
	// translated reason.
	Draft      string
	FieldError string
}

// withImageOrigins allows the image origins of the signed-in member's tenant
// in the Content Security Policy of the response and returns the request
// context carrying them for the Markdown of replies. The whole page gets
// them, not only the chat: an HTMX navigation keeps the policy of the
// document it started from. A failed read keeps every image out.
func (h *handler) withImageOrigins(w http.ResponseWriter, r *http.Request) context.Context {
	ctx, allowed := h.imageOriginsContext(r)
	if len(allowed) > 0 {
		policy := w.Header().Get("Content-Security-Policy")
		// The directive is matched with its separator, so a second call,
		// such as a plugin error page rendered after the proxy extended the
		// header, leaves the extended directive as it is.
		w.Header().Set("Content-Security-Policy", strings.Replace(policy, imageSourceDirective+";", imageSourceDirective+" "+strings.Join(allowed, " ")+";", 1))
	}
	return ctx
}

// imageOriginsContext is withImageOrigins without the header, for a response
// that is not a document, such as a reply stream: the page it feeds already
// allows the same origins.
func (h *handler) imageOriginsContext(r *http.Request) (context.Context, []string) {
	if h.imageOrigins == nil || identityFromRequest(r).ID == "" {
		return r.Context(), nil
	}
	tenantID := tenantFromRequest(r).ID
	if tenantID == "" {
		return r.Context(), nil
	}
	origins, err := h.imageOrigins.Allowed(r.Context(), tenantID)
	if err != nil {
		h.logger.WarnContext(r.Context(), "read image origins", "error", err)
		return r.Context(), nil
	}
	allowed := make([]string, 0, len(origins))
	for _, origin := range origins {
		// The policy is a header: only a value that is still a bare origin
		// may reach it.
		if normalized, err := tenantdomain.NormalizeImageOrigin(origin); err == nil && normalized == origin {
			allowed = append(allowed, origin)
		}
	}
	if len(allowed) == 0 {
		return r.Context(), nil
	}
	return appcomponents.WithImageOrigins(r.Context(), allowed), allowed
}

func (h *handler) adminImageOrigins(w http.ResponseWriter, r *http.Request) {
	h.renderImageOrigins(w, r, http.StatusOK, adminImageOriginsState{})
}

func (h *handler) renderImageOrigins(w http.ResponseWriter, r *http.Request, status int, state adminImageOriginsState) {
	if h.imageOrigins == nil {
		h.notFound(w, r)
		return
	}
	origins, err := h.imageOrigins.List(r.Context(), actorFromRequest(r))
	if err != nil {
		h.tenancyFailure(w, r, "list image origins", err)
		return
	}
	state.Shell, state.Origins = h.shell(r, tenantdomain.OrganizationAccess{}), origins
	h.renderPageOrFragment(w, r, status, adminImageOriginsPage(state), adminImageOriginsMain(state))
}

func (h *handler) adminAddImageOrigin(w http.ResponseWriter, r *http.Request) {
	if h.imageOrigins == nil {
		h.notFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		h.tenancyFailure(w, r, "parse image origin form", &tenantdomain.ValidationError{Field: "form", Message: "must be a valid form submission"})
		return
	}
	draft := r.PostFormValue("origin")
	actor := actorFromRequest(r)
	item, added, err := h.imageOrigins.Add(r.Context(), actor, draft)
	var validation *tenantdomain.ValidationError
	switch {
	case errors.As(err, &validation):
		h.renderImageOrigins(w, r, http.StatusBadRequest, adminImageOriginsState{Draft: draft, FieldError: t(r.Context(), "admin.images.invalid")})
		return
	case errors.Is(err, tenantdomain.ErrConflict):
		h.renderImageOrigins(w, r, http.StatusConflict, adminImageOriginsState{Draft: draft, FieldError: t(r.Context(), "admin.images.too_many", tenantdomain.MaxImageOrigins)})
		return
	case err != nil:
		h.tenancyFailure(w, r, "add image origin", err)
		return
	}
	// The origin is configuration, not content: it may be logged. A
	// repeated one changed nothing and leaves no line.
	if added {
		h.logger.InfoContext(r.Context(), "image origin added", "tenant_id", actor.TenantID, "actor_user_id", actor.UserID, "origin", item.Origin)
	}
	http.Redirect(w, r, "/admin/images", http.StatusSeeOther)
}

func (h *handler) adminRemoveImageOrigin(w http.ResponseWriter, r *http.Request) {
	if h.imageOrigins == nil {
		h.notFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		h.tenancyFailure(w, r, "parse image origin form", &tenantdomain.ValidationError{Field: "form", Message: "must be a valid form submission"})
		return
	}
	actor := actorFromRequest(r)
	origin := r.PostFormValue("origin")
	removed, err := h.imageOrigins.Remove(r.Context(), actor, origin)
	if err != nil {
		h.tenancyFailure(w, r, "remove image origin", err)
		return
	}
	// Remove accepted the value, so it normalizes; an origin that was not
	// listed changed nothing and leaves no line.
	if removed {
		normalized, _ := tenantdomain.NormalizeImageOrigin(origin)
		h.logger.InfoContext(r.Context(), "image origin removed", "tenant_id", actor.TenantID, "actor_user_id", actor.UserID, "origin", normalized)
	}
	http.Redirect(w, r, "/admin/images", http.StatusSeeOther)
}
