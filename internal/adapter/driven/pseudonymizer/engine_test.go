package pseudonymizer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bornholm/go-anon/pkg/langdetect"
	"github.com/bornholm/go-anon/pkg/ner"

	"github.com/beewii/chat/internal/core/chat/domain"
)

func TestConfigIsDecodedAndRefusedAsThePluginDoes(t *testing.T) {
	cfg, err := parseConfig([]byte(`{}`))
	if err != nil || cfg.Language != languageAuto || cfg.FallbackLanguage != "fr" || cfg.Strategy != "tag" || cfg.MinConfidence != 0.30 ||
		!cfg.BuiltinRegexPatterns || !cfg.BuiltinSecretPatterns || !cfg.Verification || cfg.VerificationStrict {
		t.Fatalf("defaults = %+v, %v", cfg, err)
	}
	cfg, err = parseConfig([]byte(`{"language":"","fallback_language":"","strategy":"","min_confidence":0,"skip_types":["MISC"],"unknown":true}`))
	if err != nil || cfg.Language != languageAuto || cfg.FallbackLanguage != "fr" || cfg.Strategy != "tag" || cfg.MinConfidence != 0 || !slices.Equal(cfg.SkipTypes, []string{"MISC"}) {
		t.Errorf("explicit empty values = %+v, %v", cfg, err)
	}
	for name, config := range map[string]string{
		"not JSON":                       `{"language":`,
		"a wrong type":                   `{"min_confidence":"high"}`,
		"a wrong type in a field unused": `{"max_attachment_bytes":"10M"}`,
		"verification_on_leak":           `{"verification_on_leak":"warn"}`,
		"unsupported_attachments":        `{"unsupported_attachments":"keep"}`,
	} {
		if _, err := parseConfig([]byte(config)); !errors.Is(err, errInvalidConfig) || strings.Contains(err.Error(), "warn") || strings.Contains(err.Error(), "keep") {
			t.Errorf("%s: error = %v, want a refusal without the value", name, err)
		}
		if err := (&Engine{}).Check([]byte(config)); err == nil {
			t.Errorf("%s: Check() accepted it", name)
		}
	}
	if (&Engine{}).Check([]byte(`{"language":"en"}`)) != nil {
		t.Error("Check() refused a usable configuration")
	}
}

func TestRecognizerOptionsFollowThePlugin(t *testing.T) {
	cfg, _ := parseConfig([]byte(`{"min_runes":3,"max_tokens":4,"blocklist":{"PER":["Madame"],"ORG":[]},"siren_contextual":true}`))
	if filters := postFilters(cfg); len(filters) != 4 {
		t.Errorf("post filters = %d, want confidence, span size, tokens and one block list", len(filters))
	}
	patterns := builtinRegexPatterns(cfg)
	if !slices.ContainsFunc(patterns, func(p ner.RegexPattern) bool {
		return p.EntityType == ner.TypeSIREN && p.Re == ner.SIRENContextualPattern.Re
	}) {
		t.Error("the contextual SIREN pattern is not used")
	}
	plain, _ := parseConfig(nil)
	if slices.ContainsFunc(builtinRegexPatterns(plain), func(p ner.RegexPattern) bool { return p.Re == ner.SIRENContextualPattern.Re }) {
		t.Error("the contextual SIREN pattern is used unasked")
	}
	if key := cfg.key("fr"); key == plain.key("fr") || key != cfg.key("fr") || key == cfg.key("en") {
		t.Error("anonymizer keys do not tell configurations and languages apart")
	}
}

func TestEarlierPseudonymsAreMaskedAndPutBack(t *testing.T) {
	text := "⟦PERSON_1_aaaaaa⟧ voit [[typed]] et ⟦EMAIL_1_aaaaaa⟧"
	masked, earlier := mask(text)
	if strings.Contains(masked, "⟦") || len(earlier) != 2 {
		t.Fatalf("masked = %q, earlier = %v", masked, earlier)
	}
	if got := unmask(strings.Replace(masked, "voit", "⟦PERSON_1_bbbbbb⟧", 1), earlier); got != "⟦PERSON_1_aaaaaa⟧ ⟦PERSON_1_bbbbbb⟧ [[typed]] et ⟦EMAIL_1_aaaaaa⟧" {
		t.Errorf("unmasked = %q", got)
	}
}

