package httpadapter

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// age sets when a conversation was last active.
func (s *memoryChatStore) age(conversationID string, updated time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, stored := range s.conversations {
		if stored.conversation.ID == conversationID {
			stored.conversation.UpdatedAt = updated
		}
	}
}

// title is the stored title of a conversation, empty once deleted.
func (s *memoryChatStore) title(conversationID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, stored := range s.conversations {
		if stored.conversation.ID == conversationID {
			return stored.conversation.Title
		}
	}
	return ""
}

func conversationIDOf(path string) string { return strings.TrimPrefix(path, "/o/main/chat/") }

func TestSidebarGroupsConversationsByRecency(t *testing.T) {
	f := newChatFixture(t)
	older, week, today := f.start(t, "Ancienne"), f.start(t, "Cette semaine"), f.start(t, "Du jour")
	f.store.age(conversationIDOf(older), time.Now().AddDate(0, 0, -30))
	f.store.age(conversationIDOf(week), time.Now().AddDate(0, 0, -3))

	full, fragment := pageBodies(t, f.handler, "/o/main/chat")
	for _, body := range []string{full, fragment} {
		order := []string{
			`id="conversations-today"`, `href="` + today + `"`,
			`id="conversations-week"`, "7 derniers jours", `href="` + week + `"`,
			`id="conversations-older"`, "Plus anciennes", `href="` + older + `"`,
		}
		last := -1
		for _, want := range order {
			at := strings.Index(body, want)
			if at <= last {
				t.Fatalf("%q missing or out of order in the sidebar", want)
			}
			last = at
		}
		// Drafts kept in the browser are scoped to the signed-in account.
		assertContains(t, body, fmt.Sprintf(`data-conversation-item="%s"`, conversationIDOf(today)), `aria-labelledby="conversations-week"`, `data-account="`+httpUserID+`"`)
	}
}

func TestSearchFindsConversationsByTitle(t *testing.T) {
	f := newChatFixture(t)
	budget := f.start(t, "Budget <b>2026</b>")
	f.start(t, "Recette de crêpes")

	full, fragment := pageBodies(t, f.handler, "/o/main/chat/search")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "<title>Rechercher - Main - Chat</title>", `role="search"`, `name="q"`, `hx-target="#search-results"`, `aria-current="page"`,
			"Saisissez un mot du titre d'une conversation.")
	}

	full, fragment = pageBodies(t, f.handler, "/o/main/chat/search?q="+url.QueryEscape("  BUDGET "))
	for _, body := range []string{full, fragment} {
		results := body[strings.Index(body, `id="search-results"`):]
		results = results[:strings.Index(results, "</section>")]
		// The words searched are highlighted, whatever their case.
		assertContains(t, results, "1 conversation trouvée", `href="`+budget+`"`, `<mark class="rounded-[3px] bg-highlight text-highlight-foreground">Budget</mark> &lt;b&gt;2026&lt;/b&gt;`, "Aujourd&#39;hui, ")
		refuteContains(t, results, "Recette de crêpes")
		assertContains(t, body, `value="  BUDGET "`)
		refuteContains(t, body, "<b>2026</b>")
	}

	// The search field asks for its results alone.
	req := httptest.NewRequest(http.MethodGet, "http://demo.localhost/o/main/chat/search?q=absent", nil)
	req.AddCookie(session())
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Target", "search-results")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.HasPrefix(body, `<section id="search-results"`) {
		t.Fatalf("results fragment status=%d body=%s", rec.Code, body)
	}
	assertContains(t, body, "Aucune conversation ne correspond à « absent ».")
	refuteContains(t, body, "<title>", `role="search"`)

	// Another member's conversations are never found.
	f.store.mu.Lock()
	for _, stored := range f.store.conversations {
		stored.owner.UserID = "someone-else"
	}
	f.store.mu.Unlock()
	refuteContains(t, pageRequest(t, f.handler, "/o/main/chat/search?q=budget", false).Body.String(), budget)
}

