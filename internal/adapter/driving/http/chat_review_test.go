package httpadapter

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// reviewPseudonymizer replaces "Jean" with a pseudonym.
type reviewPseudonymizer struct{}

const pseudonymOfJean = "⟦PERSON_1_a1b2c3⟧"

func (reviewPseudonymizer) Pseudonymize(_ context.Context, _ []chatdomain.PluginStep, _ string, session []byte, text string) (chatdomain.Pseudonymized, error) {
	result := chatdomain.Pseudonymized{Text: strings.ReplaceAll(text, "Jean", pseudonymOfJean), Session: session}
	if result.Text != text {
		result.Replacements = []chatdomain.Replacement{{Kind: chatdomain.ReplacementPerson, Original: "Jean", Replacement: pseudonymOfJean}}
	}
	return result, nil
}

func (reviewPseudonymizer) Check([]byte) error { return nil }

func (x *fakeXolo) completions() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.requests)
}

// newReviewFixture pseudonymizes the messages to acme/small.
func newReviewFixture(t *testing.T) chatFixture {
	t.Helper()
	return newChatFixtureWithPreview(t, fakeProfiles{"acme/small": pseudonymizing, "acme/large": {Exact: true}}, reviewPseudonymizer{})
}

// hold starts a conversation whose first message is held and returns its
// path.
func (f chatFixture) hold(t *testing.T, message string) string {
	t.Helper()
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/small"}, "message": {message}})
	return sentLocation(t, rec)
}

func (f chatFixture) heldMessage(t *testing.T, path string) chatdomain.Message {
	t.Helper()
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	for _, stored := range f.store.conversations {
		if strings.HasSuffix(path, stored.conversation.ID) {
			last := stored.messages[len(stored.messages)-1]
			if last.Status != chatdomain.StatusReview {
				t.Fatalf("last message of %s = %+v, want a held one", path, last)
			}
			return last
		}
	}
	t.Fatalf("no conversation at %s", path)
	return chatdomain.Message{}
}

