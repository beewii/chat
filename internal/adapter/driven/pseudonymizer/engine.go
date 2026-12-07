package pseudonymizer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	goanon "github.com/bornholm/go-anon"
	"github.com/bornholm/go-anon/pkg/anonymizer"
	"github.com/bornholm/go-anon/pkg/features"
	"github.com/bornholm/go-anon/pkg/modelstore"
	"github.com/bornholm/go-anon/pkg/ner"

	"github.com/beewii/chat/internal/core/chat/domain"
	"github.com/beewii/chat/internal/core/chat/port/driven"
)

const (
	// maxSessionEntities bounds the pseudonyms of one message.
	maxSessionEntities = 2000
	// maxAnonymizers bounds the anonymizers kept, one per language and
	// configuration; the cache is emptied when full.
	maxAnonymizers = 32
)

var (
	errInvalidConfig = errors.New("invalid configuration")
	// ErrLanguage means the gateway reads a message in a language whose
	// models the chat did not load.
	ErrLanguage = errors.New("no pseudonymization model for the language")
	// ErrEngine means the gateway detects with an engine whose model the
	// chat did not load.
	ErrEngine = errors.New("no pseudonymization model for the engine")
)

// kinds maps the entity types go-anon detects to the domain's kinds.
var kinds = map[ner.EntityType]domain.ReplacementKind{
	ner.TypePER:    domain.ReplacementPerson,
	ner.TypeLOC:    domain.ReplacementLocation,
	ner.TypeORG:    domain.ReplacementOrganization,
	ner.TypeMISC:   domain.ReplacementOther,
	ner.TypeEMAIL:  domain.ReplacementEmail,
	ner.TypePHONE:  domain.ReplacementPhone,
	ner.TypeIBAN:   domain.ReplacementIBAN,
	ner.TypeSIRET:  domain.ReplacementCompanyID,
	ner.TypeSIREN:  domain.ReplacementCompanyID,
	ner.TypeIPV4:   domain.ReplacementIPAddress,
	ner.TypeIPV6:   domain.ReplacementIPAddress,
	ner.TypeAPIKey: domain.ReplacementSecret,
	ner.TypeJWT:    domain.ReplacementSecret,
	ner.TypeSecret: domain.ReplacementSecret,
	typePerson:     domain.ReplacementPerson,
	typeCode:       domain.ReplacementCode,
	typeDem:        domain.ReplacementDemographic,
	typeDatetime:   domain.ReplacementDatetime,
	typeQuantity:   domain.ReplacementQuantity,
}

// The types of the indecis model's "entities" question that go-anon does not
// name; LOC, ORG and MISC are go-anon's.
const (
	typePerson   ner.EntityType = "PERSON"
	typeCode     ner.EntityType = "CODE"
	typeDem      ner.EntityType = "DEM"
	typeDatetime ner.EntityType = "DATETIME"
	typeQuantity ner.EntityType = "QUANTITY"
)

// allEntityTypes is every type the plugin may replace, from which skip_types
// removes some (xolo/plugins/pseudonymizer/config.go).
var allEntityTypes = []ner.EntityType{
	ner.TypePER, ner.TypeLOC, ner.TypeORG, ner.TypeMISC,
	typePerson, typeCode, typeDem, typeDatetime, typeQuantity,
	ner.TypeEMAIL, ner.TypeIPV4, ner.TypeIPV6, ner.TypeIBAN,
	ner.TypeSIRET, ner.TypeSIREN, ner.TypePHONE,
	ner.TypeAPIKey, ner.TypeJWT, ner.TypeSecret,
}

// labelTypes maps the placeholder labels go-anon writes for NER types back to
// those types; other labels are the entity type itself.
var labelTypes = map[string]ner.EntityType{
	"PERSON":       ner.TypePER,
	"LOCATION":     ner.TypeLOC,
	"ORGANIZATION": ner.TypeORG,
}

var (
	placeholderPattern = regexp.MustCompile(`⟦[A-Za-z0-9_]{1,128}⟧`)
	escapeDelimiters   = strings.NewReplacer("⟦", "[[", "⟧", "]]")
)

// resources are the files of one language, loaded once.
type resources struct {
	model      *ner.Model
	gazetteers map[string]*features.Gazetteer
	firstNames *features.Gazetteer
	clusters   *features.BrownClusters
}