func TestSidebarEntriesOfferTheirActions(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			`aria-label="Actions sur « Bonjour »"`, `aria-haspopup="menu"`, "max-md:opacity-100",
			`href="`+path+`/rename"`, "Renommer", `href="`+path+`/export"`, "Exporter en Markdown", `href="`+path+`/delete"`, "Supprimer",
			`title="Bonjour"`, "max-md:min-h-11",
			// The primary actions stay above the history and become icons
			// with tooltips in the rail.
			"Nouvelle conversation", `data-slot="kbd"`, "Ctrl K", `data-slot="tooltip-content"`,
		)
		if !currentAction.MatchString(body) {
			t.Error("the current entry does not keep its actions in view")
		}
	}
	// Elsewhere the entry is not current.
	other, _ := pageBodies(t, f.handler, "/o/main/chat")
	assertContains(t, other, `aria-label="Actions sur « Bonjour »"`)
	if currentAction.MatchString(other) {
		t.Error("an entry is current on the new conversation page")
	}
}

// currentAction matches the data-current attribute, not the class variant.
var currentAction = regexp.MustCompile(`\sdata-current[\s>]`)

func TestConversationHeaderNamesTheModelOnceAndGroupsItsActions(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	f.settle(t, path)
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			`data-conversation-heading="`, `title="Bonjour"`, `data-slot="badge"`, `<span class="truncate">Small</span>`,
			`aria-label="Actions sur la conversation"`, `data-rename-conversation="`, `data-delete-conversation="`+path+`"`, `data-title="Bonjour"`,
			`aria-label="Réponse de Small"`, `aria-label="Copier la réponse"`, `aria-label="Régénérer la réponse"`, `data-slot="tooltip-content"`,
			`class="group/turn"`, "md:group-hover/turn:opacity-100",
			// Every page of the chat carries the search and deletion dialogs.
			// The search dialog lists the recent conversations, filtered as the
			// member types, and leads to the search of all of them.
			`id="search-dialog"`, "data-search-dialog-trigger", `id="search-dialog-query"`, "cmdk-input",
			`cmdk-item`, `data-search-href="`+path+`"`, `aria-current="page"`, ">Ouverte</span>", "Aujourd&#39;hui",
			"data-search-all", "Rechercher dans toutes les conversations de Main", "Aucune conversation récente ne correspond",
			`id="delete-dialog"`, `role="alertdialog"`, "data-delete-dialog-trigger", "La conversation et tous ses messages seront supprimés définitivement.",
		)
		// The model is no longer named above each reply.
		refuteContains(t, body, `data-slot="message-header"`, "data-templ-default-open")
	}
}

func TestConversationScrollsWithTheMessageScroller(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	f.settle(t, path)
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			`data-slot="message-scroller"`, `data-templ-auto-scroll`, `data-slot="message-scroller-viewport"`,
			// Without JavaScript the transcript stays visible.
			"data-pending-scroll:visible", `role="log"`, `aria-label="Fil de la conversation"`, "data-thread",
			`data-message-id="message-`, `data-scroll-anchor="true"`, `data-scroll-anchor="false"`,
			`aria-label="Aller à la fin de la conversation"`, "max-w-[768px]",
		)
	}
}

func TestRepliesShowWhatTheGatewayReported(t *testing.T) {
	f := newChatFixture(t)
	// Small declares 0,10 € / 0,30 € per million tokens.
	f.xolo.update(func(x *fakeXolo) {
		x.usage = `{"model":"small-2503","choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":12400,"completion_tokens":3800,"total_tokens":16200}}`
	})
	path := f.start(t, "Bonjour")
	f.settle(t, path)
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "data-reply-usage",
			"12 400 tokens en entrée · 3 800 en sortie · moins de 0,01 € · small-2503",
			`aria-label="12 400 tokens en entrée, 3 800 tokens en sortie, coût estimé moins de 0,01 €, réponse du modèle small-2503."`,
			"Le coût est estimé d'après le tarif déclaré du modèle")
	}

	// Nothing reported, nothing shown.
	f.xolo.update(func(x *fakeXolo) { x.usage = "" })
	other := f.start(t, "Encore")
	f.settle(t, other)
	body, _ := pageBodies(t, f.handler, other)
	refuteContains(t, body, "data-reply-usage")
}

func TestDeletePageOpensTheDialog(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	full, fragment := pageBodies(t, f.handler, path+"/delete")
	for _, body := range []string{full, fragment} {
		dialog := body[strings.Index(body, `id="delete-dialog"`)-400:]
		assertContains(t, dialog, "data-templ-default-open", "Supprimer « Bonjour » ?", `action="`+path+`/delete"`, "data-delete-form")
		// Without JavaScript the confirmation stays in the page.
		assertContains(t, body, "<noscript><section role=\"alertdialog\"", `id="delete-title"`)
	}
}

