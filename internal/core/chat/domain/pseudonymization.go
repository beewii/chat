package domain

import (
	"regexp"
	"sort"
	"strings"
)

// ReplacementKind names the category of a sensitive value detected in a
// text.
type ReplacementKind string

const (
	ReplacementPerson       ReplacementKind = "person"
	ReplacementLocation     ReplacementKind = "location"
	ReplacementOrganization ReplacementKind = "organization"
	// ReplacementOther covers the named entities of no other kind, such as
	// events or works, which the gateway replaces unless it skips them.
	ReplacementOther ReplacementKind = "other"
	ReplacementEmail ReplacementKind = "email"
	ReplacementPhone ReplacementKind = "phone"
	ReplacementIBAN  ReplacementKind = "iban"
	// ReplacementCompanyID covers French SIREN and SIRET numbers.
	ReplacementCompanyID ReplacementKind = "company_id"
	ReplacementIPAddress ReplacementKind = "ip_address"
	// ReplacementCode covers file, case or account numbers; ReplacementDemographic
	// traits such as an age, an origin or a profession; ReplacementDatetime
	// dates and times; ReplacementQuantity quantities and amounts. Only the
	// gateway's indecis engine finds them.
	ReplacementCode        ReplacementKind = "code"
	ReplacementDemographic ReplacementKind = "demographic"
	ReplacementDatetime    ReplacementKind = "datetime"
	ReplacementQuantity    ReplacementKind = "quantity"
	// ReplacementSecret covers API keys, tokens and passwords. Their value is
	// never kept.
	ReplacementSecret ReplacementKind = "secret"
)

// Replacement pairs an original value with the pseudonym the preview shows
// instead. Original is empty for a secret.
type Replacement struct {
	Kind        ReplacementKind
	Original    string
	Replacement string
}

// Pseudonymized is the preview of a pseudonymized text. Replacements are
// distinct and ordered by their first appearance in Text. Session is the
// opaque state that keeps pseudonyms consistent across the texts of one
// message.
type Pseudonymized struct {
	Text         string
	Replacements []Replacement
	Session      []byte
}

// MaxDetectionSample bounds the text the gateway detects a conversation's
// language on.
const MaxDetectionSample = 4000

// DetectionSample is the text the gateway's pseudonymizer detects the
// language of a request on, as xolo/plugins/pseudonymizer/language.go builds
// it: the member turns, oldest first, trimmed and one per line, up to
// MaxDetectionSample bytes; the other turns only when no member turn has
// text.
func DetectionSample(turns []Turn) string {
	var sample strings.Builder
	add := func(text string) bool {
		text = strings.TrimSpace(text)
		if text == "" {
			return true
		}
		remaining := MaxDetectionSample - sample.Len()
		if remaining <= 0 {
			return false
		}
		if sample.Len() > 0 {
			sample.WriteByte('\n')
			remaining--
		}
		if len(text) > remaining {
			text = strings.ToValidUTF8(text[:remaining], "")
		}
		sample.WriteString(text)
		return sample.Len() < MaxDetectionSample
	}
	for _, member := range []bool{true, false} {
		for _, turn := range turns {
			if (turn.Role == RoleUser) == member && !add(turn.Content) {
				return sample.String()
			}
		}
		if sample.Len() > 0 {
			break
		}
	}
	return sample.String()
}

// Span locates one pseudonym, or one original value, in a text, by byte
// offsets.
type Span struct {
	Start, End  int
	Replacement Replacement
}

// Pseudonyms finds the pseudonyms of a set of replacements, and their original
// values, in texts. Its zero value and nil find none.
type Pseudonyms struct {
	pattern     *regexp.Regexp
	byPseudonym map[string]Replacement
	originals   *regexp.Regexp
	byOriginal  map[string]Replacement
}

// NewPseudonyms prepares the search of the pseudonyms of replacements and of
// their original values; when two replacements share a pseudonym, or an
// original value regardless of case, the later one wins.
func NewPseudonyms(replacements []Replacement) *Pseudonyms {
	p := &Pseudonyms{
		byPseudonym: make(map[string]Replacement, len(replacements)),
		byOriginal:  make(map[string]Replacement, len(replacements)),
	}
	for _, replacement := range replacements {
		if replacement.Replacement != "" {
			p.byPseudonym[replacement.Replacement] = replacement
		}
		if replacement.Original != "" {
			p.byOriginal[strings.ToLower(replacement.Original)] = replacement
		}
	}
	p.pattern = alternation(p.byPseudonym, "")
	p.originals = alternation(p.byOriginal, "(?i)")
	return p
}

// alternation matches any key of values, longest first so that a value wins
// over a shorter one it starts with; nil without keys.
func alternation(values map[string]Replacement, flags string) *regexp.Regexp {
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	for i, key := range keys {
		keys[i] = regexp.QuoteMeta(key)
	}
	return regexp.MustCompile(flags + strings.Join(keys, "|"))
}

// Spans locates the pseudonyms in text, in order and without overlap.
func (p *Pseudonyms) Spans(text string) []Span {
	if p == nil {
		return nil
	}
	return find(p.pattern, text, func(match string) (Replacement, bool) {
		replacement, ok := p.byPseudonym[match]
		return replacement, ok
	})
}

// Originals locates the original values in text, whatever their case, in
// order and without overlap. A secret, whose value is not kept, is not found.
func (p *Pseudonyms) Originals(text string) []Span {
	if p == nil {
		return nil
	}
	return find(p.originals, text, func(match string) (Replacement, bool) {
		replacement, ok := p.byOriginal[strings.ToLower(match)]
		return replacement, ok
	})
}

func find(pattern *regexp.Regexp, text string, lookup func(string) (Replacement, bool)) []Span {
	if pattern == nil {
		return nil
	}
	var spans []Span
	for _, match := range pattern.FindAllStringIndex(text, -1) {
		if replacement, ok := lookup(text[match[0]:match[1]]); ok {
			spans = append(spans, Span{Start: match[0], End: match[1], Replacement: replacement})
		}
	}
	return spans
}