func TestAHeldMessageIsReviewedBeforeItIsSent(t *testing.T) {
	f := newReviewFixture(t)
	path := f.hold(t, "Bonjour, je suis Jean")
	held := f.heldMessage(t, path)
	actions := path + "/messages/" + strconv.FormatInt(held.ID, 10)

	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			"Vérifiez votre message avant l&#39;envoi",
			"La passerelle est configurée pour remplacer 1 valeur personnelle de ce message avant de le transmettre à Small.",
			`<ul aria-label="Valeurs détectées par type"`, ">1 personne</span>",
			"Tel que vous l&#39;avez écrit", "Version pseudonymisée",
			`data-review-tabs hidden`, `data-review-tab="pseudonymized"`, `data-review-pane="written"`, `data-review-pane="pseudonymized"`,
			`<mark data-pseudonym="`+pseudonymOfJean+`" title="Personne" class="rounded-[3px] bg-highlight`, "underline decoration-warning", ">Jean</mark>",
			`<code data-pseudonym="`+pseudonymOfJean+`" title="Personne" class="rounded-[4px] bg-brand-soft px-1 font-mono`,
			`⟦PERSON_1<span class="text-muted-foreground">_a1b2c3⟧</span></code>`,
			"max-h-[260px] overflow-y-auto", `data-review-title`, `tabindex="-1"`,
			"Valeurs détectées", ">Afficher</span>", ">Masquer</span>",
			`<section aria-label="Personne"`, `<li data-pseudonym="`+pseudonymOfJean+`"`, ", remplacée par ", `title="`+pseudonymOfJean+`"`, ">PERSON_1</code>",
			"Envoyé, le message part tel que vous l&#39;avez écrit : la passerelle remplace elle-même ces valeurs. Pour en retirer une vous-même, modifiez le message.",
			`<footer class="sticky bottom-0`, "max-md:h-11 max-md:w-full",
			`action="`+actions+`/confirm"`, `action="`+actions+`/edit"`,
			"Votre message attend votre vérification : envoyez-le ou modifiez-le pour écrire.",
		)
		refuteContains(t, body, "Génération en cours", `sse-connect=`, "bg-warning-soft p-", "Comparez les deux versions", "devient")
		// The card is neutral: amber only marks its icon, and the actions
		// come after the explanation, edit first and send nearest the thumb.
		card := body[strings.Index(body, "data-review>"):]
		if edit, send := strings.Index(card, "Modifier le message"), strings.Index(card, "Envoyer le message"); edit < 0 || send < edit {
			t.Error("the review actions are out of order")
		}
	}
	if !strings.Contains(full, "disabled") {
		t.Error("the composer is not disabled while a message is held")
	}
	if f.xolo.completions() != 0 {
		t.Fatal("a held message reached the gateway")
	}

	rec := f.post(t, path+"/messages", url.Values{"message": {"Autre chose"}})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Un message attend votre vérification.") || !strings.Contains(rec.Body.String(), ">Autre chose</textarea>") {
		t.Errorf("send while held status=%d", rec.Code)
	}

	rec = f.post(t, actions+"/confirm", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
		t.Fatalf("confirm status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	f.settle(t, path)
	if !strings.Contains(f.xolo.lastRequest(), "Bonjour, je suis Jean") || strings.Contains(f.xolo.lastRequest(), pseudonymOfJean) {
		t.Errorf("the gateway received %q, want the message as typed", f.xolo.lastRequest())
	}
	body := pageRequest(t, f.handler, path, false).Body.String()
	assertContains(t, body, "1 valeur détectée par l&#39;aperçu de pseudonymisation", "Bonjour, que puis-je faire ?",
		"data-sent-replacements", `<div role="group" aria-label="Valeurs détectées dans votre message"`, ">Jean</span>", ">PERSON_1</code>")
	refuteContains(t, body, "Vérifiez votre message avant", "attend votre vérification")
	if fragment := pageRequest(t, f.handler, path, true).Body.String(); !strings.Contains(fragment, "data-sent-replacements") {
		t.Error("the fragment misses the replacements of the sent message")
	}

	if rec := f.post(t, actions+"/confirm", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
		t.Errorf("second confirm status=%d location=%q, want back to the conversation", rec.Code, rec.Header().Get("Location"))
	}
}

func TestAHeldFirstMessageIsGivenBackWithItsModel(t *testing.T) {
	f := newReviewFixture(t)
	path := f.hold(t, "Je suis Jean")
	held := f.heldMessage(t, path)

	rec := f.htmxPost(t, path+"/messages/"+strconv.FormatInt(held.ID, 10)+"/edit", nil)
	// The conversation is gone: htmx shows the new one at its own address.
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Replace-Url") != "/o/main/chat" || rec.Header().Get("HX-Push-Url") != "" {
		t.Fatalf("edit status=%d headers=%v", rec.Code, rec.Header())
	}
	assertContains(t, rec.Body.String(), "Nouvelle conversation", ">Je suis Jean</textarea>", `value="acme/small" selected>Small</option>`)
	if rec := pageRequest(t, f.handler, path, false); rec.Code != http.StatusNotFound {
		t.Errorf("withdrawn conversation status=%d, want it gone", rec.Code)
	}
	if f.xolo.completions() != 0 {
		t.Error("a withdrawn message reached the gateway")
	}
}