func TestMissingConversationKeepsTheShell(t *testing.T) {
	f := newChatFixture(t)
	for _, htmx := range []bool{false, true} {
		rec := pageRequest(t, f.handler, "/o/main/chat/00000000-0000-0000-0000-000000000999", htmx)
		body := rec.Body.String()
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status=%d", rec.Code)
		}
		assertContains(t, body, `id="app-sidebar"`, `data-slot="empty"`, "Conversation introuvable",
			"Cette conversation n'existe pas ou n'est plus disponible. Elle a peut-être été supprimée.",
			`href="/o/main/chat"`, `href="/o/main/chat/search"`)
	}
}

func TestTitlePartsMarkTheWordsSearched(t *testing.T) {
	got := titleParts("Budget du budget", " BUDGET ")
	want := []titlePart{{"Budget", true}, {" du ", false}, {"budget", true}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("titleParts = %v, want %v", got, want)
	}
	if got := titleParts("a.b", "."); fmt.Sprint(got) != fmt.Sprint([]titlePart{{"a", false}, {".", true}, {"b", false}}) {
		t.Fatalf("a dot is literal: %v", got)
	}
}

func TestRenameConversation(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")

	full, fragment := pageBodies(t, f.handler, path+"/rename")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `action="`+path+`/title"`, `name="title"`, `value="Bonjour"`, `maxlength="80"`, "Enregistrer", `href="`+path+`"`, `hx-boost="false"`)
		refuteContains(t, body, `aria-label="Actions sur la conversation"`)
	}
	assertContains(t, pageRequest(t, f.handler, path, false).Body.String(), `aria-label="Actions sur la conversation"`, `href="`+path+`/rename"`, `href="`+path+`/delete"`, `href="`+path+`/export"`)

	if rec := f.post(t, path+"/title", url.Values{"title": {"  Projet   été "}}); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
		t.Fatalf("rename status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if title := f.store.title(conversationIDOf(path)); title != "Projet été" {
		t.Fatalf("title = %q", title)
	}

	for title, want := range map[string]string{
		"   ":                   "Saisissez un titre.",
		strings.Repeat("a", 81): "Saisissez un titre de 80 caractères au plus.",
		"a\x00<b>":              "Saisissez un titre en texte valide.",
	} {
		rec := f.post(t, path+"/title", url.Values{"title": {title}})
		body := rec.Body.String()
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("rename %q status=%d", title, rec.Code)
		}
		assertContains(t, body, want, `aria-invalid="true"`, `aria-describedby="conversation-title-error"`, `role="alert"`)
		refuteContains(t, body, "<b>")
	}
	if title := f.store.title(conversationIDOf(path)); title != "Projet été" {
		t.Fatalf("title after refusals = %q", title)
	}

	req := httptest.NewRequest(http.MethodPost, "http://demo.localhost"+path+"/title", strings.NewReader("title=%zz"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(session())
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), strings.ReplaceAll(formUnreadable, "'", "&#39;")) {
		t.Fatalf("unreadable rename status=%d", rec.Code)
	}
}

func TestDeleteConversation(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour <i>toi</i>")

	full, fragment := pageBodies(t, f.handler, path+"/delete")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `role="alertdialog"`, "Supprimer « Bonjour &lt;i&gt;toi&lt;/i&gt; » ?", `action="`+path+`/delete"`, "data-delete-form", `href="`+path+`"`)
	}
	if f.store.title(conversationIDOf(path)) == "" {
		t.Fatal("the confirmation deleted the conversation")
	}
	// chat.js posts the deferred deletion with HX-Request and needs a 204: a
	// redirect, as to sign in again, is no deletion.
	deferred := func(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://demo.localhost"+path+"/delete", nil)
		req.Header.Set("HX-Request", "true")
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := deferred(path); rec.Code != http.StatusSeeOther {
		t.Fatalf("deferred delete without a session status=%d", rec.Code)
	}
	if f.store.title(conversationIDOf(path)) == "" {
		t.Fatal("a deletion without a session deleted the conversation")
	}
	other := f.start(t, "Autre")
	if rec := deferred(other, session()); rec.Code != http.StatusNoContent || f.store.title(conversationIDOf(other)) != "" {
		t.Fatalf("deferred delete status=%d", rec.Code)
	}
	if rec := deferred(other, session()); rec.Code != http.StatusNotFound {
		t.Fatalf("deferred delete of a deleted conversation status=%d", rec.Code)
	}

	if rec := f.post(t, path+"/delete", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/o/main/chat" {
		t.Fatalf("delete status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if f.store.title(conversationIDOf(path)) != "" {
		t.Fatal("the conversation is still stored")
	}
	if rec := pageRequest(t, f.handler, path, false); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted conversation status=%d", rec.Code)
	}
	refuteContains(t, pageRequest(t, f.handler, "/o/main/chat", false).Body.String(), path)
}

