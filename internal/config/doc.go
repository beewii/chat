// Package config loads and validates the application configuration.
//
// The process reads only environment variables carrying the CHAT_ prefix;
// it never reads .env files itself. Every new field gets a sensible default
// in its env tag and an explicit rule in Validate. Configuration stays a
// plain value type with no behavior beyond validation, except for values that
// are strictly derived from another field, such as provider callback URIs.
// Production keeps migration, data-plane, provisioning and webhook database identities
// distinct, and refuses SMTP credentials without STARTTLS because net/smtp
// would reject them at send time. TrustedProxies stays empty for direct
// exposure; TrustedProxyPrefixes parses it for the HTTP adapter. Standalone allows
// an optional mTLS provisioning listener; managed requires it. ResourceOwnership
// overrides mode defaults per built-in type with local or control_plane. Any
// explicit control_plane owner requires the listener. Ownership returns a fresh
// effective map; LocalAdministration derives platform/auth composition. Provisioning budgets default to
// 600 requests per URI per minute. The limit must be positive and the window
// between one second and one minute to keep retry delays bounded.
// Managed webhooks have independent polling, timeout, lease, attempts and
// retention settings. The lease exceeds the timeout; optional PEM roots extend
// system trust. Startup validates all four database URLs, including in standalone.
//
// This package deliberately imports tenancy/domain for hostname normalization
// so the configured base hostname is accepted by exactly the same rule as a
// provisioned tenant hostname. Two implementations would drift, and a host the
// configuration accepts but the resolver rejects is a startup that looks
// healthy and serves nothing. Keep this the only core dependency here; anything
// beyond validation helpers belongs in an adapter.
//
// DefaultLocale must name a catalog of internal/i18n by its canonical tag; it
// is the language of last resort for pages and the language of access emails.
// It defaults to French, the language the chat was written in.
// Brand values are text and paths only: BrandName is 1 to 40 characters and
// BrandTagline at most 60, both without surrounding spaces or control
// characters; brand file paths follow the WebhookCAFile rule. The HTTP adapter
// reads and validates the files when the server starts. SourceURL must be
// https. ConsoleURL is empty by default, which leaves the sidebar head static;
// set, it must be an absolute URL of at most 2048 characters, without
// credentials, query or fragment, and https in production. ConsoleName,
// default Console, follows the BrandName rule.
// XoloAuth is api_token (default) or delegated. With api_token, a non-empty
// XoloAPIToken enables the chat (ChatEnabled); XoloBaseURL is then required,
// absolute, without credentials, query or fragment, and https in production.
// delegated enables the chat with each tenant's provisioned service binding
// (GatewayDelegated): it requires an empty token and base URL, the generic OIDC
// provider as the only identity provider and the managed mode. The provider
// must then issue the access token for the gateway's audience, which
// AuthOIDCScopes may request (with Dex, audience:server:client_id:xolo).
// XoloService, default xolo, is the application ID of the binding the chat
// follows to the gateway. RAGService, empty by default, which disables it, is
// the application ID of the binding the chat follows to RAG; it differs from
// XoloService and requires delegated mode, and the access token must then
// also carry the RAG binding's audience (with Dex,
// audience:server:client_id:rag). The default model is
// optional, the response header timeout is one second to five minutes,
// MaxMessageBytes is 1024 to 65536, MaxAttachmentBytes 64 KiB to 50 MiB and
// MaxDocumentTextBytes 4 KiB to 1 MiB, the bound of the stored text.
// XoloProvisioningURL, empty by default, reads what the gateway applies to
// each model from Xolo's provisioning API (ModelProfilesEnabled), which must
// belong to the one Xolo instance the base URL or every tenant's binding
// reaches: it requires
// an enabled chat, an absolute https URL without credentials, query or
// fragment, and the client certificate, key and CA files, which are refused
// without it. XoloProvisioningTenant, default "default", is the slug of the
// gateway tenant read in api_token mode, 1 to 63 lowercase letters, digits or
// hyphens. XoloProfileTTL, five seconds to one hour, default one minute, is
// how long an organization's configuration is used before it is read again.
// PseudonymizationEnabled, default true, previews messages with the models of
// PseudonymizationEngines, one or two distinct among crf and indecis (default
// both): the go-anon CRF models of PseudonymizationLanguages, one to three
// distinct among fr, en and es (default fr), and the indecis model, kept in
// PseudonymizationModelsDir, a path (default .models);
// PseudonymizationPreview requires the model profiles too.
// DeletionRetention defaults to 30 days (one second through ten years); it is
// persisted when deletion is scheduled. PurgePollInterval defaults to one minute
// (one second through one hour). Expiry alone never authorizes a purge.
// PluginsDir enables plugins when set and must carry no NUL or surrounding
// whitespace. PluginsStartTimeout (one second through two minutes) bounds a
// plugin handshake; PluginsRestartCooldown (one second through one hour)
// spaces restarts; PluginsMemLimit is empty or a GOMEMLIMIT size.
// PluginsSecretKey is empty, which refuses plugin secrets, or standard base64
// of exactly 32 bytes; PluginsSecretKeyBytes decodes it.
package config
