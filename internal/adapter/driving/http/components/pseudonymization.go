package components

import (
	"strconv"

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

// reviewSummary introduces the review of a held message.
func reviewSummary(count int) string {
	values := "1 valeur personnelle"
	if count != 1 {
		values = strconv.Itoa(count) + " valeurs personnelles"
	}
	return "La passerelle est configurée pour remplacer " + values + " de ce message avant de le transmettre au modèle. Comparez les deux versions, puis envoyez le message tel que vous l'avez écrit, ou modifiez-le."
}

// segment is a run of text, marked when it is a detected value or its
// pseudonym.
type segment struct {
	Text string
	Mark bool
	Kind chatdomain.ReplacementKind
}

// markedText cuts text at spans, which are in order and do not overlap.
func markedText(text string, spans []chatdomain.Span) []segment {
	var segments []segment
	start := 0
	for _, span := range spans {
		if span.Start > start {
			segments = append(segments, segment{Text: text[start:span.Start]})
		}
		segments = append(segments, segment{Text: text[span.Start:span.End], Mark: true, Kind: span.Replacement.Kind})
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
		return "valeur masquée"
	}
	return replacement.Original
}
