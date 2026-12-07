package pseudonymizer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bornholm/go-anon/pkg/anonymizer"
	"github.com/bornholm/go-anon/pkg/langdetect"
	"github.com/bornholm/go-anon/pkg/ner"

	"github.com/beewii/chat/internal/core/chat/domain"
)

func TestConfigIsDecodedAndRefusedAsThePluginDoes(t *testing.T) {
	cfg, err := parseConfig([]byte(`{}`))
	if err != nil || cfg.Engine != engineCRF || cfg.Bias != 3 || cfg.Language != languageAuto || cfg.FallbackLanguage != "fr" || cfg.Strategy != "tag" || cfg.MinConfidence != 0.30 ||
		!cfg.BuiltinRegexPatterns || !cfg.BuiltinSecretPatterns || !cfg.Verification || cfg.VerificationStrict {
		t.Fatalf("defaults = %+v, %v", cfg, err)
	}
	cfg, err = parseConfig([]byte(`{"engine":"","language":"","fallback_language":"","strategy":"","min_confidence":0,"skip_types":["MISC"],"unknown":true}`))
	if err != nil || cfg.Engine != engineCRF || cfg.Language != languageAuto || cfg.FallbackLanguage != "fr" || cfg.Strategy != "tag" || cfg.MinConfidence != 0 || !slices.Equal(cfg.SkipTypes, []string{"MISC"}) {
		t.Errorf("explicit empty values = %+v, %v", cfg, err)
	}
	for name, config := range map[string]string{
		"not JSON":                       `{"language":`,
		"a wrong type":                   `{"min_confidence":"high"}`,
		"a wrong type in a field unused": `{"max_attachment_bytes":"10M"}`,
		"verification_on_leak":           `{"verification_on_leak":"warn"}`,
		"unsupported_attachments":        `{"unsupported_attachments":"keep"}`,
		"an unknown engine":              `{"engine":"spacy"}`,
		"a negative bias":                `{"engine":"indecis","bias":-1}`,
		"a bias above ten":               `{"engine":"indecis","bias":10.5}`,
	} {
		if _, err := parseConfig([]byte(config)); !errors.Is(err, errInvalidConfig) || strings.Contains(err.Error(), "warn") || strings.Contains(err.Error(), "keep") || strings.Contains(err.Error(), "spacy") {
			t.Errorf("%s: error = %v, want a refusal without the value", name, err)
		}
		if err := (&Engine{}).Check([]byte(config)); err == nil {
			t.Errorf("%s: Check() accepted it", name)
		}
	}
	for _, config := range []string{`{"language":"en"}`, `{"engine":"indecis","bias":0}`, `{"engine":"indecis","bias":10,"model_dir":"/srv/indecis","model_url":"https://mirror.example/"}`} {
		if (&Engine{}).Check([]byte(config)) != nil {
			t.Errorf("Check(%s) refused a usable configuration", config)
		}
	}
}

func TestStepEngineNamesTheEngineToOpen(t *testing.T) {
	for config, want := range map[string]string{
		``:                     engineCRF,
		`{}`:                   engineCRF,
		`{"engine":""}`:        engineCRF,
		`{"language":`:         engineCRF,
		`{"engine":"crf"}`:     engineCRF,
		`{"engine":"indecis"}`: engineIndecis,
		`{"engine":"spacy"}`:   "spacy",
	} {
		if got := StepEngine([]byte(config)); got != want {
			t.Errorf("StepEngine(%s) = %q, want %q", config, got, want)
		}
	}
}

func TestErrorsNameTheEngineAndTheBias(t *testing.T) {
	indecis, _ := parseConfig([]byte(`{"engine":"indecis","bias":4.5}`))
	crf, _ := parseConfig(nil)
	if got := engineLabel(indecis); got != "indecis engine, bias 4.5" {
		t.Errorf("engineLabel(indecis) = %q", got)
	}
	if got := engineLabel(crf); got != "crf engine" {
		t.Errorf("engineLabel(crf) = %q", got)
	}
}

func TestVerificationIsStrictOnlyWhenALeakBlocks(t *testing.T) {
	for config, want := range map[string]verificationLevel{
		`{}`:                     verifyObserve,
		`{"verification":false}`: verifyNone,
		`{"verification":false,"verification_strict":true}`:                                verifyObserve,
		`{"verification_strict":true,"verification_on_leak":"allow"}`:                      verifyObserve,
		`{"verification":false,"verification_strict":true,"verification_on_leak":"block"}`: verifyBlock,
		`{"verification_on_leak":"block"}`:                                                 verifyObserve,
	} {
		cfg, _ := parseConfig([]byte(config))
		if got := verificationMode(cfg); got != want {
			t.Errorf("verificationMode(%s) = %d, want %d", config, got, want)
		}
	}
}

