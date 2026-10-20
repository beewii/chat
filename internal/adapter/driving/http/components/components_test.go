package components

import (
	"context"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/a-h/templ"

	"github.com/beewii/chat/internal/adapter/driving/http/ui/button"

	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

func render(t *testing.T, component templ.Component) string {
	t.Helper()
	var html strings.Builder
	if err := component.Render(context.Background(), &html); err != nil {
		t.Fatalf("render: %v", err)
	}
	return html.String()
}

func assertHTML(t *testing.T, html string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in %s", want, html)
		}
	}
}

func refuteHTML(t *testing.T, html string, unwanted ...string) {
	t.Helper()
	for _, value := range unwanted {
		if strings.Contains(html, value) {
			t.Errorf("unexpected %q in %s", value, html)
		}
	}
}

func TestStatusBadgeNamesTheStatusBeyondColor(t *testing.T) {
	for status, want := range map[tenantdomain.Status][]string{
		tenantdomain.StatusActive:    {"Actif", "bg-success"},
		tenantdomain.StatusSuspended: {"Suspendu", "bg-warning"},
		tenantdomain.StatusDeleted:   {"Supprimé"},
	} {
		html := render(t, StatusBadge(status))
		assertHTML(t, html, append(want, `aria-hidden="true"`, "rounded-full bg-current")...)
	}
}

func TestPageHeaderAndConsoleTabs(t *testing.T) {
	assertHTML(t, render(t, PageHeader("Console du tenant", "Comptes", "Une phrase.")), `class="eyebrow"`, "<h1", "Comptes", "Une phrase.")
	refuteHTML(t, render(t, PageHeader("", "Membres", "")), "eyebrow", "<p")

	tabs := render(t, ConsoleTabs("/admin/accounts"))
	assertHTML(t, tabs, `aria-label="Console du tenant"`, `href="/admin"`, `href="/admin/audit"`, "Journal d&#39;audit")
	if strings.Count(tabs, `aria-current="page"`) != 1 || !strings.Contains(tabs, `href="/admin/accounts" aria-current="page"`) {
		t.Fatalf("current tab: %s", tabs)
	}
}

func TestResourceListRows(t *testing.T) {
	list := ResourceList("Membres")
	html := render(t, templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		return list.Render(templ.WithChildren(ctx, templ.Join(
			ResourceRow(Text("ada@example.com"), StatusBadge(tenantdomain.StatusActive), Text("Suspendre")),
			ResourceRow(Text("<b>bold</b>"), nil, nil),
			ResourceLinkRow("/o/main/", Text("Main"), Mono("main"), nil),
		)), w)
	}))
	assertHTML(t, html, `role="list"`, `aria-label="Membres"`, `role="listitem"`, "ada@example.com", "Actif", "Suspendre",
		"&lt;b&gt;bold&lt;/b&gt;", `href="/o/main/"`, `font-mono`)
	if regexp.MustCompile(`<a[^>]*\brole=`).MatchString(html) || !strings.Contains(html, `<div role="listitem"><a href="/o/main/"`) {
		t.Fatalf("a link row overrides its anchor role: %s", html)
	}
	if strings.Count(html, `data-slot="item-actions"`) != 1 {
		t.Fatalf("rows without actions render an actions slot: %s", html)
	}
}

func TestFormCardFieldsAndErrors(t *testing.T) {
	field := render(t, FormField("o-slug", "Slug"))
	assertHTML(t, field, `for="o-slug"`, "Slug")
	assertHTML(t, render(t, FormCard("Créer une organisation", "")), "<section", "<h2", "Créer une organisation")
	assertHTML(t, render(t, FieldError("o-error", "Saisissez un slug.")), `id="o-error"`, `role="alert"`, "Saisissez un slug.")
	assertHTML(t, render(t, ErrorAlert("Modification refusée", "Raison.")), `role="alert"`, "Modification refusée", "Raison.")
	assertHTML(t, render(t, InfoNotice("Lecture seule.")), "bg-info-soft", "Lecture seule.")
}

func TestBrandNameShowsTheProductName(t *testing.T) {
	assertHTML(t, render(t, BrandName()), ">"+DefaultBrandName+"</span>", "font-brand")
}

func TestLinkButtonKeepsTheLinkRole(t *testing.T) {
	html := render(t, LinkButton(button.Props{Href: "/o/main/members", Variant: button.VariantOutline, Attributes: templ.Attributes{"data-test": "x"}}))
	assertHTML(t, html, `href="/o/main/members"`, `role="link"`, `data-test="x"`)
	refuteHTML(t, html, `role="button"`)
}
