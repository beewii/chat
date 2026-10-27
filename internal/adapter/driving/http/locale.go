package httpadapter

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/text/language"

	appcomponents "github.com/beewii/chat/internal/adapter/driving/http/components"
	"github.com/beewii/chat/internal/i18n"
)

const (
	developmentLocaleCookieName = "locale"
	productionLocaleCookieName  = "__Host-locale"
	localeCookieTTL             = 365 * 24 * time.Hour
)

func localeCookieName(development bool) string {
	if development {
		return developmentLocaleCookieName
	}
	return productionLocaleCookieName
}

// localize resolves the request language once: an explicit choice stored in
// the locale cookie, then Accept-Language, then the configured default. It
// also records the page a language switch returns to.
func localize(bundle *i18n.Bundle, fallback language.Tag, cookieName string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tag := language.Und
		if cookie, err := r.Cookie(cookieName); err == nil {
			tag, _ = bundle.Lookup(cookie.Value)
		}
		if tag == language.Und {
			tag = bundle.Match(r.Header.Get("Accept-Language"), fallback)
		}
		if !strings.HasPrefix(r.URL.Path, "/assets/") && !strings.HasPrefix(r.URL.Path, "/health/") {
			w.Header().Set("Content-Language", tag.String())
			w.Header().Add("Vary", "Accept-Language, Cookie")
		}
		returnTo := "/"
		if r.Method == http.MethodGet {
			returnTo = localReturnPath(r.URL.RequestURI())
		}
		ctx := appcomponents.WithReturnTo(bundle.WithLanguage(r.Context(), tag), returnTo)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// t translates a message key in the request language.
func t(ctx context.Context, key string, args ...any) string { return i18n.T(ctx, key, args...) }

// lang is the request language for the html lang attribute.
func lang(ctx context.Context) string { return i18n.Language(ctx).String() }

// localReturnPath keeps a redirect target on the current origin. Anything that
// is not an absolute path without a host becomes the home page.
func localReturnPath(raw string) string {
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "\\\r\n\t") {
		return "/"
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.User != nil {
		return "/"
	}
	return raw
}

// setLocale stores the choice and returns to the page it was made on. It needs
// no session, so the sign-in page offers it too.
func (h *handler) setLocale(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.renderPageOrFragment(w, r, http.StatusBadRequest, invalidRequestPage(), invalidRequestMain())
		return
	}
	tag, ok := h.locales.Lookup(r.PostFormValue("locale"))
	if !ok {
		h.renderPageOrFragment(w, r, http.StatusBadRequest, invalidRequestPage(), invalidRequestMain())
		return
	}
	h.setCookie(w, h.localeCookieName, tag.String(), localeCookieTTL)
	http.Redirect(w, r, localReturnPath(r.PostFormValue("return_to")), http.StatusSeeOther)
}
