package components

import (
	"context"
	"fmt"
	"strings"
	"testing"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

func TestReviewSummaryNamesTheModelAndTheKinds(t *testing.T) {
	if got := reviewSummary(context.Background(), 2, "Mistral Large"); got != "La passerelle est configurée pour remplacer 2 valeurs personnelles de ce message avant de le transmettre à Mistral Large." {
		t.Errorf("reviewSummary = %q", got)
	}
	if got := reviewSummary(context.Background(), 1, ""); !strings.HasSuffix(got, "1 valeur personnelle de ce message avant de le transmettre au modèle.") {
		t.Errorf("reviewSummary without a model = %q", got)
	}
	replacements := []chatdomain.Replacement{
		{Kind: chatdomain.ReplacementEmail}, {Kind: chatdomain.ReplacementPerson}, {Kind: chatdomain.ReplacementPerson},
		{Kind: chatdomain.ReplacementLocation}, {Kind: chatdomain.ReplacementIBAN}, {Kind: "vehicle"},
	}
	if got, want := fmt.Sprint(kindCounts(context.Background(), replacements)), "[2 personnes 1 lieu 1 autre entité 1 adresse e-mail 1 IBAN]"; got != want {
		t.Errorf("kindCounts = %s, want %s", got, want)
	}
	indecis := []chatdomain.Replacement{
		{Kind: chatdomain.ReplacementQuantity}, {Kind: chatdomain.ReplacementDemographic}, {Kind: chatdomain.ReplacementDemographic},
		{Kind: chatdomain.ReplacementCode}, {Kind: chatdomain.ReplacementDatetime},
	}
	if got, want := fmt.Sprint(kindCounts(context.Background(), indecis)), "[1 identifiant ou numéro 2 caractéristiques personnelles 1 date ou heure 1 quantité ou montant]"; got != want {
		t.Errorf("kindCounts of the indecis kinds = %s, want %s", got, want)
	}
	if got := ReplacementKindLabel(context.Background(), chatdomain.ReplacementDemographic); got != "Caractéristique personnelle" {
		t.Errorf("ReplacementKindLabel(demographic) = %q", got)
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

func TestReplacementValuesGroupByKindAndFoldLongGroups(t *testing.T) {
	var replacements []chatdomain.Replacement
	for i := 1; i <= 9; i++ {
		replacements = append(replacements, chatdomain.Replacement{Kind: chatdomain.ReplacementLocation, Original: fmt.Sprintf("Lieu %d", i), Replacement: fmt.Sprintf("⟦LOCATION_%d_ab⟧", i)})
	}
	replacements = append(replacements,
		chatdomain.Replacement{Kind: chatdomain.ReplacementPerson, Original: "Jean", Replacement: "⟦PERSON_1_ab⟧"},
		chatdomain.Replacement{Kind: chatdomain.ReplacementPerson, Original: "Benjamin", Replacement: "⟦PERSON_1_cd⟧"},
		chatdomain.Replacement{Kind: "vehicle", Original: "AB-123-CD", Replacement: "⟦VEHICLE_1_ab⟧"},
	)
	html := render(t, ReplacementValues(replacements, "Valeurs détectées"))
	// Kinds in the review's order, each counted.
	people, places, other := strings.Index(html, `aria-label="Personnes"`), strings.Index(html, `aria-label="Lieux"`), strings.Index(html, `aria-label="Autre entité"`)
	if people < 0 || places < people || other < places {
		t.Fatalf("groups out of order: %s", html)
	}
	assertHTML(t, html, "· 2", "· 9", "· 1", ">LOCATION_1</code>", ">VEHICLE_1</code>",
		// Two pseudonyms of the same short name keep their suffix apart.
		">PERSON_1_ab</code>", ">PERSON_1_cd</code>")
	shown, folded, ok := strings.Cut(html[places:], "<details")
	if !ok {
		t.Fatalf("a long group does not fold: %s", html)
	}
	assertHTML(t, shown, ">Lieu 5</span>")
	refuteHTML(t, shown, ">Lieu 6</span>")
	assertHTML(t, folded, "Afficher les 4 autres", ">Lieu 9</span>")

	// Two or three more values show at once.
	short := render(t, ReplacementValues(replacements[2:9], "Valeurs détectées"))
	refuteHTML(t, short, "<details")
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
