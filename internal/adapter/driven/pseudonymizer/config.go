package pseudonymizer

import (
	"encoding/json"
	"fmt"
)

// languageAuto asks for the language of the conversation to be detected.
const languageAuto = "auto"

// The detection engines of the plugin.
const (
	engineCRF     = "crf"
	engineIndecis = "indecis"
)

const (
	// defaultBias is the plugin's decoding bias of the indecis model.
	defaultBias = 3
	maxBias     = 10
)

// config is the configuration of Xolo's pseudonymizer plugin, as its node
// holds it, decoded over the plugin's defaults and refused where the plugin
// refuses it (xolo/plugins/pseudonymizer/config.go). Every field of the
// plugin is decoded, so a value of the wrong type is refused as the plugin
// refuses it; those that only concern the gateway's model stores, its
// attachments, the instruction it adds or its hash key are not used. ModelDir
// and ModelURL name where the gateway finds the indecis model: the chat reads
// the release it pins, whatever they say.
type config struct {
	Engine string `json:"engine"`

	CacheDir    string  `json:"cache_dir"`
	ManifestURL string  `json:"manifest_url"`
	Offline     bool    `json:"offline"`
	ModelDir    string  `json:"model_dir"`
	ModelURL    string  `json:"model_url"`
	Bias        float64 `json:"bias"`

	Language              string              `json:"language"`
	FallbackLanguage      string              `json:"fallback_language"`
	Strategy              string              `json:"strategy"`
	MinConfidence         float64             `json:"min_confidence"`
	MaxTokens             int                 `json:"max_tokens"`
	MinRunes              int                 `json:"min_runes"`
	SkipTypes             []string            `json:"skip_types"`
	Blocklist             map[string][]string `json:"blocklist"`
	FirstNameReclassify   bool                `json:"first_name_reclassify"`
	Merge                 bool                `json:"merge"`
	NameCompletion        bool                `json:"name_completion"`
	BuiltinRegexPatterns  bool                `json:"builtin_regex_patterns"`
	BuiltinSecretPatterns bool                `json:"builtin_secret_patterns"`
	SirenContextual       bool                `json:"siren_contextual"`
	InjectInstruction     bool                `json:"inject_instruction"`

	ProcessAttachments     bool   `json:"process_attachments"`
	UnsupportedAttachments string `json:"unsupported_attachments"`
	MaxAttachmentBytes     int    `json:"max_attachment_bytes"`
	MaxAttachmentChars     int    `json:"max_attachment_chars"`

	Verification       bool   `json:"verification"`
	VerificationStrict bool   `json:"verification_strict"`
	VerificationOnLeak string `json:"verification_on_leak"`

	HashScope string `json:"hash_scope"`
}

// defaultConfig mirrors the plugin's defaultConfig.
func defaultConfig() config {
	return config{
		Engine:                 engineCRF,
		Bias:                   defaultBias,
		Language:               languageAuto,
		FallbackLanguage:       "fr",
		Strategy:               "tag",
		MinConfidence:          0.30,
		BuiltinRegexPatterns:   true,
		BuiltinSecretPatterns:  true,
		InjectInstruction:      true,
		Verification:           true,
		VerificationOnLeak:     "allow",
		ProcessAttachments:     true,
		UnsupportedAttachments: "block",
		MaxAttachmentBytes:     10 * 1024 * 1024,
		MaxAttachmentChars:     200_000,
	}
}

// parseConfig decodes a step's configuration as the plugin's parseConfig
// does. Its errors carry no value of the configuration.
func parseConfig(data []byte) (config, error) {
	cfg := defaultConfig()
	if len(data) == 0 {
		return cfg, nil
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return config{}, fmt.Errorf("decode the pseudonymizer configuration: %w", errInvalidConfig)
	}
	if cfg.Language == "" {
		cfg.Language = languageAuto
	}
	if cfg.FallbackLanguage == "" {
		cfg.FallbackLanguage = "fr"
	}
	if cfg.Strategy == "" {
		cfg.Strategy = "tag"
	}
	if cfg.Engine == "" {
		cfg.Engine = engineCRF
	}
	if cfg.Engine != engineCRF && cfg.Engine != engineIndecis {
		return config{}, fmt.Errorf("pseudonymizer engine: %w", errInvalidConfig)
	}
	if cfg.Bias < 0 || cfg.Bias > maxBias {
		return config{}, fmt.Errorf("pseudonymizer bias: %w", errInvalidConfig)
	}
	if cfg.VerificationOnLeak == "" {
		cfg.VerificationOnLeak = "allow"
	}
	if cfg.VerificationOnLeak != "allow" && cfg.VerificationOnLeak != "block" {
		return config{}, fmt.Errorf("pseudonymizer verification_on_leak: %w", errInvalidConfig)
	}
	if cfg.UnsupportedAttachments == "" {
		cfg.UnsupportedAttachments = "block"
	}
	if cfg.UnsupportedAttachments != "block" && cfg.UnsupportedAttachments != "remove" {
		return config{}, fmt.Errorf("pseudonymizer unsupported_attachments: %w", errInvalidConfig)
	}
	return cfg, nil
}

// StepEngine names the engine a step's configuration asks for, crf when it
// names none or does not decode, so that a caller can open that engine
// alone. An unknown engine is returned as is: Open loads nothing for it, and
// Check refuses the configuration.
func StepEngine(config []byte) string {
	var step struct {
		Engine string `json:"engine"`
	}
	if json.Unmarshal(config, &step) != nil || step.Engine == "" {
		return engineCRF
	}
	return step.Engine
}

// key identifies the anonymizer a configuration builds for a language, as
// the plugin's buildCfgKey does.
func (c config) key(language string) string {
	data, _ := json.Marshal(c)
	return language + "\x00" + string(data)
}
