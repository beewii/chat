package components

import (
	"fmt"
	"strings"
	"testing"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

func TestReviewSummaryNamesTheModelAndTheKinds(t *testing.T) {
	if got := reviewSummary(2, "Mistral Large"); got != "La passerelle est configurée pour remplacer 2 valeurs personnelles de ce message avant de le transmettre à Mistral Large." {
		t.Errorf("reviewSummary = %q", got)
	}
	if got := reviewSummary(1, ""); !strings.HasSuffix(got, "1 valeur personnelle de ce message avant de le transmettre au modèle.") {
		t.Errorf("reviewSummary without a model = %q", got)
	}
	replacements := []chatdomain.Replacement{
		{Kind: chatdomain.ReplacementEmail}, {Kind: chatdomain.ReplacementPerson}, {Kind: chatdomain.ReplacementPerson},
		{Kind: chatdomain.ReplacementLocation}, {Kind: chatdomain.ReplacementIBAN}, {Kind: "vehicle"},
	}
	if got, want := fmt.Sprint(kindCounts(replacements)), "[2 personnes 1 lieu 1 autre entité 1 adresse e-mail 1 IBAN]"; got != want {
		t.Errorf("kindCounts = %s, want %s", got, want)
	}
}

func TestPseudonymPartsDimTheSessionSuffix(t *testing.T) {
	for pseudonym, want := range map[string][2]string{
		"⟦PERSON_1_4f2a9c⟧":    {"⟦PERSON_1", "_4f2a9c⟧"},
		"⟦API_KEY_REDACTED⟧":   {"⟦API_KEY_REDACTED⟧", ""},
		"⟦ORGANIZATION_12_ab⟧": {"⟦ORGANIZATION_12", "_ab⟧"},
		"plain":                {"plain", ""},
	} {
		if head, suffix := pseudonymParts(pseudonym); head != want[0] || suffix != want[1] {
			t.Errorf("pseudonymParts(%q) = %q, %q", pseudonym, head, suffix)
		}
	}
}

func TestReplacementValuesFoldPastTwelve(t *testing.T) {
	var replacements []chatdomain.Replacement
	for i := 1; i <= 14; i++ {
		replacements = append(replacements, chatdomain.Replacement{Kind: chatdomain.ReplacementPerson, Original: fmt.Sprintf("Personne %d", i), Replacement: fmt.Sprintf("⟦PERSON_%d_ab⟧", i)})
	}
	html := render(t, ReplacementValues(replacements, "Valeurs détectées"))
	first, rest, ok := strings.Cut(html, "<details")
	if !ok {
		t.Fatalf("no folded rest: %s", html)
	}
	assertHTML(t, first, ">Personne 12</td>")
	refuteHTML(t, first, ">Personne 13</td>")
	assertHTML(t, rest, "Afficher les 2 autres valeurs", ">Personne 13</td>", ">Personne 14</td>", `aria-label="Valeurs détectées, suite"`)

	one := render(t, ReplacementValues(replacements[:13], "Valeurs détectées"))
	assertHTML(t, one, "Afficher l&#39;autre valeur")
	refuteHTML(t, render(t, ReplacementValues(replacements[:12], "Valeurs détectées")), "<details")
}

func TestReviewCardFoldsDocumentsAndMasksSecrets(t *testing.T) {
	m := chatdomain.Message{ID: 7, Role: chatdomain.RoleUser, Status: chatdomain.StatusReview,
		Content: "Jean utilise la clé sk-123.", Preview: "⟦PERSON_1_ab⟧ utilise la clé ⟦API_KEY_REDACTED⟧.",
		Documents: []chatdomain.Document{{Name: "notes.txt", Format: chatdomain.DocumentText, SizeBytes: 2048, Text: "Jean à Lyon", Preview: "⟦PERSON_1_ab⟧ à ⟦LOCATION_1_ab⟧"}},
		Replacements: []chatdomain.Replacement{
			{Kind: chatdomain.ReplacementPerson, Original: "Jean", Replacement: "⟦PERSON_1_ab⟧"},
			{Kind: chatdomain.ReplacementSecret, Replacement: "⟦API_KEY_REDACTED⟧"},
			{Kind: chatdomain.ReplacementLocation, Original: "Lyon", Replacement: "⟦LOCATION_1_ab⟧"},
		},
	}
	html := render(t, ReviewCard(m, MessageView{ModelLabel: "Large", MessagePath: "/o/main/chat/c/messages/7"}))
	assertHTML(t, html,
		"avant de le transmettre à Large.", ">1 personne</span>", ">1 lieu</span>", ">1 secret</span>",
		`<details class="group rounded-xl border border-border">`, "Document « notes.txt »", "2 valeurs remplacées", "Tel que vous l&#39;avez joint",
		"Valeur masquée", `⟦API_KEY_REDACTED⟧<span class="text-muted-foreground"></span>`,
		`action="/o/main/chat/c/messages/7/confirm"`, `action="/o/main/chat/c/messages/7/edit"`,
	)
	// A secret's value is never kept, so nothing marks it in the text.
	refuteHTML(t, html, ">sk-123</mark>", `data-pseudonym="⟦API_KEY_REDACTED⟧" title="Secret" class="rounded-[3px]`)
}