func TestSkippedTypesFollowThePlugin(t *testing.T) {
	cfg, _ := parseConfig(nil)
	if types := anonymizerConfig(cfg).EntityTypes; types != nil {
		t.Errorf("types without a skipped one = %v, want nil (every type)", types)
	}
	cfg, _ = parseConfig([]byte(`{"skip_types":["PERSON","DATETIME"]}`))
	types := anonymizerConfig(cfg).EntityTypes
	if slices.Contains(types, ner.TypePER) || slices.Contains(types, typePerson) || slices.Contains(types, typeDatetime) || !slices.Contains(types, typeCode) || !slices.Contains(types, ner.TypeLOC) {
		t.Errorf("types skipping PERSON and DATETIME = %v, want PER and PERSON skipped", types)
	}
	all := make([]string, 0, len(allEntityTypes))
	for _, entityType := range allEntityTypes {
		all = append(all, string(entityType))
	}
	cfg.SkipTypes = all
	if types := anonymizerConfig(cfg).EntityTypes; types == nil || len(types) != 0 {
		t.Errorf("types skipping every type = %v, want none, not nil", types)
	}
}

func TestBlockListsApplyToThePersonOfBothEngines(t *testing.T) {
	cfg, _ := parseConfig([]byte(`{"blocklist":{"PERSON":["Madame"]}}`))
	entities := []ner.Entity{{Text: "Madame", Type: ner.TypePER}, {Text: "Madame", Type: typePerson}, {Text: "Madame", Type: ner.TypeLOC}}
	for _, filter := range postFilters(cfg) {
		entities = filter("Madame", entities)
	}
	if len(entities) != 1 || entities[0].Type != ner.TypeLOC {
		t.Errorf("entities left = %+v, want only the location", entities)
	}
}

func TestPseudonymizeRefusesAnEngineTheChatDidNotLoad(t *testing.T) {
	step := func(config string) domain.PluginStep {
		return domain.PluginStep{Plugin: domain.PluginPseudonymizer, Config: []byte(config)}
	}
	crfOnly := &Engine{resources: map[string]*resources{"fr": {}}, anonymizers: map[string]*anonymizer.Anonymizer{}}
	_, err := crfOnly.Pseudonymize(context.Background(), []domain.PluginStep{step(`{"engine":"spacy"}`), step(`{"engine":"indecis"}`)}, "Bonjour", nil, "Bonjour")
	if !errors.Is(err, ErrEngine) || !strings.Contains(err.Error(), "step 2") || !strings.Contains(err.Error(), "indecis") {
		t.Errorf("indecis step without the indecis model: error = %v, want ErrEngine naming step 2 and its engine", err)
	}
	indecisOnly := &Engine{resources: map[string]*resources{}, indecis: &indecisModel{}, anonymizers: map[string]*anonymizer.Anonymizer{}}
	if _, err := indecisOnly.Pseudonymize(context.Background(), []domain.PluginStep{step(`{}`)}, "Bonjour", nil, "Bonjour"); !errors.Is(err, ErrEngine) {
		t.Errorf("crf step without the CRF models: error = %v, want ErrEngine", err)
	}
	// A step the gateway cannot use is passed through, whatever its engine.
	if got, err := crfOnly.Pseudonymize(context.Background(), []domain.PluginStep{step(`{"engine":"spacy"}`)}, "Bonjour", nil, "Bonjour"); err != nil || got.Text != "Bonjour" {
		t.Errorf("unusable step = %+v, %v, want the text as typed", got, err)
	}
}

