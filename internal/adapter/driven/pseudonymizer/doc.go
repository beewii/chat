// Package pseudonymizer is the driven adapter that previews, with go-anon
// (github.com/bornholm/go-anon, GPL-3.0), the pseudonymization Xolo's
// pseudonymizer plugin applies to a message for its model. The texts sent to
// the gateway stay as typed: the gateway pseudonymizes them itself.
//
// Each step of the model's profile carries the plugin's configuration, which
// the adapter decodes over the plugin's defaults and refuses where the plugin
// refuses it (Check), since the gateway then passes the request through as
// typed. It builds the recognizer of a step as the plugin's buildAnonymizer
// does (xolo/plugins/pseudonymizer/plugin.go), with the same options in the
// same order: the language, the builtin regular expressions (with the
// contextual SIREN pattern on request), the secret patterns, the gazetteers,
// the Brown clusters, then the confidence, span size and block list filters,
// the first name reclassification and detection and the merge and name
// completion passes; skip_types removes types from the fourteen it replaces,
// MISC included, and the verification is strict, observing or off as
// configured. The language is the configured one, or the one detected on the
// member's text among the languages the model store publishes, otherwise the
// fallback, as the plugin's resolveAnonymizer picks it; the plugin downloads
// the model of that language, while the adapter previews only the languages
// it loaded and fails with ErrLanguage for another. Anonymizers are kept per
// language and configuration, at most 32.
//
// The steps apply in order, each on the text the previous one produced, the
// pseudonyms of earlier steps masked from the later ones and put back, as the
// gateway's nodes do. Every step writes pseudonyms such as ⟦PERSON_1_a3f9c2⟧,
// whatever its strategy, which only changes their form at the gateway, not
// the values it replaces; secrets become markers such as
// ⟦API_KEY_REDACTED⟧. Typed ⟦ and ⟧ are escaped to [[ and ]] first. The
// session state, opaque to the core, holds one go-anon session per step, so a
// value keeps its pseudonym across the texts of a message and its documents.
// Errors carry counts and languages, never text. Engine is safe for
// concurrent use: each call restores its own sessions.
//
// Models come from the go-anon-resources releases. Fetch downloads those of
// the configured languages through go-anon's modelstore, which checks the
// manifest's minisign signature against the key embedded in go-anon and each
// file's SHA-256; the manifest always names the latest release, which may
// differ from the gateway's. Each language has its own directory under the
// models directory (fr, en, es): modelstore caches a gazetteer under its type
// alone, so languages sharing a directory would overwrite each other's
// gazetteers of the same type. Open reads those directories offline. A
// language takes about 160 MiB of memory once loaded.
package pseudonymizer
