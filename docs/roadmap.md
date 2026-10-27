# Roadmap: the production chat by functional slice

Status: plan, 2026-10-23. Slices 0 to 9 are implemented; slice 10 is next.

This plan brings the chat capabilities of [Vision](vision.md) into this
repository. `../demo/chat-demo` (`internal/core/chat/doc.go`,
`docs/aparte/INVENTAIRE.md`, `docs/aparte/goanon.md`) is the reference
implementation. Port its product code with the `CHAT_DEMO_` prefix changed to
`CHAT_`, and leave out:

- the demo stack: `deploy/dex`, the `dex` and `xolo` Compose services,
  `scripts/demo.sh`, `make demo-reset`, the Xolo seed database and token, the
  virtual model `acme/demo-dummy` and the Mistral key;
- the demo defaults in `.env.dist`, the README "Demo environment" and "Event
  runbook" sections, and `docs/aparte/captures`;
- every "NON IMPLEMENTE" badge and simulated feature, such as the test files
  offered by the attach menu; the features behind them are listed in Later;
- `CHAT_DEMO_EMBEDDED_ASSETS`, which only serves the console-demo containers;
- the demo's migration history: each slice writes the final schema of its
  feature in one migration pair, without the demo's intermediate steps
  (pseudonymized sending, restored values, preview sessions).

One reviewable change per slice, ending with a proposed commit title. Every
slice follows [AGENTS.md](../AGENTS.md): numbered up/down migration pairs,
every middleware active on new routes, full document and HTMX fragment tests,
README and `doc.go` updated with any structural change, and `make verify`.

## Starting point (2026-10-20)

- The template is renamed (`github.com/beewii/chat`, `CHAT_`, `cmd/chat`). Core
  packages: `auth`, `tenancy`, `platform`, `accessmail`, `webhook`.
- Tenancy serves App Covenant (manifest, resources, events, webhooks,
  lifecycle) in `standalone` and `managed` modes, teams included.
- No chat feature. Latest migration: `000017_teams`.
- UI copy is English template copy.

## Decisions

- D1 Provider: Xolo is the only model provider, reached through its
  OpenAI-compatible API (`GET /models`, streamed `POST /chat/completions`,
  `GET /quota`).
- D2 Xolo authentication: `api_token` (one static token, standalone) or
  `delegated` (the member's access token, issued for Xolo's audience, sent to
  the endpoint of the tenant's App Covenant service binding, written by the
  console). In `delegated` mode the access token is stored with the session
  and the session ends with the token.
- D3 Pseudonymization: Xolo pseudonymizes what it receives and restores values
  in its replies. The chat only previews it with go-anon and never sends
  pseudonymized text.
- D4 Documents: files are never stored; the extracted text is stored, bounded,
  with the document's name, format and size.
- D5 Branding: runtime configuration through `CHAT_BRAND_*`, one image for
  every brand. The repository ships a neutral brand; the BeeWii brand is a
  deployment brand pack outside the code.
- D6 Language: the UI is available in English, French and Spanish, French by
  default (`CHAT_DEFAULT_LOCALE`), in the formal register. Code, logs and
  documentation stay English.
- D7 Retention: conversation data has a configurable retention, an export, and
  is deleted with its member or organization.
- D8 License: AGPL-3.0, required by the go-anon dependency (GPL-3.0) and fit
  for a network service. Network users get a link to the source (section 13).
- D9 Configuration names drop the demo's inner `CHAT_` group:
  `CHAT_DEMO_CHAT_MAX_MESSAGE_BYTES` becomes `CHAT_MAX_MESSAGE_BYTES`.

## Slice 0: product identity (0.5 day)

Outcome: the repository is Beewii Chat, not a renamable template.

- Remove `make rename`, `scripts/rename.sh`, `scripts/rename/` and
  `.rename.json`, the README template section and the "Rename the repository"
  setup step.
- Relicense to AGPL-3.0. Add `docs/vision.md` and this roadmap. Replace the
  template wording ("the foundation") in the inherited docs; update README and
  AGENTS.md (product, French UI, no hard-coded brand, review checklist).