func TestRecognizerOptionsFollowThePlugin(t *testing.T) {
	cfg, _ := parseConfig([]byte(`{"min_runes":3,"max_tokens":4,"blocklist":{"PER":["Madame"],"ORG":[]},"siren_contextual":true}`))
	if filters := postFilters(cfg); len(filters) != 4 {
		t.Errorf("post filters = %d, want span size, tokens and the PER block list on PER and PERSON", len(filters))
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
	biased, _ := parseConfig([]byte(`{"engine":"indecis","bias":5}`))
	unbiased, _ := parseConfig([]byte(`{"engine":"indecis"}`))
	if biased.key("") == unbiased.key("") || unbiased.key("") == plain.key("") {
		t.Error("anonymizer keys do not tell engines and biases apart")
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
	text := "⟦PERSON_1_a⟧, ⟦MISC_1_a⟧, ⟦API_KEY_REDACTED⟧ et ⟦PERSON_1_a⟧ à ⟦SIREN_1_a⟧, ⟦DEM_1_a⟧ ⟦CODE_1_a⟧ ⟦DATETIME_1_a⟧ ⟦QUANTITY_1_a⟧"
	got := replacements(text, map[string]string{"⟦PERSON_1_a⟧": "Jean", "⟦MISC_1_a⟧": "Tour de France", "⟦SIREN_1_a⟧": "732829320",
		"⟦DEM_1_a⟧": "8 ans", "⟦CODE_1_a⟧": "RG 21/0042", "⟦DATETIME_1_a⟧": "12 mars", "⟦QUANTITY_1_a⟧": "1 200 euros"})
	want := []domain.Replacement{
		{Kind: domain.ReplacementPerson, Original: "Jean", Replacement: "⟦PERSON_1_a⟧"},
		{Kind: domain.ReplacementOther, Original: "Tour de France", Replacement: "⟦MISC_1_a⟧"},
		{Kind: domain.ReplacementSecret, Replacement: "⟦API_KEY_REDACTED⟧"},
		{Kind: domain.ReplacementCompanyID, Original: "732829320", Replacement: "⟦SIREN_1_a⟧"},
		{Kind: domain.ReplacementDemographic, Original: "8 ans", Replacement: "⟦DEM_1_a⟧"},
		{Kind: domain.ReplacementCode, Original: "RG 21/0042", Replacement: "⟦CODE_1_a⟧"},
		{Kind: domain.ReplacementDatetime, Original: "12 mars", Replacement: "⟦DATETIME_1_a⟧"},
		{Kind: domain.ReplacementQuantity, Original: "1 200 euros", Replacement: "⟦QUANTITY_1_a⟧"},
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
	_, err := Open(context.Background(), dir, []string{"fr", "en"}, []string{engineCRF})
	if err == nil || !strings.Contains(err.Error(), "run chat pseudonymization fetch") || !strings.Contains(err.Error(), filepath.Join(dir, "fr")) {
		t.Fatalf("Open() error = %v, want the French models' own directory", err)
	}
	_, err = Open(context.Background(), dir, []string{"fr"}, []string{engineCRF, engineIndecis})
	if err == nil || !strings.Contains(err.Error(), "run chat pseudonymization fetch") || !strings.Contains(err.Error(), indecisDir(dir)) {
		t.Fatalf("Open() error = %v, want the indecis model's directory", err)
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
	if _, err := Open(context.Background(), dir, []string{"fr", "en"}, []string{engineCRF}); err != nil && !strings.Contains(err.Error(), filepath.Join(dir, "en")) {
		t.Fatalf("Open(fr, en) error = %v, want only the English directory missing", err)
	}
	engine, err := Open(context.Background(), dir, []string{"fr"}, []string{engineCRF})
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

// TestPseudonymizeWithTheIndecisModel runs only when
// CHAT_TEST_PSEUDONYMIZATION_MODELS_DIR names a directory holding the indecis
// model, as chat pseudonymization fetch fills it.
func TestPseudonymizeWithTheIndecisModel(t *testing.T) {
	dir := os.Getenv("CHAT_TEST_PSEUDONYMIZATION_MODELS_DIR")
	if dir == "" || testing.Short() || checkIndecis(indecisDir(dir), indecisFiles) != nil {
		t.Skip("CHAT_TEST_PSEUDONYMIZATION_MODELS_DIR does not hold the indecis model")
	}
	engine, err := Open(context.Background(), dir, nil, []string{engineIndecis})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	const text = "Mon fils Lucas, 8 ans, est suivi au CMP de Villeurbanne pour un TDAH : comment l'aider à l'école ?"
	// The indecis model reads every language: Spanish is not loaded for the
	// CRF, and no language is configured.
	step := domain.PluginStep{Plugin: domain.PluginPseudonymizer, Config: []byte(`{"engine":"indecis","language":"es"}`)}
	got, err := engine.Pseudonymize(context.Background(), []domain.PluginStep{step}, text, nil, text)
	if err != nil {
		t.Fatalf("Pseudonymize() error = %v", err)
	}
	for _, clear := range []string{"Lucas", "8 ans", "Villeurbanne", "TDAH"} {
		if strings.Contains(got.Text, clear) {
			t.Errorf("%q left in %q", clear, got.Text)
		}
	}
	if !slices.ContainsFunc(got.Replacements, func(r domain.Replacement) bool { return r.Kind == domain.ReplacementPerson && r.Original == "Lucas" }) {
		t.Errorf("replacements = %+v, want Lucas as a person", got.Replacements)
	}

	skipped, err := engine.Pseudonymize(context.Background(), []domain.PluginStep{{Plugin: domain.PluginPseudonymizer, Config: []byte(`{"engine":"indecis","skip_types":["PER"]}`)}}, text, nil, text)
	if err != nil {
		t.Fatalf("Pseudonymize() error = %v", err)
	}
	if !strings.Contains(skipped.Text, "Lucas") {
		t.Errorf("skipping PER left no person in clear: %q", skipped.Text)
	}

	// One instance serves every bias: a reading at another bias leaves the
	// next one at the default bias as it was.
	if _, err := engine.Pseudonymize(context.Background(), []domain.PluginStep{{Plugin: domain.PluginPseudonymizer, Config: []byte(`{"engine":"indecis","bias":10}`)}}, text, nil, text); err != nil {
		t.Fatalf("Pseudonymize() at bias 10 error = %v", err)
	}
	again, err := engine.Pseudonymize(context.Background(), []domain.PluginStep{step}, text, nil, text)
	if err != nil {
		t.Fatalf("Pseudonymize() error = %v", err)
	}
	originals := func(p domain.Pseudonymized) []string {
		var values []string
		for _, r := range p.Replacements {
			values = append(values, string(r.Kind)+":"+r.Original)
		}
		slices.Sort(values)
		return values
	}
	if !slices.Equal(originals(again), originals(got)) {
		t.Errorf("default bias after bias 10 replaces %v, want %v", originals(again), originals(got))
	}
}
