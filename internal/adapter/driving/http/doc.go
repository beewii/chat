// Package httpadapter is the driving adapter for HTTP routes, middleware and
// templ views.
//
// The base-origin OIDC continuation is an intentionally bodyless, non-cacheable
// redirect that consumes the start token in one request. The shared layout
// boosts every internal navigation and form submission with HTMX (hx-boost)
// and disables the HTMX history cache, so Back reloads the page from the
// server instead of restoring a snapshot with menus open. A fragment opens
// with the skip link (components.SkipLink), as the page does, since it
// replaces the whole body. A boosted request answered with an HTML error page
// swaps it in, as the browser would without htmx (shell.js); any other
// failure keeps the page as it was and says so in a toast. The answer to a
// boosted post keeps the address of the page it was posted from
// (HX-Push-Url false, renderPageOrFragment) unless the handler names another
// (HX-Replace-Url).
// Handlers bound their input, run with the request context and render templ
// components. The middleware chain (security
// headers, request ID, panic recovery, logging, body limit, cross-origin
// protection) applies to all routes and must not be bypassed for new ones.
//
// Sign-in routes share an in-process rate limiter keyed by tenant and client.
// The client is the socket peer, or, when that peer is a configured trusted
// proxy, the rightmost X-Forwarded-For entry outside the trusted prefixes.
// Forwarding headers from any other peer are ignored.
//
// Host dispatch runs before authentication. The configured base URL is the
// shared application and provider-callback origin; provisioned active domains
// are tenant hosts. Every origin consumes a browser-bound handoff and creates a
// session bound to its exact hostname. Production cookies use the __Host-
// prefix. Hostname resolution is memoized for a short
// configured window, unknown hostnames included, so dispatch does not cost one
// query per request.
// Use cases are orchestrated by the auth core context through the narrow
// authenticator contract.
//
// Authorization runs after authentication and asks for a permission, never for
// a role name. requirePermission gates tenant-scoped console routes from the
// role carried by the session identity; requireOrganizationPermission resolves
// the organization through the same membership-scoped lookup every
// organization route uses, so a tenant owner without a membership gets the
// ordinary 404 rather than an exception. requireConsoleWrites sits between
// authentication and the permission check and refuses writes for the specific
// resource owned by an external control plane; console reads and the audit
// trail are never gated. The tenancy service re-checks each permission before
// it touches the store, so these wrappers are the route's contract, not the
// only barrier.
//
// The audit view renders an account or provisioning URI actor in full documents
// and HTMX fragments. Local mutation actors carry the middleware request ID.
//
// Local administration additionally mounts /platform for the current global
// admin:platform permission. Tenant/domain mutations check their own resource;
// bootstrap requires all five resource families to be local. Views hide forms
// using the same policy as the corresponding route, including HTMX fragments.
//
// /admin/images lists, adds and removes the image origins of the tenant for
// manage_image_origins in every console mode, since the control plane never
// provisions them; a refused origin is shown back in the form with its
// reason, and each change is logged with the origin and the actor ID.
//
// GET /admin/plugins lists the loaded plugins for manage_plugins, also when
// Options.Plugins is nil, so the console link never fails. Each title is the
// translated plugin.<name>.title when the catalog has it, otherwise the
// descriptor's display name, escaped: the one UI text not from a catalog.
//
// When Options.Plugins is set, /plugins/{plugin}/ forwards any method to the
// plugin UI, after requireAuth and the tenant manage_plugins permission and
// inside every global middleware. The body is read first so the 1 MiB limit
// answers 413 before the plugin sees anything. The proxy replaces every
// X-Chat-* header with the host's own (tenant, user, locale, base path,
// request ID, source URL, brand stylesheet URL, UI token), never forwards
// Cookie or Authorization, drops Set-Cookie, the security and cache headers
// of the response (plugin pages are no-store), skips 1xx responses, reads the
// response whole, at most 4 MiB, so nothing is streamed and a cut-off or
// oversized one is a 502, and confines Location and the HTMX navigation
// headers under the base path. The console Open link is a full navigation,
// which shows the notice of a failing plugin. The
// route lives on the application mux, never on the uploads mux. Unknown or
// headless plugins are 404, unavailable ones 503, failures 502.
//
// When Options.Teams is set, /o/{organizationSlug}/teams routes require the
// manage_teams organization permission. Team and team-membership writes follow
// their own ownership keys, so one may stay writable while the other is managed.
//
// Application-owned components belong in the components subpackage, which
// composes the shadcn-templ primitives its CLI copies into the ui
// subpackage. The generated JS bundle is mounted once from the shared layout
// (@ui.Scripts) and served with the embedded assets under /assets/js/ui/.
// Signed-in tenant pages render inside components.AppShell, built per request
// by shell from the session identity and the organization access, so the
// sidebar offers only what the roles permit (Options.ConsoleURL adds the
// management console to its application switcher); signed-out pages and notices use
// components.CenteredShell. A page outside an organization (/organizations,
// the tenant console) shows in the sidebar the organization last visited,
// which the page handlers of an organization remember through
// organizationShell in the last_organization cookie (__Host- prefixed outside
// development) on a GET, once they have found what they show: a redirect, a
// missing resource or a background fragment remembers nothing. The cookie is
// revalidated against the person's memberships on every use, else the sidebar
// shows the first organization they can access, else none: a tenant owner
// without a membership never sees an organization this way. Theme
// changes belong in the assets/css sources.
//
// Every page is localized. The localize middleware resolves the request
// language once: the locale cookie set by POST /locale, then Accept-Language,
// then CHAT_DEFAULT_LOCALE (Options.DefaultLocale); requireAuth then serves a
// signed-in person in their account locale, the closest supported language
// to it, or the default without a close one. Signed in, POST /locale also
// writes the account locale through the auth context, whoever owns the member
// family; it is the one member field this adapter changes without
// requireConsoleWrites. Signed out, it sets the cookie only. Templates and handlers
// read every user-visible string through t(ctx, key, args...) from the
// embedded catalogs of the i18n package; maps of labels and notice templates
// hold message keys, translated where they are rendered.
//
// The brand comes from Options.Brand, loaded by the brand subpackage at
// startup. render stores it in the request context (components.WithBrand),
// so the shells and page titles read one value; its files are served under
// /brand/ on every host, behind the same middleware as the assets.
//
// Every /o/{organizationSlug}/chat route requires the use_chat organization
// permission. With Options.Chat nil, no gateway is configured: the chat pages
// say so and the organization home stays in place; otherwise the home
// redirects to the chat and the sidebar lists the member's recent
// conversations. Sending a message stores it, starts its reply in the core and
// redirects to the conversation at once; the composer form posts without
// htmx.
//
// When the chat offers RAG collections, a new conversation reads those the
// member may read as it renders, full document and fragment alike, and the
// composer offers them beside the model in a native select, no collection
// first; the field is collection. chat.js replaces it with a pill opening
// the listbox of the select primitive, which sets the native select. No select shows without a RAG binding,
// with a suspended one or an empty list; when they cannot be read, the
// composer says so under the form and still sends without a collection. A
// start with a collection the member may not read is refused with 422, and
// one whose collections cannot be read with 503, the draft and the model
// kept. An open conversation shows the model and the collection of its
// latest message, and its composer offers both as a new conversation does,
// preselecting them, the gateway's default for a model it no longer lists
// and none for a collection the member may no longer read. While the models
// cannot be read, the conversation's goes with the message as a hidden
// field; while the collections cannot be read, the conversation's stays
// offered beside none. A message with another choice is refused as a start
// is, with 422 or 503 and its draft and choice kept, and a gateway that
// cannot list the models for it with 503. A model other than the
// conversation's shows a notice that it receives the whole conversation,
// which chat.js follows on the model select and which always shows without
// JavaScript. A model the gateway no longer serves leaves
// the conversation going on with another; only a gateway that serves none
// disables the composer. A held message withdrawn gives its draft back with
// its model and collection. A reply that
// cites sources shows each stored [n] as a chip linking to the card of its
// source under the reply, in the page and in the stream's done fragment
// alike; a number it does not cite, or a marker in code or in a link, stays
// text. The cards hold the document name, its path and its origin as text,
// without links to the documents; chat.js lights a chip and its card
// together on hover and focus, and without JavaScript the chip leads to the
// card, which :target outlines. The chip keeps its brackets as hidden text,
// so a copied reply reads [n], and the Markdown export lists the references
// under the reply. A reply names the model of the message it answers, then
// the model that served it
// when the gateway reported another one (ServedModel), in its header, its
// article's label and the export's speaker line; chat.js shows its time in
// the member's own time zone. A reply that failed on RAG
// says whether the collection could not be searched or is no longer
// accessible, and offers to regenerate it.
//
// When the chat reads the models' profiles, the composer says whether the
// gateway exposes a pseudonymizer for the model they go to: a pseudonymizer
// step in its profile, from a middleware around the model or a plugin of its
// virtual model, or none detected, which includes a profile that could not
// be read. It never promises the result: the gateway passes a message
// through as typed when its pseudonymizer fails. A new conversation renders
// the notice of every offered model, only the selected one visible, and
// chat.js follows the model select; an open conversation does the same. Each notice is an icon after the model,
// a checked shield or a crossed grey one, whose label shows as a tooltip;
// the model dialog shows each model's status line. The model select, the
// model dialog and each composer notice
// name a model alike, by its ID when another offered model has the same
// name, so without JavaScript, where the notice of the model selected when
// the page rendered stays, it never describes another. No route is added.
//
// Every chat call carries the session's Identity.GatewayToken, empty outside
// delegated mode. With Options.GatewayDelegated, a tenant without an active
// binding and a refused member token have their own explanations, which ask
// to reload or to sign in again, and the account menu leads to
// GET .../chat/usage: the member's own budget per day, month and year, its
// monthly pace and the offered models' prices, as a full page or fragment, or
// why the gateway does not report it. GET .../chat/usage/today is the
// fragment of the day's budget the sidebar loads after the page (hx-get on
// load); it is empty when the budget is not reported, so the preview
// disappears without delaying the page. Outside delegated mode neither route
// exists.
//
// The composer posts multipart/form-data with up to five files in its
// documents field. readComposerForm reads the parts as a stream, in memory,
// never to disk, after the route's authorization, which extends the read and
// write deadlines by two minutes; the body limit (bodyLimit) grows by
// Options.MaxAttachmentBytes for the multipart posts of the two composer
// routes only. A refusal of the files or of a document renders the composer
// with the message and the names of the files chosen, to attach again, and
// names the refused document. Sent documents show on their message by name,
// format and size, never by their text.
//
// A pending reply follows GET .../replies/{rid}/stream with the htmx SSE
// extension: "text" events carry the sanitized Markdown of the reply so far
// (RenderStreamedMarkdown, which closes the syntax still arriving, with the
// tenant's image origins read again each time) and morphed into the page by
// the idiomorph extension, rendered from the fragments received at most
// every chatStreamRenderDelay, which grows with the text so that the bytes
// sent per second stay bounded,
// and stopped right before the "done" event. That one event replaces the
// reply with the conversation from it on and swaps in, out of
// band, the composer of the conversation, both as a reload renders them: a
// message sent meanwhile from another tab arrives with its pending reply,
// which then streams. Each event renews the write deadline, a comment keeps
// idle proxies open, and Options.Replies ends the streams at shutdown. A
// reconnection follows the reply from its start, its first "text" event
// replacing the text shown, and chat.js keeps the draft of the composer
// swapped in by "done". A stream that fails, even before its first event or
// for a conversation that is gone, ends with "done" carrying a notice instead
// of the message, and the composer when the conversation can be read, never
// with an HTTP error status, so the browser does not
// reconnect to the same failure; one the member leaves, or is too slow to
// read, ends quietly. A stream for a reply already finished sends it as
// stored. Without JavaScript the page refreshes while a reply is pending,
// except when it gives back a refused draft, and offers to resume one whose
// generation vanished. Stop and Regenerate are form posts. While a reply
// generates, the composer keeps a draft refused meanwhile editable, so Stop
// posts it and the conversation is rendered with it instead of redirecting.
// A reply action whose form cannot be read is refused before it runs.
//
// The sidebar groups the 50 most recent conversations by calendar day in the
// server's time zone (components.GroupConversations); each entry's menu links
// to the rename, export and delete routes below. GET .../chat/search
// finds conversations by title: its field refreshes only the results region
// (HX-Target search-results) as the member types, and the page works as a
// plain GET form; the search dialog of every chat page filters the recent
// conversations of the sidebar in the browser and leads here for all of
// them. Rename and delete
// are modes of the conversation page (GET .../rename, GET .../delete) with
// forms that post without htmx, so a refused title renders with its 422;
// chat.js renames in place through the same POST, reading a refusal from
// that page, and confirms a deletion in the shell's alert dialog, which
// GET .../delete opens. A conversation not found renders inside the shell
// (conversationNotFound) with its 404. chat.js defers a confirmed deletion
// behind an Annuler toast and posts it when the toast closes, or when the
// page is left, with HX-Request: the server then answers 204, so a redirect
// to sign in is never taken for a deletion. Every deletion confirmed on the
// page stays hidden, in the sidebar and the search dialog (whose item names
// its conversation, data-search-conversation), even in a page rendered
// before its post was stored. A posted deletion stays in sessionStorage, with
// the time the route answered (204, or 404 once gone) when it has: a page
// loaded in full hides it and posts it again while unanswered, only hides it
// when answered after its own navigation started, since its list may have
// been read before, and forgets it otherwise. A refused
// deletion shows the conversation again in both lists.
// A held message renders in the thread as its review, on a neutral card: a
// summary that names the model and counts the values per kind, the message
// as written beside its pseudonymized version, each document in a
// disclosure, the values detected, folded and grouped by kind (a kind of many
// values folds past its first five), and, in a footer that stays in view, two
// forms, POST .../messages/{messageID}/confirm, which sends
// it and redirects to the conversation, and .../edit, which withdraws it and
// renders the conversation, or the new conversation page with its model when
// it was the only message, with the draft and the documents to attach again.
// A message no longer held redirects to the conversation. The composer is
// disabled while a message is held, and a message sent meanwhile is refused
// with its draft (409). Sent messages show the count of the values the
// preview detected, a disclosure of the same list. Without JavaScript the
// versions show side by side; chat.js turns them into one pane with a
// segmented choice below md, links a value to its pseudonym on hover and
// focus, and moves the focus to the review's title. The export leaves the held message out.
//
// GET .../export downloads the conversation as Markdown with a file name
// reduced to letters, digits, spaces, hyphens and underscores; it lists the
// models to name the conversation's, without reading their profiles. chat.js keeps
// unsent drafts in localStorage by account (data-account on the shell) and
// composer action, removes one only once the server stored the message,
// clears them all at sign-out, and opens the search on Ctrl K.
//
// The composer, the regenerate action and the review's confirm and edit
// forms post through htmx and swap the body (components.ChatSwap), cross-faded
// by a view transition where the browser has one, so the shell stays loaded.
// An accepted message answers an htmx post with 204, the conversation to load
// (HX-Location) and the chat-sent event (HX-Trigger) that tells chat.js the
// draft was stored; a plain post, when htmx could not load, is redirected to
// the conversation with the #sent fragment, which tells it the same. htmx
// marks the composer while it posts (htmx-request), and chat.js from the
// chat-sent event until the conversation swaps in (aria-busy): meanwhile its
// send button shows a spinner and chat.js stops another submit before htmx
// sees it or its text is taken for the one sent. When htmx cannot load that
// conversation, named by the event, the browser loads it, so the stored
// message is never posted again. A refused message gives its draft back,
// unless the member edited it while it posted. Stop posts the composer's
// fields without its files.
//
// Replies render as Markdown converted by goldmark, which shows raw HTML as
// text, then sanitized by an allowlist (components.RenderMarkdown): no
// styles, links nofollow and noreferrer, and no images but those of the
// origins the tenant allows. render reads them for an authenticated request
// (withImageOrigins), adds them to the img-src directive of the response's
// Content Security Policy, whatever the page, since an htmx navigation keeps
// the policy of its first document, and passes them to the Markdown through
// the context, as the reply stream does without the header
// (imageOriginsContext); a failed read keeps every image out. The read is
// memoized per tenant for CHAT_TENANT_CACHE_TTL (cachedImageOrigins), failures
// included, and a change clears it on the instance that made it. Gateway trouble degrades the pages without failing
// them: a member keeps reading conversations and drafts are given back.
// Member messages are rendered as escaped text; no message is logged. Every rendered
// page and fragment is sent with Cache-Control: no-store, since conversations
// and their titles appear in them.
//
// Presentation-only validation stays in this adapter. Product rules and use
// case orchestration belong to their core context and are reached through
// narrow driving contracts only when a shared contract is useful.
// POST /oidc/backchannel-logout is base-origin only, without cookie auth but
// behind all common middleware and the authentication limiter. Its bounded form
// carries exactly one logout_token. Unknown fields are ignored; token data is
// never logged. Development Google has its own corresponding route.
// Deleted resources remain visible in administrative lists but cannot be
// reactivated. Documents and fragments hide existing mutation forms for them;
// persistence independently rejects stale submissions against frozen scopes.
package httpadapter