// Engine previews the pseudonymization of Xolo's pseudonymizer plugin with
// the configuration of each of its steps. It is safe for concurrent use: each
// call restores its own sessions, and anonymizers keep no state between
// calls.
type Engine struct {
	// resources, detector and candidates serve the CRF engine; resources is
	// empty when it is not loaded.
	resources  map[string]*resources
	detector   goanon.LanguageDetector
	candidates []string
	// indecis serves the indecis engine; nil when it is not loaded.
	indecis *indecisModels

	mu          sync.Mutex
	anonymizers map[string]*anonymizer.Anonymizer
}

var _ driven.Pseudonymizer = (*Engine)(nil)

// languageDir is where the models of a language are kept: go-anon caches a
// gazetteer under its type alone, so languages sharing a directory would
// overwrite each other's gazetteers of the same type.
func languageDir(dir, language string) string {
	return filepath.Join(dir, language)
}

// openStore opens the model store of a language in dir.
func openStore(dir, language string, offline bool) (*modelstore.Store, error) {
	return modelstore.New(modelstore.WithCacheDir(languageDir(dir, language)), modelstore.WithOfflineMode(offline))
}

// Open loads the models of engines from dir without network access: for the
// CRF engine, the models, gazetteers and Brown clusters of languages, one
// directory per language, each file checked against the cached manifest; for
// the indecis engine, its model, each file checked against the digest the
// chat pins, loaded at the plugin's default bias.
func Open(ctx context.Context, dir string, languages, engines []string) (*Engine, error) {
	engine := &Engine{resources: map[string]*resources{}, anonymizers: map[string]*anonymizer.Anonymizer{}}
	if slices.Contains(engines, engineIndecis) {
		path := indecisDir(dir)
		if err := checkIndecis(path, indecisFiles); err != nil {
			return nil, fmt.Errorf("load the indecis pseudonymization model from %s (run chat pseudonymization fetch): %w", path, err)
		}
		engine.indecis = newIndecisModels(path)
		if _, err := engine.indecis.get(ctx, defaultBias); err != nil {
			return nil, err
		}
	}
	if !slices.Contains(engines, engineCRF) {
		return engine, nil
	}
	var published []string
	for _, language := range languages {
		store, err := openStore(dir, language, true)
		if err == nil {
			engine.resources[language], err = load(ctx, store, language)
		}
		if err != nil {
			return nil, fmt.Errorf("load the %s pseudonymization models from %s (run chat pseudonymization fetch): %w", language, languageDir(dir, language), err)
		}
		if published == nil {
			published, _ = store.Available(ctx)
		}
	}
	// The plugin detects among the languages the model store publishes, not
	// only those it loaded: a message in another language is not previewed
	// rather than read in the wrong one.
	engine.candidates = goanon.SupportedLanguages()
	if candidates := slices.DeleteFunc(slices.Clone(engine.candidates), func(language string) bool { return !slices.Contains(published, language) }); len(candidates) > 0 {
		engine.candidates = candidates
	}
	engine.detector = goanon.NewWhatlangDetector(engine.candidates...)
	return engine, nil
}

func load(ctx context.Context, store *modelstore.Store, language string) (*resources, error) {
	modelPath, err := store.Get(ctx, language)
	if err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	gazetteerPaths, err := store.GetGazetteers(ctx, language)
	if err != nil {
		return nil, fmt.Errorf("gazetteers: %w", err)
	}
	clustersPath, err := store.GetClusters(ctx, language)
	if err != nil {
		return nil, fmt.Errorf("clusters: %w", err)
	}
	loaded := &resources{gazetteers: make(map[string]*features.Gazetteer, len(gazetteerPaths))}
	if err := readFile(modelPath, func(file *os.File) (err error) {
		loaded.model, err = goanon.LoadModel(file)
		return err
	}); err != nil {
		return nil, err
	}
	for name, path := range gazetteerPaths {
		if err := readFile(path, func(file *os.File) (err error) {
			loaded.gazetteers[name], err = goanon.LoadGazetteer(name, file)
			return err
		}); err != nil {
			return nil, err
		}
	}
	loaded.firstNames = loaded.gazetteers["firstnames"]
	if clustersPath != "" {
		if err := readFile(clustersPath, func(file *os.File) (err error) {
			loaded.clusters, err = goanon.LoadBrownClusters(file)
			return err
		}); err != nil {
			return nil, err
		}
	}
	return loaded, nil
}

func readFile(path string, read func(*os.File) error) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := read(file); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	return nil
}

// Check tells whether the plugin can use a step's configuration: it passes a
// request through as typed when it cannot.
func (e *Engine) Check(config []byte) error {
	_, err := parseConfig(config)
	return err
}

