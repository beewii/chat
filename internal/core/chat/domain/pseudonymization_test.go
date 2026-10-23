package domain

import (
	"reflect"
	"strings"
	"testing"
)

func TestHistorySendsTheOriginalTextsWithoutTheHeldMessage(t *testing.T) {
	turns := History([]Message{
		{Role: RoleUser, Content: "Je suis Jean", Status: StatusComplete, Replacements: []Replacement{{Kind: ReplacementPerson, Original: "Jean", Replacement: "⟦PERSON_1_a⟧"}},
			Documents: []Document{{Format: DocumentText, Text: "Jean Dupont", Preview: ""}}},
		{Role: RoleAssistant, Content: "Bonjour Jean", Status: StatusComplete},
		{Role: RoleUser, Content: "Paul est là", Preview: "⟦PERSON_2_a⟧ est là", Status: StatusReview},
	})
	want := []Turn{
		{Role: RoleUser, Content: "Je suis Jean\n\n<document index=\"1\" format=\"txt\">\nJean Dupont\n</document>"},
		{Role: RoleAssistant, Content: "Bonjour Jean"},
	}
	if !reflect.DeepEqual(turns, want) {
		t.Fatalf("History() = %+v, want %+v", turns, want)
	}
}

func TestPseudonymsLocatePseudonymsAndOriginals(t *testing.T) {
	jean := Replacement{Kind: ReplacementPerson, Original: "Jean", Replacement: "⟦PERSON_1_a⟧"}
	full := Replacement{Kind: ReplacementPerson, Original: "Jean Dupont", Replacement: "⟦PERSON_2_a⟧"}
	secret := Replacement{Kind: ReplacementSecret, Replacement: "⟦API_KEY_REDACTED⟧"}
	pseudonyms := NewPseudonyms([]Replacement{jean, full, secret})

	preview := "⟦API_KEY_REDACTED⟧ pour ⟦PERSON_2_a⟧ et [PERSON_1_a]"
	want := []Span{
		{Start: 0, End: len("⟦API_KEY_REDACTED⟧"), Replacement: secret},
		{Start: len("⟦API_KEY_REDACTED⟧ pour "), End: len("⟦API_KEY_REDACTED⟧ pour ⟦PERSON_2_a⟧"), Replacement: full},
	}
	if got := pseudonyms.Spans(preview); !reflect.DeepEqual(got, want) {
		t.Errorf("Spans() = %+v, want %+v", got, want)
	}

	original := "JEAN DUPONT, puis Jean, et sk-1234"
	want = []Span{
		{Start: 0, End: len("JEAN DUPONT"), Replacement: full},
		{Start: len("JEAN DUPONT, puis "), End: len("JEAN DUPONT, puis Jean"), Replacement: jean},
	}
	if got := pseudonyms.Originals(original); !reflect.DeepEqual(got, want) {
		t.Errorf("Originals() = %+v, want %+v", got, want)
	}
	if (*Pseudonyms)(nil).Spans(preview) != nil || NewPseudonyms(nil).Originals(original) != nil {
		t.Error("spans found without replacements")
	}
}

func TestDetectionSampleReadsTheMemberTurnsFirst(t *testing.T) {
	turns := []Turn{
		{Role: RoleUser, Content: "  Bonjour  "},
		{Role: RoleAssistant, Content: "Hello"},
		{Role: RoleUser, Content: ""},
		{Role: RoleUser, Content: "Merci"},
	}
	if got := DetectionSample(turns); got != "Bonjour\nMerci" {
		t.Errorf("DetectionSample() = %q, want the member turns", got)
	}
	if got := DetectionSample([]Turn{{Role: RoleAssistant, Content: "Hello"}}); got != "Hello" {
		t.Errorf("DetectionSample() without member text = %q, want the other turns", got)
	}
	long := DetectionSample([]Turn{{Role: RoleUser, Content: strings.Repeat("é", MaxDetectionSample)}, {Role: RoleUser, Content: "fin"}})
	if len(long) > MaxDetectionSample || strings.Contains(long, "fin") || !strings.HasPrefix(long, "éé") || strings.ContainsRune(long, '�') {
		t.Errorf("long sample of %d bytes, want at most %d valid bytes from the oldest turn", len(long), MaxDetectionSample)
	}
}