func TestExportConversationAsMarkdown(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, `Plan "voyage"/2026 : été`)
	f.store.mu.Lock()
	stored := f.store.conversations[0]
	stored.messages = append(stored.messages,
		chatdomain.Message{ID: 10, Role: chatdomain.RoleUser, Status: chatdomain.StatusComplete, Content: "Et ensuite ?"},
		chatdomain.Message{ID: 11, Role: chatdomain.RoleAssistant, Status: chatdomain.StatusStopped, Content: "Une partie"},
		chatdomain.Message{ID: 12, Role: chatdomain.RoleUser, Status: chatdomain.StatusComplete, Content: "Encore ?"},
		chatdomain.Message{ID: 13, Role: chatdomain.RoleAssistant, Status: chatdomain.StatusFailed, Failure: chatdomain.FailureRateLimited},
	)
	f.store.mu.Unlock()

	rec := pageRequest(t, f.handler, path+"/export", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("export status=%d", rec.Code)
	}
	header := rec.Header()
	if header.Get("Content-Type") != "text/markdown; charset=utf-8" || header.Get("Cache-Control") != "no-store" ||
		header.Get("Content-Disposition") != `attachment; filename*=utf-8''Plan%20voyage2026%20%C3%A9t%C3%A9.md` {
		t.Fatalf("export headers = %v", header)
	}
	want := "# Plan \"voyage\"/2026 : été\n\n" +
		"**Vous :**\n\nPlan \"voyage\"/2026 : été\n\n" +
		"**Small :**\n\nBonjour, que puis-je faire ?\n\n" +
		"**Vous :**\n\nEt ensuite ?\n\n" +
		"**Small :**\n\nUne partie\n\n> Génération interrompue : la réponse est partielle.\n\n" +
		"**Vous :**\n\nEncore ?\n\n" +
		"**Small :**\n\n> Quota ou limite de débit atteint\n"
	if body := rec.Body.String(); body != want {
		t.Fatalf("export body =\n%s\nwant\n%s", body, want)
	}
}

func TestExportFileNameKeepsSafeCharacters(t *testing.T) {
	for title, want := range map[string]string{
		"Budget 2026":      "Budget 2026.md",
		`a/b\c:"d"*?<>|`:   "abcd.md",
		"Réunion d'équipe": "Réunion déquipe.md",
		"../../etc/passwd": "etcpasswd.md",
		"***":              "conversation.md",
		"  snake_case-x  ": "snake_case-x.md",
	} {
		if got := exportFileName(title); got != want {
			t.Errorf("exportFileName(%q) = %q, want %q", title, got, want)
		}
	}
}

// Every history route is private to the member and needs the chat.
func TestHistoryRoutesArePrivate(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	f.store.mu.Lock()
	f.store.conversations[0].owner.UserID = "someone-else"
	f.store.mu.Unlock()
	for _, rec := range []*httptest.ResponseRecorder{
		pageRequest(t, f.handler, path+"/rename", false),
		pageRequest(t, f.handler, path+"/delete", false),
		pageRequest(t, f.handler, path+"/export", false),
		f.post(t, path+"/title", url.Values{"title": {"Volé"}}),
		f.post(t, path+"/delete", nil),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("status=%d", rec.Code)
		}
	}
	if f.store.title(conversationIDOf(path)) != "Bonjour" {
		t.Fatal("a stranger changed the conversation")
	}
	if rec := request(t, f.handler, http.MethodGet, "http://demo.localhost/o/main/chat/search?q=a", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("anonymous search status=%d", rec.Code)
	}
}

// A reply action whose form cannot be read is refused before it runs.
func TestReplyActionWithAnUnreadableFormIsRefused(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("http://demo.localhost%s/replies/%d/regenerate", path, replyID), strings.NewReader("message=%zz"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(session())
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), strings.ReplaceAll(formUnreadable, "'", "&#39;")) {
		t.Fatalf("status=%d", rec.Code)
	}
	if f.store.pending(conversationIDOf(path)) {
		t.Fatal("the reply was regenerated")
	}
}