func TestAHeldMessageIsGivenBackInItsConversation(t *testing.T) {
	f := newReviewFixture(t)
	path := f.start(t, "Bonjour")
	rec := f.post(t, path+"/messages", url.Values{"message": {"Et Jean ?"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("send status=%d", rec.Code)
	}
	held := f.heldMessage(t, path)

	exported := pageRequest(t, f.handler, path+"/export", false).Body.String()
	if strings.Contains(exported, "Et Jean ?") {
		t.Error("the export holds the message waiting for its review")
	}

	rec = f.post(t, path+"/messages/"+strconv.FormatInt(held.ID, 10)+"/edit", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("edit status=%d", rec.Code)
	}
	body := rec.Body.String()
	assertContains(t, body, ">Et Jean ?</textarea>", "Bonjour, que puis-je faire ?")
	refuteContains(t, body, "Vérifiez votre message avant", "attend votre vérification")
	if rec := f.post(t, path+"/messages/"+strconv.FormatInt(held.ID, 10)+"/edit", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
		t.Errorf("second edit status=%d, want back to the conversation", rec.Code)
	}
}

// A message to another model is previewed with that model's rules, given
// back with it, and sent to it once confirmed.
func TestAHeldMessageKeepsTheModelItIsAddressedTo(t *testing.T) {
	f := newReviewFixture(t)
	rec := f.post(t, "/o/main/chat", url.Values{"model": {"acme/large"}, "message": {"Bonjour, je suis Jean"}})
	path := sentLocation(t, rec)
	f.settle(t, path)

	if rec := f.post(t, path+"/messages", url.Values{"model": {"acme/small"}, "message": {"Et Jean ?"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("send status=%d", rec.Code)
	}
	held := f.heldMessage(t, path)
	if held.Model != "acme/small" {
		t.Fatalf("held message model = %q, want acme/small", held.Model)
	}
	assertContains(t, pageRequest(t, f.handler, path, false).Body.String(), "avant de le transmettre à Small.")

	rec = f.post(t, path+"/messages/"+strconv.FormatInt(held.ID, 10)+"/edit", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("edit status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), ">Et Jean ?</textarea>", `value="acme/small" selected>Small</option>`, `data-switch-from="acme/large" class=`)

	if rec := f.post(t, path+"/messages", url.Values{"model": {"acme/small"}, "message": {"Et Jean ?"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("send again status=%d", rec.Code)
	}
	held = f.heldMessage(t, path)
	if rec := f.post(t, path+"/messages/"+strconv.FormatInt(held.ID, 10)+"/confirm", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("confirm status=%d", rec.Code)
	}
	f.settle(t, path)
	if last := f.xolo.lastRequest(); !strings.Contains(last, `"model":"acme/small"`) || !strings.Contains(last, `"content":"Et Jean ?"`) {
		t.Fatalf("request = %s, want the message as typed for acme/small", last)
	}
}

func TestReviewActionsRefuseAnUnknownMessage(t *testing.T) {
	f := newReviewFixture(t)
	path := f.hold(t, "Je suis Jean")
	for _, action := range []string{"/messages/abc/confirm", "/messages/0/edit"} {
		if rec := f.post(t, path+action, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s status=%d, want not found", action, rec.Code)
		}
	}
	if rec := f.post(t, "/o/main/chat/00000000-0000-0000-0000-000000000099/messages/1/confirm", nil); rec.Code != http.StatusNotFound {
		t.Errorf("confirm in another conversation status=%d, want not found", rec.Code)
	}
}

func TestTheStreamOfAReplyRendersANewerHeldMessageWithItsActions(t *testing.T) {
	// Another tab sent a message held for review after the reply: the reply's
	// stream ends with the conversation from the reply on, review included.
	f := newReviewFixture(t)
	path := f.start(t, "Bonjour")
	if rec := f.post(t, path+"/messages", url.Values{"message": {"Et Jean ?"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("send status=%d", rec.Code)
	}
	held := f.heldMessage(t, path)
	actions := path + "/messages/" + strconv.FormatInt(held.ID, 10)
	events := f.streamEvents(t, path+"/replies/"+strconv.FormatInt(held.ID-1, 10)+"/stream", "done")
	done := events[len(events)-1]
	assertContains(t, done, "Bonjour, que puis-je faire ?", "Vérifiez votre message avant l&#39;envoi", `action="`+actions+`/confirm"`, `action="`+actions+`/edit"`)
	refuteContains(t, done, `action="/confirm"`, `action="/edit"`)
}
