package components

import (
	"strconv"
	"strings"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// ReplacementKindLabel names the kind of a detected value.
func ReplacementKindLabel(kind chatdomain.ReplacementKind) string {
	switch kind {
	case chatdomain.ReplacementPerson:
		return "Personne"
	case chatdomain.ReplacementLocation:
		return "Lieu"
	case chatdomain.ReplacementOrganization:
		return "Organisation"
	case chatdomain.ReplacementEmail:
		return "Adresse e-mail"
	case chatdomain.ReplacementPhone:
		return "Téléphone"
	case chatdomain.ReplacementIBAN:
		return "IBAN"
	case chatdomain.ReplacementCompanyID:
		return "SIREN ou SIRET"
	case chatdomain.ReplacementIPAddress:
		return "Adresse IP"
	case chatdomain.ReplacementSecret:
		return "Secret"
	}
	return "Autre entité"
}

// DetectedCount says how many values the preview detected.
func DetectedCount(count int) string {
	if count == 1 {
		return "1 valeur détectée par l'aperçu de pseudonymisation"
	}
	return strconv.Itoa(count) + " valeurs détectées par l'aperçu de pseudonymisation"
}

// reviewSummary introduces the review of a held message sent to model.
func reviewSummary(count int, model string) string {
	values := "1 valeur personnelle"
	if count != 1 {
		values = strconv.Itoa(count) + " valeurs personnelles"
	}
	recipient := "au modèle"
	if model != "" {
		recipient = "à " + model
	}
	return "La passerelle est configurée pour remplacer " + values + " de ce message avant de le transmettre " + recipient + "."
}

// kindNames are the singular and plural names of each kind of value, in the
// order the review counts them.
var kindNames = []struct {
	kind      chatdomain.ReplacementKind
	one, many string
}{
	{chatdomain.ReplacementPerson, "personne", "personnes"},
	{chatdomain.ReplacementOrganization, "organisation", "organisations"},
	{chatdomain.ReplacementLocation, "lieu", "lieux"},
	{chatdomain.ReplacementOther, "autre entité", "autres entités"},
	{chatdomain.ReplacementEmail, "adresse e-mail", "adresses e-mail"},
	{chatdomain.ReplacementPhone, "téléphone", "téléphones"},
	{chatdomain.ReplacementIBAN, "IBAN", "IBAN"},
	{chatdomain.ReplacementCompanyID, "SIREN ou SIRET", "SIREN ou SIRET"},
	{chatdomain.ReplacementIPAddress, "adresse IP", "adresses IP"},
	{chatdomain.ReplacementSecret, "secret", "secrets"},
}

// kindCounts counts the detected values per kind, such as "2 personnes",
// which keeps the essential in view when the values are folded.
func kindCounts(replacements []chatdomain.Replacement) []string {
	counts := make(map[chatdomain.ReplacementKind]int, len(kindNames))
	for _, replacement := range replacements {
		counts[replacement.Kind]++
	}
	// A kind without a name of its own is another entity, as its label says.
	for kind, count := range counts {
		if ReplacementKindLabel(kind) == "Autre entité" && kind != chatdomain.ReplacementOther {
			counts[chatdomain.ReplacementOther] += count
		}
	}
	var labels []string
	for _, name := range kindNames {
		switch count := counts[name.kind]; {
		case count == 1:
			labels = append(labels, "1 "+name.one)
		case count > 1:
			labels = append(labels, strconv.Itoa(count)+" "+name.many)
		}
	}
	return labels
}

// replacedCount says how many values of a document the preview replaces.
func replacedCount(count int) string {
	switch count {
	case 0:
		return "aucune valeur remplacée"
	case 1:
		return "1 valeur remplacée"
	}
	return strconv.Itoa(count) + " valeurs remplacées"
}

// distinctReplacements counts the values the spans of a text replace.
func distinctReplacements(spans []chatdomain.Span) int {
	seen := make(map[string]bool, len(spans))
	for _, span := range spans {
		seen[span.Replacement.Replacement] = true
	}
	return len(seen)
}

// shownReplacements is how many values the review lists before the others
// are folded, so the card keeps a stable height whatever the volume.
const shownReplacements = 12

// moreReplacements unfolds the values past the first ones.
func moreReplacements(count int) string {
	if count == 1 {
		return "Afficher l'autre valeur"
	}
	return "Afficher les " + strconv.Itoa(count) + " autres valeurs"
}

// pseudonymParts splits a pseudonym such as "⟦PERSON_1_4f2a9c⟧" into the part
// that names the value and its session suffix, which the review dims. A
// redacted secret has no suffix.
func pseudonymParts(pseudonym string) (head, suffix string) {
	i := strings.LastIndex(pseudonym, "_")
	if i <= 0 || strings.Contains(pseudonym, "_REDACTED") {
		return pseudonym, ""
	}
	return pseudonym[:i], pseudonym[i:]
}

// segment is a run of text, marked when it is a detected value or its
// pseudonym; Pseudonym links a value to its pseudonym wherever they show.
type segment struct {
	Text      string
	Mark      bool
	Kind      chatdomain.ReplacementKind
	Pseudonym string
}

// markedText cuts text at spans, which are in order and do not overlap.
func markedText(text string, spans []chatdomain.Span) []segment {
	var segments []segment
	start := 0
	for _, span := range spans {
		if span.Start > start {
			segments = append(segments, segment{Text: text[start:span.Start]})
		}
		segments = append(segments, segment{Text: text[span.Start:span.End], Mark: true, Kind: span.Replacement.Kind, Pseudonym: span.Replacement.Replacement})
		start = span.End
	}
	if start < len(text) {
		segments = append(segments, segment{Text: text[start:]})
	}
	return segments
}

// previewOf is the pseudonymized text of a held text, the text itself when
// nothing in it is replaced.
func previewOf(text, preview string) string {
	if preview == "" {
		return text
	}
	return preview
}

// replacementOriginal shows the original value of a replacement; a secret's
// is never kept.
func replacementOriginal(replacement chatdomain.Replacement) string {
	if replacement.Original == "" {
		return "Valeur masquée"
	}
	return replacement.Original
}