// Pseudonymize applies the steps in order, each on the text the previous one
// produced, as the gateway's nodes do: the pseudonyms of earlier steps are
// masked from the later ones and put back. Typed ⟦ and ⟧ become [[ and ]]
// first. Every step writes pseudonyms whatever its strategy, which only
// changes their form at the gateway, not the values it replaces. Errors carry
// counts and languages, never text.
func (e *Engine) Pseudonymize(ctx context.Context, steps []domain.PluginStep, sample string, session []byte, text string) (domain.Pseudonymized, error) {
	// The session holds the state of each step, by position.
	var states []anonymizer.SessionState
	if len(session) > 0 {
		if err := json.Unmarshal(session, &states); err != nil {
			return domain.Pseudonymized{}, fmt.Errorf("decode pseudonymization session: %w", err)
		}
	}
	states = append(states, make([]anonymizer.SessionState, max(0, len(steps)-len(states)))...)
	text = escapeDelimiters.Replace(text)
	mappings := map[string]string{}
	for i, step := range steps {
		if err := ctx.Err(); err != nil {
			return domain.Pseudonymized{}, err
		}
		cfg, err := parseConfig(step.Config)
		if err != nil {
			continue
		}
		var language string
		switch {
		case cfg.Engine == engineIndecis && e.indecis == nil, cfg.Engine == engineCRF && len(e.resources) == 0:
			return domain.Pseudonymized{}, fmt.Errorf("step %d: %w %s", i+1, ErrEngine, cfg.Engine)
		case cfg.Engine == engineCRF:
			if language, err = e.language(cfg, sample); err != nil {
				return domain.Pseudonymized{}, fmt.Errorf("step %d: %w", i+1, err)
			}
		}
		anon, err := e.anonymizer(ctx, cfg, language)
		if err != nil {
			return domain.Pseudonymized{}, fmt.Errorf("step %d (%s): %w", i+1, engineLabel(cfg), err)
		}
		s, err := restore(states[i])
		if err != nil {
			return domain.Pseudonymized{}, err
		}
		masked, earlier := mask(text)
		options := []anonymizer.AnonymizeOption{anonymizer.WithSession(s)}
		switch verificationMode(cfg) {
		case verifyBlock:
			options = append(options, anonymizer.WithStrictVerification())
		case verifyObserve:
			options = append(options, anonymizer.WithVerification())
		}
		result, err := anon.Anonymize(ctx, masked, options...)
		if err != nil {
			return domain.Pseudonymized{}, fmt.Errorf("pseudonymize with step %d (%s): %w", i+1, engineLabel(cfg), err)
		}
		text = unmask(result.Text, earlier)
		for placeholder, original := range s.Mapping {
			mappings[placeholder] = original
		}
		states[i] = s.State()
	}
	state, err := json.Marshal(states)
	if err != nil {
		return domain.Pseudonymized{}, fmt.Errorf("encode pseudonymization session: %w", err)
	}
	return domain.Pseudonymized{Text: text, Replacements: replacements(text, mappings), Session: state}, nil
}

// verificationLevel is what a step does with a value left after
// pseudonymization.
type verificationLevel int

const (
	verifyNone verificationLevel = iota
	verifyObserve
	verifyBlock
)

// verificationMode reads the verification of cfg as the plugin's does: strict
// verification fails on a leak, so it only applies when the leak refuses the
// request, and observes otherwise.
func verificationMode(cfg config) verificationLevel {
	switch {
	case cfg.VerificationStrict && cfg.VerificationOnLeak == "block":
		return verifyBlock
	case cfg.VerificationStrict || cfg.Verification:
		return verifyObserve
	}
	return verifyNone
}

// language resolves the language a step reads a message in, as the plugin's
// resolveAnonymizer does: the configured one, or the one detected on the
// member's text among the languages the model store publishes, otherwise the
// fallback. The plugin downloads the model of the language it picks; the
// chat previews only the languages it loaded.
func (e *Engine) language(cfg config, sample string) (string, error) {
	language := cfg.Language
	if language == languageAuto {
		language = cfg.FallbackLanguage
		if strings.TrimSpace(sample) != "" {
			if detected, err := e.detector.Detect(sample); err == nil && detected.Lang != "" && detected.Reliable && slices.Contains(e.candidates, detected.Lang) {
				language = detected.Lang
			}
		}
	}
	if e.resources[language] == nil {
		return "", fmt.Errorf("%w %s", ErrLanguage, language)
	}
	return language, nil
}

