// Package cli is the application's only composition root. It assembles the
// Cobra commands and concrete adapters, and owns the server lifecycle:
// configuration loading, logger construction, optional owner-role migration,
// provisioning composition, coordinated public/control-plane startup, and
// graceful shutdown of both listeners, then of the chat replies still being
// stored, within one shutdown timeout. Options.Build supplies the application
// version exposed by the provisioning manifest. The composition root also
// loads the persistent provisioning cursor key and feed UUID, and injects both
// resource and change read services into the managed listener.
// provision ensure supplies the reserved urn:chat:cli:provision actor and one
// generated request ID for all of its resource writes.
// The worker always drains access emails and performs their maintenance. When
// subscriptions are control-plane owned it also runs HTTPS webhook delivery
// using a separate database identity, with coordinated cancellation. Local
// subscription ownership refuses residual subscriptions at worker startup.
// provision export captures a feed cursor before a consistent resource snapshot,
// writing personal data only to a new 0600 NDJSON file with a completion digest.
// provision detach requires explicit webhook discard and owner credentials;
// operators must stop all writers first. Neither operation remaps identifiers.
// HTTP ownership derives from the same validated configuration for both listeners.
//
// Every external dependency (config loading, serving, migrations, output
// streams) is injected through Options so commands stay testable without a
// database or network. The composition root also owns the bounded, no-redirect
// HTTP client shared by identity-provider adapters. New commands must follow
// the same pattern instead of reaching for globals.
// Build commit is injected into the full manifest profile. Product adapters
// register additional provisioning Resources at this composition boundary:
// the chat registers the service binding resource on every provisioning
// listener, owned by the control plane in managed mode and local, hence
// read-only, in standalone mode, and refusing plain http endpoints in
// production. In delegated mode, serve hands the chat the binding store, which
// reads bindings per service, with CHAT_XOLO_SERVICE as the gateway's service,
// the OIDC adapter's audience credentials
// and the Xolo quota reader, and asks authentication to keep the access tokens;
// with CHAT_RAG_SERVICE, it also hands the chat the RAG adapter over the same
// kind of HTTP client as the gateway's, its calls bounded like a model list.
// When CHAT_XOLO_PROVISIONING_URL is set, serve loads the client certificate,
// key and CA once, failing at startup on bad material, and hands the chat the
// Xolo provisioning adapter over a TLS 1.3 client that refuses redirects and
// ambient proxies and keeps at most four requests in flight; delegated mode
// reads the gateway tenant of the chat tenant's ID, api_token mode the
// configured tenant slug. With the model profiles and
// CHAT_PSEUDONYMIZATION_ENABLED, serve loads the models of
// CHAT_PSEUDONYMIZATION_ENGINES once (the go-anon models of
// CHAT_PSEUDONYMIZATION_LANGUAGES, the indecis model), failing at startup
// when they are missing, and hands the chat the pseudonymizer.
// pseudonymization fetch downloads those models and pseudonymization preview
// pseudonymizes standard input with a node configuration, both through
// Options.
// A third concrete worker loop purges acknowledged, expired resources in both
// modes through the dedicated maintenance connection, never owner credentials.
// One scope per transaction bounds failure; cancellation stops all loops.
// When CHAT_PLUGINS_DIR is set, serve builds the plugin manager from the
// configuration, with the plugin settings store on the public pool, and
// starts it before it builds the HTTP handler, which serves the plugin pages
// through it. Its Shutdown is deferred after the public pool, so plugins stop
// once requests have drained and before that pool closes. The worker starts
// no plugin.
package cli
