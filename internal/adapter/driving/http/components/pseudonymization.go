package components

import (
	"context"
	"strings"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// kindNames are the message keys naming each kind of value, in the order the
// review counts them: its label, its plural label and its count.
var kindNames = []struct {
	kind                chatdomain.ReplacementKind
	one, many, countKey string
}{
	{chatdomain.ReplacementPerson, "pseudonymization.kind.person", "pseudonymization.kinds.person", "pseudonymization.kind_count.person"},
	{chatdomain.ReplacementOrganization, "pseudonymization.kind.organization", "pseudonymization.kinds.organization", "pseudonymization.kind_count.organization"},
	{chatdomain.ReplacementLocation, "pseudonymization.kind.location", "pseudonymization.kinds.location", "pseudonymization.kind_count.location"},
	{chatdomain.ReplacementOther, "pseudonymization.kind.other", "pseudonymization.kinds.other", "pseudonymization.kind_count.other"},
	{chatdomain.ReplacementEmail, "pseudonymization.kind.email", "pseudonymization.kinds.email", "pseudonymization.kind_count.email"},
	{chatdomain.ReplacementPhone, "pseudonymization.kind.phone", "pseudonymization.kinds.phone", "pseudonymization.kind_count.phone"},
	{chatdomain.ReplacementIBAN, "pseudonymization.kind.iban", "pseudonymization.kinds.iban", "pseudonymization.kind_count.iban"},
	{chatdomain.ReplacementCompanyID, "pseudonymization.kind.company_id", "pseudonymization.kinds.company_id", "pseudonymization.kind_count.company_id"},
	{chatdomain.ReplacementIPAddress, "pseudonymization.kind.ip_address", "pseudonymization.kinds.ip_address", "pseudonymization.kind_count.ip_address"},
	{chatdomain.ReplacementCode, "pseudonymization.kind.code", "pseudonymization.kinds.code", "pseudonymization.kind_count.code"},
	{chatdomain.ReplacementDemographic, "pseudonymization.kind.demographic", "pseudonymization.kinds.demographic", "pseudonymization.kind_count.demographic"},
	{chatdomain.ReplacementDatetime, "pseudonymization.kind.datetime", "pseudonymization.kinds.datetime", "pseudonymization.kind_count.datetime"},
	{chatdomain.ReplacementQuantity, "pseudonymization.kind.quantity", "pseudonymization.kinds.quantity", "pseudonymization.kind_count.quantity"},
	{chatdomain.ReplacementSecret, "pseudonymization.kind.secret", "pseudonymization.kinds.secret", "pseudonymization.kind_count.secret"},
}

// namedKind is the kind a value is counted and grouped under: a kind without
// a name of its own is another entity, as its label says.
func namedKind(kind chatdomain.ReplacementKind) chatdomain.ReplacementKind {
	for _, name := range kindNames {
		if name.kind == kind {
			return kind
		}
	}
	return chatdomain.ReplacementOther
}

// ReplacementKindLabel names the kind of a detected value.
func ReplacementKindLabel(ctx context.Context, kind chatdomain.ReplacementKind) string {
	for _, name := range kindNames {
		if name.kind == kind {
			return t(ctx, name.one)
		}
	}
	return t(ctx, "pseudonymization.kind.other")
}

// DetectedCount says how many values the preview detected.
func DetectedCount(ctx context.Context, count int) string {
	return t(ctx, "pseudonymization.detected_count", count)
}

// reviewSummary introduces the review of a held message sent to model.
func reviewSummary(ctx context.Context, count int, model string) string {
	if model != "" {
		return t(ctx, "pseudonymization.summary.model", count, model)
	}
	return t(ctx, "pseudonymization.summary", count)
}

// kindCounts counts the detected values per kind, such as "2 personnes",
// which keeps the essential in view when the values are folded.
func kindCounts(ctx context.Context, replacements []chatdomain.Replacement) []string {
	counts := make(map[chatdomain.ReplacementKind]int, len(kindNames))
	for _, replacement := range replacements {
		counts[namedKind(replacement.Kind)]++
	}
	var labels []string
	for _, name := range kindNames {
		if count := counts[name.kind]; count > 0 {
			labels = append(labels, t(ctx, name.countKey, count))
		}
	}
	return labels
}

// replacedCount says how many values of a document the preview replaces.
func replacedCount(ctx context.Context, count int) string {
	if count == 0 {
		return t(ctx, "pseudonymization.replaced_none")
	}
	return t(ctx, "pseudonymization.replaced_count", count)
}

// distinctReplacements counts the values the spans of a text replace.
func distinctReplacements(spans []chatdomain.Span) int {
	seen := make(map[string]bool, len(spans))
	for _, span := range spans {
		seen[span.Replacement.Replacement] = true
	}
	return len(seen)
}

// shownReplacements is how many values of one kind the list shows before
// the others fold, and foldedReplacements the fewest worth folding: two or
// three more values show at once rather than behind a button.
const (
	shownReplacements  = 5
	foldedReplacements = 3
)

// replacementGroup is the values of one kind the preview detected.
type replacementGroup struct {
	Kind  chatdomain.ReplacementKind
	Label string
	Items []replacementItem
}

// Shown and Folded split the values of a group: the first ones, then those a
// disclosure holds, empty when they are too few to fold.
func (g replacementGroup) Shown() []replacementItem {
	if len(g.Items) < shownReplacements+foldedReplacements {
		return g.Items
	}
	return g.Items[:shownReplacements]
}

func (g replacementGroup) Folded() []replacementItem {
	return g.Items[len(g.Shown()):]
}

// replacementItem is one value and its replacement, named by Tag, the short
// form of its pseudonym: "LOCATION_1" for "⟦LOCATION_1_4f2a9c⟧", with the
// session suffix only when two pseudonyms of the list share the short form.
type replacementItem struct {
	Original  string
	Masked    bool
	Pseudonym string
	Tag       string
}

// groupReplacements groups the values by kind, in the order the review
// counts them, each in order of appearance.
func groupReplacements(ctx context.Context, replacements []chatdomain.Replacement) []replacementGroup {
	heads := make(map[string]int, len(replacements))
	for _, replacement := range replacements {
		head, _ := pseudonymParts(replacement.Replacement)
		heads[head]++
	}
	byKind := make(map[chatdomain.ReplacementKind][]replacementItem, len(kindNames))
	for _, replacement := range replacements {
		kind := namedKind(replacement.Kind)
		head, suffix := pseudonymParts(replacement.Replacement)
		tag := head
		if heads[head] > 1 {
			tag += suffix
		}
		tag = strings.Trim(tag, "⟦⟧")
		byKind[kind] = append(byKind[kind], replacementItem{
			Original:  replacementOriginal(ctx, replacement),
			Masked:    replacement.Original == "",
			Pseudonym: replacement.Replacement,
			Tag:       tag,
		})
	}
	var groups []replacementGroup
	for _, name := range kindNames {
		if items := byKind[name.kind]; len(items) > 0 {
			label := t(ctx, name.many)
			if len(items) == 1 {
				label = t(ctx, name.one)
			}
			groups = append(groups, replacementGroup{Kind: name.kind, Label: label, Items: items})
		}
	}
	return groups
}

// moreReplacements unfolds the values of a group past the first ones.
func moreReplacements(ctx context.Context, count int) string {
	return t(ctx, "pseudonymization.show_more", count)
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
func replacementOriginal(ctx context.Context, replacement chatdomain.Replacement) string {
	if replacement.Original == "" {
		return t(ctx, "pseudonymization.masked_value")
	}
	return replacement.Original
}