// engineLabel names the engine of cfg, with its bias for indecis, in errors.
func engineLabel(cfg config) string {
	if cfg.Engine == engineIndecis {
		return fmt.Sprintf("indecis engine, bias %g", cfg.Bias)
	}
	return cfg.Engine + " engine"
}

// anonymizer builds, or reuses, the anonymizer of a configuration in a
// language, with the recognizer of its engine. An indecis anonymizer is built
// for each call around the model kept for its bias, which is cheap: keeping
// it would also keep a model the model cache evicted. The model may take a
// while to load at a new bias: it is not loaded under the lock.
func (e *Engine) anonymizer(ctx context.Context, cfg config, language string) (*anonymizer.Anonymizer, error) {
	if cfg.Engine == engineIndecis {
		recognizer, err := e.indecis.recognizer(ctx, cfg)
		if err != nil {
			return nil, err
		}
		return goanon.NewAnonymizer(recognizer, anonymizerConfig(cfg)), nil
	}
	key := cfg.key(language)
	e.mu.Lock()
	anon, ok := e.anonymizers[key]
	e.mu.Unlock()
	if ok {
		return anon, nil
	}
	recognizer, err := e.crfRecognizer(cfg, language)
	if err != nil {
		return nil, err
	}
	anon = goanon.NewAnonymizer(recognizer, anonymizerConfig(cfg))
	e.mu.Lock()
	defer e.mu.Unlock()
	if known, ok := e.anonymizers[key]; ok {
		return known, nil
	}
	if len(e.anonymizers) >= maxAnonymizers {
		clear(e.anonymizers)
	}
	e.anonymizers[key] = anon
	return anon, nil
}

// crfRecognizer builds go-anon's recognizer on the model of language, with
// the options of the plugin's crfRecognizer in the same order.
func (e *Engine) crfRecognizer(cfg config, language string) (anonymizer.Recognizer, error) {
	loaded := e.resources[language]
	options := []ner.RecognizerOption{goanon.WithLanguage(language)}
	if cfg.BuiltinRegexPatterns {
		options = append(options, goanon.WithRegexPatterns(builtinRegexPatterns(cfg)...))
	}
	if cfg.BuiltinSecretPatterns {
		options = append(options, goanon.WithBuiltinSecretPatterns())
	}
	if len(loaded.gazetteers) > 0 {
		options = append(options, goanon.WithGazetteers(loaded.gazetteers))
	}
	if loaded.clusters != nil {
		options = append(options, goanon.WithBrownClusters(loaded.clusters))
	}
	var filters []ner.EntityFilter
	if cfg.MinConfidence > 0 {
		filters = append(filters, goanon.MinConfidenceFilter(cfg.MinConfidence))
	}
	if filters = append(filters, postFilters(cfg)...); len(filters) > 0 {
		options = append(options, goanon.WithPostFilters(filters...))
	}
	if cfg.FirstNameReclassify && loaded.firstNames != nil {
		options = append(options, goanon.WithFirstNameReclassify(loaded.firstNames))
	}
	if cfg.Merge {
		options = append(options, goanon.WithMergePass())
	}
	if cfg.NameCompletion && loaded.firstNames != nil {
		options = append(options, goanon.WithNameCompletionPass(loaded.firstNames))
	}
	if cfg.FirstNameReclassify && loaded.firstNames != nil {
		options = append(options, goanon.WithFirstNameDetectionPass(loaded.firstNames))
	}
	recognizer, err := goanon.NewRecognizer(loaded.model, options...)
	if err != nil {
		return nil, fmt.Errorf("build the %s recognizer: %w", language, err)
	}
	return recognizer, nil
}

// anonymizerConfig mirrors the plugin's, except for the strategy: every step
// writes tags, whose form only the gateway changes. Once a type is skipped,
// the types are never nil, which go-anon reads as every type.
func anonymizerConfig(cfg config) anonymizer.Config {
	settings := anonymizer.Config{Strategy: anonymizer.TagReplace, ConsistentMap: true}
	if len(cfg.SkipTypes) > 0 {
		settings.EntityTypes = []ner.EntityType{}
		for _, entityType := range allEntityTypes {
			if !typeSkipped(cfg.SkipTypes, entityType) {
				settings.EntityTypes = append(settings.EntityTypes, entityType)
			}
		}
	}
	return settings
}