- Add the Conclave configuration (`.conclave.yaml`, ignored like
  `review.md`), copied from the console.
- Check: `make verify`; no reference to `rename` or to the template remains
  outside git history.

## Slice 1: shell and design system (2 days)

Outcome: every page uses the chat's application shell, in French, in light and
dark themes, with no brand named.

- Port `internal/adapter/driving/http/components/` (sidebar with organization
  switcher, account menu, dialogs, sheets) composed from shadcn-templ
  primitives, and the design tokens of `assets/css/globals.css` under neutral
  names. Vendor the Geist fonts under `assets/vendor/fonts` (`font-src
  'self'`).
- Port `assets/js/theme.js` (theme stored in the browser, no flash) and the
  settings dialog for the preferences that work; leave out tabs whose settings
  do nothing yet.
- Translate the sign-in, organization, members, teams, tenant console and
  platform pages to French. The setup page of the template becomes the
  organization home.
- Check: full document and HTMX fragment tests per page; axe-core clean in
  light and dark on the shell states.
- Differences from the plan: shadcn-templ v2 left the module import workflow
  after beta.1 (the module moved to `github.com/axadrn/shadcn-templ/v2`, and
  its JS bundle is built per application). The chat follows the upstream CLI
  workflow at beta.15: primitives copied into `internal/adapter/driving/http/ui/`
  through `components.json`, bundle built by `make generate`, served from
  `/assets/js/ui/`; the `/components/` route, the vendoring script and
  `GO_ENV` are gone. The theme is split into `assets/css/theme/palette.css`
  (raw values, Tailwind blue and zinc) and `tokens.css` (the semantic layer of
  the demo's design system, renamed); the BeeWii palette stays out of the
  repository for the slice 2 brand pack. Until slice 2 the product name is the
  neutral `Chat`, rendered by `components.BrandName` alone. The `use_chat`
  permission moves to slice 3, where routes consume it. Form choices (roles,
  team members) are native selects, so they work without JavaScript. The
  organization switcher reads every accessible organization with its role in
  one query: `ListAccessibleOrganizations` returns `OrganizationAccess`
  values. The account menu always links to `/organizations`, and the
  no-JavaScript links are repeated in the main region on narrow screens and,
  once the sidebar is collapsed, at every width. The copied sidebar primitive
  keeps its English screen-reader title and description on the mobile sheet
  ("Sidebar", "Displays the mobile sidebar."): it takes no prop for them and
  copied sources are not rewritten, so the fix belongs upstream. Inline
  styles of the copied primitives, which the CSP refuses, are restated in
  `globals.css`.
  The sidebar lists the organization's pages (home, members, teams) until
  conversations replace them in slices 3 and 5. The settings dialog is left
  for the slices whose settings it holds (send key, text size, drafts); the
  account menu toggles the theme, which defaults to the system preference;
  going back to the system preference after a toggle comes with that
  dialog.
  The axe-core pass is not automated and stays a manual check.

## Slice 2: runtime branding (1 day)

Outcome: one image renders any brand from configuration; the BeeWii brand is a
documented brand pack.

- Configuration: `CHAT_BRAND_NAME` (default `Chat`, 1 to 40 characters),
  `CHAT_BRAND_TAGLINE` (optional, at most 60), `CHAT_BRAND_LOGO_FILE` and
  `CHAT_BRAND_FAVICON_FILE` (optional SVG, PNG or ICO, at most 512 KiB),
  `CHAT_BRAND_STYLESHEET_FILE` (optional CSS, at most 64 KiB, loaded after
  `output.css` to override the `--palette-*` variables and declare brand
  fonts),
  `CHAT_BRAND_ASSETS_DIR` (optional directory of fonts and images the
  stylesheet references), `CHAT_SOURCE_URL` (default the public repository,
  `https` URL). Files are read and validated at startup; a bad file stops
  `serve`.
- Serve brand files under `/brand/` with content hashes in their URLs, long
  cache, `nosniff`, and the existing CSP (`'self'` only).
- The shell, the page titles and the access emails use the brand name; the
  footer of every page links to the source (D8).
- `docs/branding.md`: variables, the theme variables a stylesheet may
  override, and the BeeWii brand pack (logo, Quicksand for the name, colors)
  kept in the deployment repository.
- Check: tests render the default and a configured brand; a stylesheet cannot
  load third-party origins under the CSP.
- Differences from the plan: the files are read by
  `internal/adapter/driving/http/brand` before `serve` opens anything else,
  and served from memory. Assets keep their names, which the stylesheet
  references relatively, and are revalidated by ETag instead of carrying a
  hash; the assets directory is flat and read through `os.Root`. A stylesheet
  with `@import` or any absolute URL, `data:` included, is refused at startup
  rather than left for the CSP to block. Brand responses carry a sandboxing
  CSP of their own, so an SVG opened on its own runs nothing. The access
  email, still English after slice 1, is now French: the brand names the
  sender and the product, the subject is RFC 2047 encoded and the body
  quoted-printable. The source link sits under the account menu, below the
  centered card and at the end of the platform console, with the AGPL notice.

## Slice 3: model catalog and conversations (3 days)

Outcome: a member with `use_chat` opens `/o/{slug}/chat`, picks a model the
gateway lists, sends a message and gets a reply, kept across reloads.

- `use_chat` organization permission, granted to every organization role;
  every chat route requires it.
- `internal/core/chat` (standard library only): domain, ports `ModelCatalog`,
  `Completer`, `ConversationStore`; conversations private to one member of one
  organization; a member message stored with its pending reply before Xolo is
  called; a reply claimed with a lease, finished as complete, failed with its
  kind (`unavailable`, `rejected`, `quota`, `model_withdrawn`) or stopped.
- `internal/adapter/driven/xolo`: bounded client, `GET /models` with
  capabilities, context and price, `POST /chat/completions`, error mapping of
  401, 403, 404 and 429.
- Model selector with capabilities, description, context and price; the
  configured default is preselected when listed.
- Configuration: `CHAT_XOLO_BASE_URL` (no default in production, `https`),
  `CHAT_XOLO_AUTH` (`api_token`), `CHAT_XOLO_API_TOKEN` (empty disables chat),
  `CHAT_XOLO_DEFAULT_MODEL` (optional), `CHAT_XOLO_RESPONSE_HEADER_TIMEOUT`
  (`30s`), `CHAT_MAX_MESSAGE_BYTES` (`16384`).
- Migration `000018_chat_conversations`: conversations, messages and replies
  with lease and failure kind, RLS by tenant, and `purge_product_resources`
  extended to members and organizations.
- Check: store integration tests, HTTP tests against an `httptest` Xolo for
  each failure kind; logs carry no prompt or reply.
- Differences from the plan: the failure kinds keep the demo's names,
  `rate_limited` (a 429 is a quota or a rate limit) and `model_unavailable`,
  and add `context_too_long` (413 or `context_length_exceeded`): the history
  is sent whole, and a conversation longer than its model reads asks for a
  new one instead of being truncated silently. A reply past 1 MiB is stored
  as stopped.
  Xolo is called streamed, as slice 4 needs, but this slice generates the
  reply inside the request that sends the message and redirects once it is
  stored, so the composer posts without htmx; the generation is detached from
  the request and stops at shutdown. A pending reply whose generation vanished
  is resumed by `POST .../replies/{rid}/generate`, which also serves browsers
  without JavaScript later. The ports take no gateway access yet: slice 9 adds
  the tenant gateway. A conversation references its organization membership
  instead of the user and organization, so removing the membership or any
  purge removes it by cascade and `purge_product_resources` stays unchanged; a
  pending deletion freezes it like teams. The organization home redirects to
  the chat once a gateway is configured; the sidebar lists the 50 most recent
  conversations until slice 5 groups and searches them. Replies render as
  plain text until slice 4. The model selector is a native select with a
  details list of the models' declarations. The privacy checklist names the
  conversation data now; its retention and export stay in slice 10.

## Slice 4: streaming replies (1.5 days)

Outcome: replies stream as they are generated, can be stopped and the latest
one regenerated, and render as sanitized Markdown.

- SSE route `GET /o/{slug}/chat/{id}/replies/{rid}/stream` (HTMX SSE
  extension, vendored), `POST .../stop`, `POST .../regenerate`.
- Markdown with goldmark and bluemonday; copy button; a reload during a reply
  rejoins it.
- `assets/js/chat.js` for the composer; every action works without
  JavaScript. Sending a message stores it and redirects at once; without
  JavaScript the conversation page refreshes while the reply is pending,
  since slice 3 holds the POST for the whole generation, longer than common
  reverse proxy timeouts.
- Check: stream, stop, cancel and regenerate tests; CSP unchanged.
- Differences from the plan: the reply generates in the core, in the
  background, whether or not anyone follows it; the stream follows it instead
  of driving it, so closing the page no longer stops a reply, and several
  tabs of the same member follow one reply, up to 16 followed replies per
  member. Stop is a form post. A stream
  reconnection replays the text from its start, in place of the text shown.
  Regenerate replaces the reply with a new one, with its own ID, so a
  generation still holding the old reply cannot finish it. Another instance's reply is awaited without its fragments, and
  Stop reaches only the instance that generates it. Without JavaScript the
  page refreshes every three seconds while a reply is pending. Failed replies
  invite to regenerate, which replaces the send-again advice of slice 3.
  Concurrent generations are bounded to one per conversation and four per
  member in each instance; quotas and rate limits stay the gateway's. At
  shutdown, replies are stored within the shutdown timeout.

## Slice 5: history (1.5 days)

Outcome: the sidebar lists the member's conversations by recency, with title
search, rename, delete and Markdown export.

- Groups by recency, title search (Ctrl K), rename (80 characters), delete
  with an 8-second undo in the browser, draft per conversation, `GET
  .../export` as Markdown.
- Check: full document and fragment tests for each action and empty states.
- Differences from the plan: the title search runs on the server
  (`GET .../chat/search?q=`, ILIKE with the LIKE wildcards escaped) over all
  of the member's conversations, not only the 50 in the sidebar, and works
  without JavaScript; `Ctrl K` opens it and htmx refreshes the results as the
  member types. Rename and delete are modes of the conversation page with
  plain forms rather than dialogs, so they work without JavaScript; the
  undo stays in the browser, which posts the deletion after eight seconds or
  when the page is left, and the server deletes at once. Groups are today,
  the previous seven days and older, in the server's time zone (`TZ`).
  Drafts are kept in `localStorage` by account and composer action, removed
  once the server accepts the message and at sign-out. The export writes stopped and failed replies with their notice.
  No migration: the slice 3 index on `updated_at` serves the list and the
  order of the search results; the title filter scans the member's
  conversations.

## Slice 6: text documents (1.5 days)

Outcome: a message carries up to five TXT, MD or CSV documents whose text the
model reads.

- `TextExtractor` port; `internal/adapter/driven/documents` for text formats;
  multipart on the two composer routes only; refusals name the document.
- History sends documents after their message as numbered blocks with their
  format, never their file names.
- Configuration: `CHAT_MAX_ATTACHMENT_BYTES` (`10485760`),
  `CHAT_MAX_DOCUMENT_TEXT_BYTES` (`131072`).
- Migration `000019_chat_attachments`: `chat_attachments`, at most five per
  message, format constrained to the text formats.
- Check: size and count boundaries, unsupported and unreadable documents.
- Differences from the plan: the variables are `CHAT_MAX_ATTACHMENT_BYTES`
  (65536 to 52428800) and `CHAT_MAX_DOCUMENT_TEXT_BYTES` (4096 to 1048576,
  the bound of the stored text). The format comes from the file extension;
  the type the browser declares is ignored. Text over the bound is refused,
  never truncated. The composer reads the multipart body as a stream, in
  memory, so no file reaches the disk, and only its two routes may send more
  than 1 MiB. After a refusal the message is given back and the files chosen
  are listed to attach again, since files are never kept. The Markdown export
  lists the documents of each message by name.

## Slice 7: office documents (1.5 days)

Outcome: DOCX, ODT and PDF documents are accepted.

- Extraction in memory or through a temporary file; zip-bomb guard; scanned
  or protected PDFs refused.
- Migration `000020_chat_attachment_formats` widens the format constraint.
- Check: fixtures in `documents/testdata` (DOCX, ODT, PDF, mixed, protected,
  scanned).
- Differences from the plan: the go-anon readers (GPL-3.0) come in this slice
  rather than slice 8, since they read the office documents; they need a
  temporary file, mode 0600 and removed at once, so the server needs a
  writable temporary directory. A PDF image page among text pages is marked
  "[Page N : image non lue]". DOCX tables are not read. The rollback of
  migration `000020` refuses while office documents are stored.

## Slice 8: model profiles and pseudonymization preview (4 days)

Xolo's provisioning API now serves its virtual models, middlewares and the
configuration of their nodes. The preview applies the rules the gateway
applies to the selected model instead of rules fixed in the code, through a
generic model profile any later feature depending on a gateway plugin reuses.
Two reviewable changes.

### Slice 8a: model profiles (1.5 days)

Outcome: the chat knows which plugin steps Xolo runs on the requests of each
model, with their configuration, and tells the member whether their messages
to the selected model are pseudonymized.

- `domain.ModelProfile` (plugin steps in run order, each with its origin and
  opaque configuration, and whether every rule was resolved) and the
  `ModelProfiles` port; the model choice carries the profile of each model,
  best effort.
- `internal/adapter/driven/xoloprovisioning`: GET only, over mutual TLS 1.3,
  one snapshot per organization (teams, team settings, middlewares, virtual
  models) for a time to live, the previous one serving while it is read again
  or after a failed read; the chain resolved as Xolo's plugin hook and engine
  do.
- Composer notice per model and a pseudonymization row in the model list; no
  new route.
- Configuration: `CHAT_XOLO_PROVISIONING_URL` (empty disables),
  `CHAT_XOLO_PROVISIONING_CERT_FILE`, `_KEY_FILE`, `_CA_FILE`,
  `CHAT_XOLO_PROVISIONING_TENANT` (`default`, `api_token` mode),
  `CHAT_XOLO_PROFILE_TTL` (`1m`, `5s` to `1h`).
- No migration.
- Check: chain resolution table, client against an `httptest` provisioning
  API (pagination, failures, stale snapshot, shared read), the mutual TLS
  client, configuration bounds, full document and fragment for each notice.
- Decisions: the provisioning API is read rather than a resolved endpoint
  added to Xolo, so the chat holds a certificate with authority over the
  whole Xolo instance (deviation 5) and mirrors Xolo's resolution. Freshness
  is a short cache, no event feed. The API does not list LLM models: a
  middleware targeting LLM models counts as applying to every LLM model, and
  the profile says the pseudonymization is only possible (superseded in 8b,
  once Xolo listed its LLM models). A model without a pseudonymizer is sent
  directly, with a notice.

### Slice 8b: pseudonymization preview (2.5 days)

Outcome: a message whose text or documents contain values Xolo would replace
for its model is held for review, shown side by side, and sent, edited or
withdrawn by the member.

- First, the model profiles follow Xolo #174, which exposes the LLM models and
  the members' personal models on the provisioning API: an LLM-targeted
  middleware is matched exactly, by the LLM model's ID, instead of counting as
  possible; a personal model (`~/<name>`) gets the profile of its own
  pipeline, read per member in `delegated` mode and used for that member
  alone, so the profile port takes the owner. Team settings are keyed by
  `resource_id`, as every business family, and "Sans pseudonymisation" states
  the configuration, not a behavior.
- `Pseudonymizer` port taking the pseudonymizer steps of the model's profile;
  `internal/adapter/driven/pseudonymizer` (go-anon) translates Xolo's plugin
  configuration into the same recognizer and anonymizer options as the
  plugin; CLI `chat pseudonymization fetch|preview`.
- A model without a pseudonymizer step sends at once. Held `review` status,
  one message in flight per conversation, confirm, withdraw (returned as a
  draft) and edit routes, side-by-side dialog. An engine error or an
  unreadable profile sends the message without preview and logs no text.
- Models baked into the image under `/usr/share/chat/models`.
- Configuration: `CHAT_PSEUDONYMIZATION_ENABLED` (`true`),
  `CHAT_PSEUDONYMIZATION_MODELS_DIR` (`.models`),
  `CHAT_PSEUDONYMIZATION_LANGUAGES` (`fr`).
- Migration `000023_chat_message_review`: `review` status, preview texts and
  replacement counts on messages and attachments.
- Check: held, confirmed, withdrawn, edited, no-plugin, unreadable-profile and
  engine-error paths; Xolo configuration translated into options; `make
  docker-build`.
- Differences from the plan: the review is a card in the thread rather than a
  dialog: the message as written beside its pseudonymized version, each
  document in a disclosure, the values detected and two plain forms, so it
  works without JavaScript. Withdrawing is the edit route: the draft comes back
  in the composer with the documents to attach again, on the new conversation
  page with its model when the message was the only one. The preview applies
  the pseudonymizer steps in order, with the language the plugin would pick
  (the configured one, or the one detected on the member's messages); a
  language the chat did not load sends the message without a preview. Every
  step shows pseudonyms whatever its strategy, since the strategy only changes
  their form at the gateway; MISC is replaced unless skipped, as the plugin
  does. A configuration the plugin refuses, which makes the gateway pass the
  request through, is left out of the preview and makes the profile inexact.
  Sent messages keep the count of the values detected. The migration rollback
  refuses while a message is held. go-anon's language detector adds the
  `whatlanggo` module to `go.sum`, a dependency go-anon already declared.

## Slice 9: managed gateway and member budget (2.5 days)

Outcome: in managed mode each tenant reaches the gateway the console
provisioned, with the member's ID token, and a member sees their own budget.

- App Covenant `gateway` resource (`PUT`/`GET /v1/tenants/{tid}/gateways/{gid}`
  and its collection; `base_url`, `tenant_host`, `auth: id_token`, `status`),
  owned by `control_plane`, event `gateway.updated.v1`, manifest profile
  `chat-v1`.
- `GatewayDirectory` port; `CHAT_XOLO_AUTH=id_token`; the tenant host sent as
  `Host`; a tenant without an active gateway gets an explained failure.
- `/o/{slug}/chat/usage` from `GET /quota`, in `id_token` mode only.
- Migration `000021_tenant_gateways`: one gateway per tenant, purge hook, and
  the ID token with its expiry on handoffs and sessions.
- Check: provisioning tests for the resource, session end at token expiry,
  `make test-contract` with the `chat-v1` profile.
- Differences from the plan: implemented before slice 8, so its migration
  takes number `000021`. `id_token` requires the managed mode, the generic
  OIDC provider as the only identity provider and an empty token and base
  URL. The resource is served on every provisioning listener, `local` and
  read-only in standalone mode; production refuses a plain http `base_url`,
  and it is not part of `provision export`. A sign-in whose ID token expires
  before its handoff completes is refused. A reply generates with the token
  of the request that started it. The budget is a page of its own, linked
  from the account menu, rather than a panel; a reply refused by the gateway
  now asks to sign in again in both modes. The migration rollback refuses
  while gateways exist.
- Later change (console `docs/gateway.md`): the `gateway` resource became the
  App Covenant `service_binding` extension
  (`/v1/tenants/{tid}/service-bindings/{serviceID}`: `endpoint`, `audience`,
  `status`; event `service_binding.updated.v1`), several bindings per tenant,
  read through `CHAT_XOLO_SERVICE`; the chat calls the endpoint directly,
  without a `Host` override. `CHAT_XOLO_AUTH=id_token` became `delegated`:
  the session keeps the access token the provider issued for the binding's
  audience (with Dex, cross-client trust), checked by the
  `GatewayCredentials` port before each call, instead of the ID token, and a
  sign-in accepts an ID token that also names a trusted peer when `chat` is
  its authorized party. Migration `000022_tenant_service_bindings` replaces
  `tenant_gateways`, refusing while any exists, and renames the session token
  columns to `gateway_token`.

## Slice 10: retention and export (1.5 days)

Outcome: conversation data expires after a configurable period, a member can
export all of it, and it is deleted with its member or organization.

- Configuration: `CHAT_CONVERSATION_RETENTION` (default `8760h`, `24h` to
  `87600h`), purged by the worker loop by last activity.
- Export of every conversation of a member in an organization as one Markdown
  archive, from the account menu.
- Deletion cascades through the member and organization purge hooks.
- Migration `000024_chat_retention`: activity index for the purge.
- Update `docs/security-privacy-checklist.md` (chat conversation data) and
  `docs/resource-lifecycle.md`.
- Check: purge boundary tests and export contents.

## Slice 11: contract and resilience (1 day)

Outcome: proof that the chat keeps serving when the console is down and
explains a Xolo outage.

- Integration test in `internal/cli`, part of `make test-integration`: a
  managed instance provisioned through App Covenant serves conversations; with
  the provisioning client gone it keeps serving; with the `httptest` Xolo down
  a reply fails as `unavailable` and the member message is kept.
- CI runs `make test-contract` with the `chat-v1` profile.

## Order and effort

| Slice | Depends on | Days |
|---|---|---|
| 0 Product identity | - | 0.5 |
| 1 Shell and design system | 0 | 2 |
| 2 Runtime branding | 1 | 1 |
| 3 Model catalog and conversations | 1 | 3 |
| 4 Streaming replies | 3 | 1.5 |
| 5 History | 4 | 1.5 |
| 6 Text documents | 3 | 1.5 |
| 7 Office documents | 6 | 1.5 |
| 8a Model profiles | 3 | 1.5 |
| 8b Pseudonymization preview | 6, 8a | 2.5 |
| 9 Managed gateway and member budget | 3 | 2.5 |
| 10 Retention and export | 3 | 1.5 |
| 11 Contract and resilience | 9 | 1 |

Slice 9 is implemented before slice 8. Migrations are numbered in
implementation order.

## Later

- Per-tenant branding, provisioned by the console as an App Covenant resource.
- Pinned conversations; content search; tools; token and cost details per
  reply; changing the model of a conversation; editing a sent message; bulk
  export and delete.
- English UI and translations.
- Links to the Xolo console for tenant owners.
- A read-only, resolved model profile in Xolo (or a provisioning scope
  limited to reads), so the chat drops its provisioning certificate and the
  chain resolution it mirrors (slice 8a).
- Open product questions carried from `../demo/chat-demo/docs/aparte/QUESTIONS.md`
  are answered in the slice they affect.

## Deviations from repository rules (to document when implemented)

1. UI copy lives in message catalogs, French by default (D6). Documented in
   `AGENTS.md` and `README.md`.
2. The access token issued for the gateway is stored with the session in
   `delegated` mode (D2). Documented in `docs/authentication.md` and
   `internal/core/auth/doc.go` (slice 9).
3. go-anon is a GPL-3.0 dependency, and its models (about 72 MB) are in the
   image (D8). Documented in `README.md` (slice 8b).
4. `CHAT_BRAND_*` variables name files read at startup. Documented in
   `README.md`, `internal/config/doc.go` and `docs/branding.md` (slice 2).
5. The chat holds a client certificate of Xolo's provisioning API, which
   grants authority over the whole Xolo instance; the chat only reads.
   Documented in `README.md`, `docs/security-privacy-checklist.md` and
   `internal/adapter/driven/xoloprovisioning/doc.go` (slice 8a).