func TestReplacementsAreReadFromTheText(t *testing.T) {
	text := "⟦PERSON_1_a⟧, ⟦MISC_1_a⟧, ⟦API_KEY_REDACTED⟧ et ⟦PERSON_1_a⟧ à ⟦SIREN_1_a⟧"
	got := replacements(text, map[string]string{"⟦PERSON_1_a⟧": "Jean", "⟦MISC_1_a⟧": "Tour de France", "⟦SIREN_1_a⟧": "732829320"})
	want := []domain.Replacement{
		{Kind: domain.ReplacementPerson, Original: "Jean", Replacement: "⟦PERSON_1_a⟧"},
		{Kind: domain.ReplacementOther, Original: "Tour de France", Replacement: "⟦MISC_1_a⟧"},
		{Kind: domain.ReplacementSecret, Replacement: "⟦API_KEY_REDACTED⟧"},
		{Kind: domain.ReplacementCompanyID, Original: "732829320", Replacement: "⟦SIREN_1_a⟧"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("replacements = %+v, want %+v", got, want)
	}
}

// fakeDetector reads every text in one language.
type fakeDetector langdetect.Result

func (d fakeDetector) Detect(string) (langdetect.Result, error) { return langdetect.Result(d), nil }

func TestLanguageIsPickedAsThePluginPicksIt(t *testing.T) {
	engine := &Engine{resources: map[string]*resources{"fr": {}, "en": {}}, candidates: []string{"fr", "en", "es"}}
	auto, _ := parseConfig(nil)
	tests := []struct {
		name     string
		config   string
		detected langdetect.Result
		want     string
		err      error
	}{
		{"a reliable detection", `{}`, langdetect.Result{Lang: "en", Reliable: true}, "en", nil},
		{"an unreliable detection falls back", `{}`, langdetect.Result{Lang: "en"}, "fr", nil},
		{"the configured fallback", `{"fallback_language":"en"}`, langdetect.Result{}, "en", nil},
		{"a language the chat did not load", `{}`, langdetect.Result{Lang: "es", Reliable: true}, "", ErrLanguage},
		{"a configured language", `{"language":"en"}`, langdetect.Result{Lang: "fr", Reliable: true}, "en", nil},
		{"a configured language the chat did not load", `{"language":"es"}`, langdetect.Result{}, "", ErrLanguage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine.detector = fakeDetector(tt.detected)
			cfg, _ := parseConfig([]byte(tt.config))
			got, err := engine.language(cfg, "Bonjour")
			if got != tt.want || !errors.Is(err, tt.err) {
				t.Errorf("language() = %q, %v, want %q, %v", got, err, tt.want, tt.err)
			}
		})
	}
	engine.detector = fakeDetector(langdetect.Result{Lang: "en", Reliable: true})
	if got, _ := engine.language(auto, "  "); got != "fr" {
		t.Errorf("language() of an empty sample = %q, want the fallback", got)
	}
}

func TestOpenExplainsMissingModels(t *testing.T) {
	dir := t.TempDir()
	_, err := Open(context.Background(), dir, []string{"fr", "en"})
	if err == nil || !strings.Contains(err.Error(), "run chat pseudonymization fetch") || !strings.Contains(err.Error(), filepath.Join(dir, "fr")) {
		t.Fatalf("Open() error = %v, want the French models' own directory", err)
	}
}