// typeSkipped reports whether t, or the type naming the same thing for the
// other engine, is among skip.
func typeSkipped(skip []string, t ner.EntityType) bool {
	for _, alias := range typeAliases(string(t)) {
		if slices.Contains(skip, alias) {
			return true
		}
	}
	return false
}

// typeAliases returns t and the type naming the same thing for the other
// engine: a person is PER for the CRF, PERSON for the indecis model.
func typeAliases(t string) []string {
	switch ner.EntityType(t) {
	case ner.TypePER:
		return []string{t, string(typePerson)}
	case typePerson:
		return []string{t, string(ner.TypePER)}
	}
	return []string{t}
}

// postFilters mirrors the plugin's: span size, then block lists, each list
// applied to the type and its alias. The confidence threshold is the
// engine's own.
func postFilters(cfg config) []ner.EntityFilter {
	var filters []ner.EntityFilter
	if cfg.MinRunes > 0 {
		filters = append(filters, ner.MinRunesFilter(cfg.MinRunes))
	}
	if cfg.MaxTokens > 0 {
		filters = append(filters, goanon.MaxTokensFilter(cfg.MaxTokens))
	}
	for entityType, words := range cfg.Blocklist {
		if len(words) > 0 {
			for _, alias := range typeAliases(entityType) {
				filters = append(filters, goanon.BlocklistFilter(ner.EntityType(alias), words...))
			}
		}
	}
	return filters
}

// builtinRegexPatterns mirrors the plugin's: the builtin patterns, with the
// contextual SIREN pattern when the configuration asks for it.
func builtinRegexPatterns(cfg config) []ner.RegexPattern {
	patterns := make([]ner.RegexPattern, 0, len(goanon.BuiltinRegexPatterns))
	for _, pattern := range goanon.BuiltinRegexPatterns {
		if cfg.SirenContextual && pattern.EntityType == ner.TypeSIREN {
			pattern = ner.SIRENContextualPattern
		}
		patterns = append(patterns, pattern)
	}
	return patterns
}

func restore(state anonymizer.SessionState) (*anonymizer.Session, error) {
	s := anonymizer.NewSession()
	if state.Version != 0 {
		restored, err := anonymizer.NewSessionFromState(state)
		if err != nil {
			return nil, fmt.Errorf("restore pseudonymization session: %w", err)
		}
		s = restored
	}
	s.SetMaxEntities(maxSessionEntities)
	return s, nil
}

// mask hides the pseudonyms of earlier steps from go-anon, which refuses a
// text that holds one, as the plugin masks the placeholders of other nodes.
func mask(text string) (string, []string) {
	var earlier []string
	masked := placeholderPattern.ReplaceAllStringFunc(text, func(placeholder string) string {
		earlier = append(earlier, placeholder)
		return escapeDelimiters.Replace(placeholder)
	})
	return masked, earlier
}

// unmask puts the pseudonyms of earlier steps back.
func unmask(text string, earlier []string) string {
	for _, placeholder := range earlier {
		text = strings.Replace(text, escapeDelimiters.Replace(placeholder), placeholder, 1)
	}
	return text
}

// placeholderType reads the entity type from a pseudonym such as
// ⟦PERSON_1_a3f9c2⟧: its label precedes the counter and the session nonce.
func placeholderType(placeholder string) ner.EntityType {
	label := strings.TrimSuffix(strings.TrimPrefix(placeholder, "⟦"), "⟧")
	for range 2 {
		if i := strings.LastIndexByte(label, '_'); i >= 0 {
			label = label[:i]
		}
	}
	if entityType, ok := labelTypes[label]; ok {
		return entityType
	}
	return ner.EntityType(label)
}

// replacements lists the pseudonyms of text in order of first appearance.
// The anonymizer's passes add pseudonyms for spans the recognizer missed, so
// they are read from the text rather than from the detected entities.
func replacements(text string, mappings map[string]string) []domain.Replacement {
	var list []domain.Replacement
	seen := make(map[string]bool)
	for _, placeholder := range placeholderPattern.FindAllString(text, -1) {
		if seen[placeholder] {
			continue
		}
		seen[placeholder] = true
		if strings.HasSuffix(placeholder, "_REDACTED⟧") {
			list = append(list, domain.Replacement{Kind: domain.ReplacementSecret, Replacement: placeholder})
			continue
		}
		kind, ok := kinds[placeholderType(placeholder)]
		if !ok {
			kind = domain.ReplacementOther
		}
		list = append(list, domain.Replacement{Kind: kind, Original: mappings[placeholder], Replacement: placeholder})
	}
	return list
}
