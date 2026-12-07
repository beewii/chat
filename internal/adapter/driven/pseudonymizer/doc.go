// Package pseudonymizer is the driven adapter that previews the
// pseudonymization Xolo's pseudonymizer plugin applies to a message for its
// model, with go-anon (github.com/bornholm/go-anon, GPL-3.0) and the indecis
// model of indecis-ner (github.com/bornholm/indecis and
// github.com/bornholm/indecis-ner, MIT). The texts sent to the gateway stay as
// typed: the gateway pseudonymizes them itself.
//
// Each step of the model's profile carries the plugin's configuration, which
// the adapter decodes over the plugin's defaults and refuses where the plugin
// refuses it (Check), an unknown engine or a bias out of 0 to 10 included,
// since the gateway then passes the request through as typed. The step's
// engine picks the recognizer, as the plugin's buildAnonymizer does
// (xolo/plugins/pseudonymizer/plugin.go):
//
//   - crf, the default, builds go-anon's recognizer on the model of the
//     step's language, as the plugin's crfRecognizer does, with the same
//     options in the same order: the language, the builtin regular
//     expressions (with the contextual SIREN pattern on request), the secret
//     patterns, the gazetteers, the Brown clusters, then the confidence, span
//     size and block list filters, the first name reclassification and
//     detection and the merge and name completion passes. The language is the
//     configured one, or the one detected on the member's text among the
//     languages the model store publishes, otherwise the fallback, as the
//     plugin's resolveAnonymizer picks it; the plugin downloads the model of
//     that language, while the adapter previews only the languages it loaded
//     and fails with ErrLanguage for another.
//   - indecis reads every language with one model, as the plugin's
//     indecisRecognizer does: the passages of its "mask" and "sensitive"
//     questions at the step's decoding bias, typed by its "entities"
//     question, with the identifiers and secrets found by regular expression
//     added, then the span size and block list filters; the confidence
//     threshold is the recognizer's. It also finds CODE, DEM, DATETIME and
//     QUANTITY passages, and names a person PERSON where the CRF says PER:
//     skip_types and block lists apply to both names, as the plugin's
//     typeAliases does. The gateway may read another indecis model
//     (model_dir); the adapter reads the release it pins.
//
// skip_types removes types from the nineteen the plugin replaces, MISC
// included, and never leaves the anonymizer with none, which go-anon reads as
// every type. The verification is strict only when a leak refuses the
// request (verification_on_leak block), observing otherwise, as the plugin's
// verificationMode reads it. A step whose engine the chat did not load fails
// with ErrEngine; errors name the step, its engine and, for indecis, its
// bias. Anonymizers are kept per engine, language and configuration, at most
// 32.
//
// The steps apply in order, each on the text the previous one produced, the
// pseudonyms of earlier steps masked from the later ones and put back, as the
// gateway's nodes do. Every step writes pseudonyms such as ⟦PERSON_1_a3f9c2⟧,
// whatever its strategy, which only changes their form at the gateway, not
// the values it replaces; secrets become markers such as
// ⟦API_KEY_REDACTED⟧. Typed ⟦ and ⟧ are escaped to [[ and ]] first. The
// session state, opaque to the core, holds one go-anon session per step, so a
// value keeps its pseudonym across the texts of a message and its documents.
// Errors carry counts, languages and engines, never text. Engine is safe for
// concurrent use: each call restores its own sessions.
//
// The CRF models come from the go-anon-resources releases. Fetch downloads
// those of the configured languages through go-anon's modelstore, which
// checks the manifest's minisign signature against the key embedded in
// go-anon and each file's SHA-256; the manifest always names the latest
// release, which may differ from the gateway's. Each language has its own
// directory under the models directory (fr, en, es): modelstore caches a
// gazetteer under its type alone, so languages sharing a directory would
// overwrite each other's gazetteers of the same type. A language takes about
// 160 MiB of memory once loaded.
//
// The indecis model is the indecis-ner release the plugin downloads by
// default (work-fam-p576 v0.2.0, about 310 MB). Fetch downloads its files
// into indecis/work-fam-p576-v0.2.0 under the models directory, each checked
// against the size and SHA-256 the adapter pins before it takes its place.
// Open checks them again and loads the model once, at the plugin's default
// bias. The bias only weighs the decoding of passages once the model has read
// the text, so that one instance serves every bias: it changes between
// readings, never during one. Readings start in their order of arrival, at
// most two at a time, each spreading over every core, and only together at
// the same bias; a reading at another bias waits for those in progress, and
// the ones behind it wait too. A preview that waits more than fifteen seconds
// fails, and the message is sent without a preview.
//
// Open reads every model offline.
package pseudonymizer