// TestPseudonymizeWithDownloadedModels runs only when
// CHAT_TEST_PSEUDONYMIZATION_MODELS_DIR names a directory holding the French
// models in its fr directory, as chat pseudonymization fetch fills it.
func TestPseudonymizeWithDownloadedModels(t *testing.T) {
	dir := os.Getenv("CHAT_TEST_PSEUDONYMIZATION_MODELS_DIR")
	if dir == "" {
		t.Skip("CHAT_TEST_PSEUDONYMIZATION_MODELS_DIR is not set")
	}
	// Each language reads its own directory: the English models are looked
	// for apart from the French ones, whose gazetteers they would overwrite.
	if _, err := Open(context.Background(), dir, []string{"fr", "en"}); err != nil && !strings.Contains(err.Error(), filepath.Join(dir, "en")) {
		t.Fatalf("Open(fr, en) error = %v, want only the English directory missing", err)
	}
	engine, err := Open(context.Background(), dir, []string{"fr"})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	const text = "Bonjour, je suis Jean Dupont et j'habite à Lyon. Écrivez-moi à jean.dupont@example.fr."
	step := func(config string) domain.PluginStep {
		return domain.PluginStep{Plugin: domain.PluginPseudonymizer, Config: []byte(config)}
	}
	originals := func(result domain.Pseudonymized) map[domain.ReplacementKind]string {
		kinds := map[domain.ReplacementKind]string{}
		for _, replacement := range result.Replacements {
			kinds[replacement.Kind] = replacement.Original
		}
		return kinds
	}

	got, err := engine.Pseudonymize(context.Background(), []domain.PluginStep{step(`{"language":"fr"}`)}, text, nil, text)
	if err != nil {
		t.Fatalf("Pseudonymize() error = %v", err)
	}
	kinds := originals(got)
	if kinds[domain.ReplacementPerson] != "Jean Dupont" || kinds[domain.ReplacementLocation] != "Lyon" || kinds[domain.ReplacementEmail] != "jean.dupont@example.fr" {
		t.Errorf("replacements = %+v", got.Replacements)
	}

	// The same session keeps a value's pseudonym in the next text.
	next, err := engine.Pseudonymize(context.Background(), []domain.PluginStep{step(`{"language":"fr"}`)}, text, got.Session, "Jean Dupont signe.")
	if err != nil || len(next.Replacements) == 0 || !slices.Contains(got.Replacements, next.Replacements[0]) {
		t.Errorf("next text = %+v, %v, want the pseudonym of the first", next, err)
	}

	skipped, err := engine.Pseudonymize(context.Background(), []domain.PluginStep{step(`{"language":"fr","skip_types":["PER","EMAIL"]}`)}, text, nil, text)
	if err != nil {
		t.Fatalf("Pseudonymize() error = %v", err)
	}
	if kinds := originals(skipped); kinds[domain.ReplacementPerson] != "" || kinds[domain.ReplacementEmail] != "" || kinds[domain.ReplacementLocation] != "Lyon" {
		t.Errorf("skipped types replacements = %+v", skipped.Replacements)
	}

	// A second step sees the pseudonyms of the first masked: it replaces what
	// the first left, and keeps the first's pseudonyms.
	chained, err := engine.Pseudonymize(context.Background(), []domain.PluginStep{step(`{"language":"fr","skip_types":["PER","EMAIL"]}`), step(`{"language":"fr"}`)}, text, nil, text)
	if err != nil {
		t.Fatalf("chained Pseudonymize() error = %v", err)
	}
	if kinds := originals(chained); kinds[domain.ReplacementPerson] != "Jean Dupont" || kinds[domain.ReplacementLocation] != "Lyon" || kinds[domain.ReplacementEmail] != "jean.dupont@example.fr" {
		t.Errorf("chained replacements = %+v (text %q)", chained.Replacements, chained.Text)
	}

	if _, err := engine.Pseudonymize(context.Background(), []domain.PluginStep{step(`{"language":"en"}`)}, text, nil, text); !errors.Is(err, ErrLanguage) {
		t.Errorf("unloaded language error = %v, want ErrLanguage", err)
	}
}
