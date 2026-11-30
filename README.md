# Beewii Chat

Beewii Chat is a self-hostable, brandable chat client for large language
models reached through the Xolo gateway. Members of an organization hold
conversations with the models their tenant may use, attach documents, and
preview what would be pseudonymized before sending. Prompts and replies go
straight to Xolo: the Beewii console only provisions tenants, members and
gateways out of band. See [Vision](docs/vision.md) for the intent and
[Roadmap](docs/roadmap.md) for the planned slices.

It is a server-first Go application with a Cobra CLI, PostgreSQL row-level
security, tenant and organization provisioning, direct OAuth/OpenID Connect
authentication, templ and HTMX pages, Tailwind CSS, HTTP safety middleware,
and one explicit CI pipeline. It is free software under the
[GNU Affero General Public License v3.0](LICENSE.md),
with a plugin exception; see [License](#license).

A tenant is the customer, configuration, and isolation boundary. An
organization is a workspace inside one tenant. Accounts, organizations, and
memberships are tenant-scoped. Provider identities belong to a minimal global
principal, and browser sessions are global records bound to one exact hostname.
Authorization has two orthogonal axes: a tenant role (`owner`, `member`)
supervises the tenant without reading any organization's contents, and an
organization role (`owner`, `admin`, `member`) applies inside one organization.
Every tenancy change is recorded in an append-only audit trail. No billing,
tenant-specific identity provider or background-job abstraction is included.
Scheduled resource deletion requires retention and an explicit export receipt
before the worker purges data; see [Resource lifecycle](docs/resource-lifecycle.md).

## Local development

Requirements are Go 1.27.3, Node.js 24, Docker with Compose, Bash, and Make.

```sh
make setup
make dev
```

`make dev` recreates generated assets, starts PostgreSQL and Mailpit, ensures
the four development database roles, applies migrations, and starts the HTTP
server, Tailwind watcher, and access-email worker. It deliberately provisions
no tenant: the first standalone journey uses the platform console. Set
`CHAT_DEV_PLATFORM_ADMIN_EMAIL` to the verified email returned by a local
provider, sign in at the base URL, then create the first tenant and owner. Each
new standalone tenant starts with one active `home` organization named `Home`;
the first owner receives `tenant:owner` and an active `org:owner` membership.
When the platform administrator uses their own verified email as that owner,
the account is linked to the current principal immediately and the tenant is
available from the existing selector without another authentication. This
does not derive tenant permissions from `admin:platform`; the roles remain
independent. The access email is queued in both the self-owned and invited-owner
flows.
`.localhost` and all its descendants resolve to the loopback address in modern
browsers and operating systems.

| Service | URL |
|---|---|
| Shared application and OIDC callbacks | <http://localhost:8080> |
| Mailpit | <http://localhost:8025> |

For GitHub development, register exactly
`http://localhost:8080/oauth/github/callback`. Google uses
`/oidc/google/callback`; generic OIDC uses `/oidc/callback`. Direct GitHub and
Google providers are rejected in production. See
[Authentication](docs/authentication.md).

`make setup` and `make dev` create `.env` from `.env.dist` only when it is
missing. The Go process never reads `.env`; outside Make, inject `CHAT_*`
variables with the shell, orchestrator, or secret manager.

## Commands and verification

```sh
go run ./cmd/chat serve
go run ./cmd/chat worker
go run ./cmd/chat migrate up
go run ./cmd/chat migrate down
go run ./cmd/chat migrate down --all
go run ./cmd/chat migrate version

go run ./cmd/chat provision ensure \
  --tenant-id 00000000-0000-0000-0000-000000000101 \
  --tenant-slug demo --tenant-name "Demo tenant" \
  --domain demo.localhost \
  --organization-id 00000000-0000-0000-0000-000000000102 \
  --organization-slug main --organization-name "Main organization"

go run ./cmd/chat pseudonymization fetch
go run ./cmd/chat pseudonymization preview --config node.json < message.txt

go run ./cmd/chat version
```

`pseudonymization fetch` downloads the go-anon models of
`CHAT_PSEUDONYMIZATION_LANGUAGES` into `CHAT_PSEUDONYMIZATION_MODELS_DIR`
(`make models`, which `make setup` runs); `pseudonymization preview` reads a
text on standard input and prints its pseudonymized version and the values it
replaces, with the configuration of a pseudonymizer node of Xolo (`--config`,
a JSON file) or its defaults. It is a local diagnostic: it prints the values it
finds and logs nothing.

The optional member group requires `--member-id`, `--member-email`, and
`--member-display-name` together. `--member-tenant-role` and
`--member-organization-role` both default to `owner`: nothing else can appoint
the first tenant owner, and without one the tenant console has no reachable
route. The command uses `CHAT_PROVISIONING_DATABASE_URL`, composes the same
ensure use cases as the JSON API, and never prints email or display name.

Common Make targets:

```sh
make tools
make models
make up
make roles
make down
make generate
make proto
make proto-check
make plugins
make plugin-example
make assets
make fmt
make vet
make lint
make architecture
make test
make test-integration
make test-contract COVENANT_DIR=../app-covenant
make build
make docker-build
make verify
make release RELEASE=patch
```

`make proto` regenerates the plugin SDK gRPC code in `pkg/pluginsdk/pluginv1`
with buf and the pinned protoc plugins; no system `protoc` is needed.
`make proto-check`, part of `make verify`, fails when the committed code is
stale. The SDK is a nested module, so `fmt`, `vet`, `lint`, `vuln` and `test`
run in it too, and `make architecture` also runs `scripts/check-pluginsdk.sh`:
the SDK depends on no root package, shares the root Go version and plugin
stack, carries the Apache-2.0 SPDX header on every hand-written source, its
proto declares no option such as `go_package`, and its generated code names
no module path.

`make plugins` builds every bundled plugin under `plugins/` into
`bin/plugins/`; `make build` and `make verify` run it, and `make dev` rebuilds
the plugins and restarts `serve` after any Go, module or `pkg/pluginsdk/`
change, since bundled plugins may import `internal/`. `make plugins` also
removes every other file from `bin/plugins`, which holds bundled plugins only.
`.env.dist` points `CHAT_PLUGINS_DIR` at `bin/plugins`; an existing `.env`
needs `CHAT_PLUGINS_DIR=./bin/plugins` added by hand. A Dependabot update of
the protobuf generators needs `make proto` committed on its branch. The image
builds the same plugins into `/plugins`, owned by root and read-only (`0555`),
and sets `CHAT_PLUGINS_DIR=/plugins`: the `nonroot` user runs them but cannot
change them. Set `CHAT_PLUGINS_DIR` to an empty value to disable them. The
tenant console lists the loaded plugins at `/admin/plugins`, and a plugin with
pages opens at `/plugins/<name>/` for the tenant owner; the bundled `example`
shows a greeting setting and a write-only token, which needs
`CHAT_PLUGINS_SECRET_KEY`. These hosted plugins are distinct from the Xolo gateway plugins that pseudonymize or
filter a request inside the gateway. See [Plugins](docs/plugins.md).

`make test-integration` owns an isolated `postgres-test` Compose service with a
tmpfs data directory and fixed test-only roles. It always removes the service.
`make verify` includes this gate, so Docker is an explicit verification
dependency. The GitHub Actions jobs call the same repository targets, except
that the `image` job builds the same Dockerfile through Buildx to use its cache.

CI keeps one cache per job for the Go modules, `.tmp/go-build` and
`.tmp/staticcheck`, keyed on the Go version and both `go.sum` files, and the
BuildKit layers of the image in the GitHub Actions cache. Tests that depend on something
outside the Go test cache, such as a database, must pass `-count=1` to keep
running against a restored cache.

## Release

`make release RELEASE=patch` (or `minor`, `major`, or an explicit
`vX.Y.Z[-prerelease]`) runs `scripts/release.sh`. On a `main` without
uncommitted changes and equal to `origin/main`, it computes the next version
from the latest stable `vX.Y.Z` tag, refuses a version that is not greater or
already exists, asks for confirmation (`RELEASE_YES=1` skips it), then pushes
two annotated tags on the same commit atomically: `vX.Y.Z` for the
application and `pkg/pluginsdk/vX.Y.Z`, so that third-party plugins can
`go get` the SDK at that version. A v2 or later release needs the SDK module
path to end in `/v2` first.

The `vX.Y.Z` tag starts the [release workflow](.github/workflows/release.yaml).
It checks that the tag points to a commit of `main`, builds the image with the
version, commit and date of the tag, scans it like the `image` CI job, and
only then pushes it to `ghcr.io/beewii/chat` with provenance and SBOM
attestations, and with a GitHub build attestation that anyone can check with
`gh attestation verify oci://ghcr.io/beewii/chat:1.4.2 -R beewii/chat`. The
CycloneDX SBOM is also uploaded as a workflow artifact. A release `v1.4.2` is
tagged `1.4.2`, `1.4`, `1` and `latest`; a `v0` release gets no major tag, and
a prerelease only its exact version. The image is public:
`docker pull ghcr.io/beewii/chat:1.4.2`. GHCR creates a new package as
private, so set its visibility to public once, in the package settings, after
the first release. Deploy it with `CHAT_SOURCE_URL` set to the source of the tag, such as
`https://github.com/beewii/chat/tree/v1.4.2`.

## Architecture

```text
cmd/chat/                                  entry point
internal/core/auth/                           tenant accounts, provider flows, handoffs, sessions
internal/core/platform/                       standalone tenant lifecycle
internal/core/accessmail/                     bounded access-email delivery
internal/core/tenancy/                        tenants, domains, organizations, memberships, teams
internal/core/chat/                           conversations, replies, service bindings, member budget, model profiles, gateway failure kinds
internal/adapter/driven/persistence/          pgx stores, tenant transactions, embedded migrations
internal/adapter/driven/documents/            text of attached text, Markdown, CSV, Word, OpenDocument and PDF documents
internal/adapter/driven/pseudonymizer/        go-anon preview of Xolo's pseudonymizer, and its models
internal/adapter/driven/github/               direct GitHub OAuth adapter
internal/adapter/driven/oidc/                 Google and generic OIDC adapter
internal/adapter/driven/smtp/                 informational access email
internal/adapter/driven/xolo/                 Xolo model list, streamed completions and member quota
internal/adapter/driven/xoloprovisioning/     what Xolo applies to each model, read from its provisioning API
internal/adapter/driven/rag/                  RAG collections and passages, read with the member's token
internal/adapter/driven/pluginhost/           plugin processes started by serve
internal/adapter/driving/http/                public host routing and server-rendered pages
internal/adapter/driving/http/components/     application shell and page building blocks
internal/adapter/driving/http/ui/             shadcn-templ primitives copied by its CLI
internal/adapter/driving/provisioning/        mTLS JSON control plane
internal/cli/                                 commands, composition, and coordinated lifecycle
internal/config/                              CHAT_* configuration
internal/i18n/                                embedded message catalogs and language negotiation
pkg/pluginsdk/                                plugin SDK, a nested Apache-2.0 module
plugins/                                      bundled plugins, AGPL package main
assets/                                       embedded CSS, fonts, scripts, HTMX, and the shadcn-templ bundle
docs/                                         extension and operational guidance
```

Core contexts do not import each other. HTTP, CLI, and persistence compose them
through narrow consumer-owned contracts. `make architecture` enforces that
core code imports only the standard library and packages from its own bounded
context.

Every tenant-scoped store operation begins a pgx transaction, calls
`set_config('app.tenant_id', tenantID, true)`, performs its reads or writes,
then commits or rolls back. The value is transaction-local and cannot leak to
a reused pooled connection. PostgreSQL enables and forces RLS on accounts,
organizations, memberships, teams, team memberships, chat conversations and
messages, service bindings, and tenant audit events. Missing context denies
access. Global identity tables are reached through narrow principal-scoped
functions and never expose organization data.

## Public host routing

Host dispatch happens before session authentication:

- the hostname in `CHAT_BASE_URL` is the shared application and callback origin;
- an active `tenant_domains` row identifies a tenant host;
- malformed, unknown, suspended-tenant, and suspended-domain hosts receive the
  same 404 response;
- health, assets and brand files remain globally reachable.

Resolutions are memoized for `CHAT_TENANT_CACHE_TTL`, unknown hostnames
included, so a request flood cannot turn into one query per request. A
provisioning change becomes visible after at most that window.

Tenant routes:

| Route | Purpose |
|---|---|
| `GET /` | redirect to sign-in or the zero/one/many organization outcome |
| `GET /sign-in` | list configured instance-wide providers |
| `POST /sign-in/{provider}` | create a hostname-bound sign-in start |
| `GET /auth/complete` | consume a one-minute browser-bound handoff |
| `POST /sign-out` | delete the tenant session and optionally end the provider session |
| `GET /organizations` | choose from active accessible organizations |
| `GET /o/{organizationSlug}/` | organization landing page; redirects to the chat when a gateway is configured |
| `GET` and `POST /o/{organizationSlug}/chat` | new conversation: model choice and first message, for `use_chat` |
| `GET /o/{organizationSlug}/chat/{conversationID}`, `POST .../messages` | a member's own conversation and its next message, for `use_chat` |
| `GET /o/{organizationSlug}/chat/{conversationID}/replies/{replyID}/stream` | server-sent events of a reply as it generates |
| `POST .../replies/{replyID}/stop`, `.../regenerate`, `.../generate` | stop a reply, regenerate the latest one, resume one whose generation vanished |
| `GET /o/{organizationSlug}/chat/search?q=` | search the member's conversations by title |
| `GET /o/{organizationSlug}/chat/usage` | the member's own budget, in `delegated` mode only |
| `GET /o/{organizationSlug}/chat/usage/today` | the sidebar's preview of the day's budget, an HTML fragment, empty when the gateway does not report it; `delegated` mode only |
| `GET .../{conversationID}/rename`, `POST .../title` | rename a conversation (80 characters at most) |
| `GET` and `POST .../{conversationID}/delete` | confirm, then delete a conversation and its messages |
| `GET .../{conversationID}/export` | download a conversation as Markdown |
| `GET` and `POST /o/{organizationSlug}/members` | organization member list and changes, for `org:owner` and `org:admin` |
| `GET` and `POST /o/{organizationSlug}/teams`, `/teams/{teamSlug}`, plus `POST .../status`, `.../delete`, `.../members` and `.../members/{userID}/delete` | flat teams of organization members, for `org:owner` and `org:admin` |
| `GET /admin` | tenant console: organizations, for `tenant:owner` |
| `GET` and `POST /admin/organizations` and `/admin/organizations/{organizationSlug}/status` | create and suspend organizations |
| `GET` and `POST /admin/organizations/{organizationSlug}/members` | supervise one organization's memberships |
| `GET` and `POST /admin/accounts`, plus `POST /admin/accounts/{userID}/status` and `/role` | pre-provision accounts, lifecycle, and tenant role |
| `GET /admin/audit` | append-only tenancy audit trail |

The tenant console never reads an organization's contents. `GET /o/{slug}/`
requires an active membership, so a `tenant:owner` without one gets the same
404 as anybody else; granting itself a membership is how it gains access, and
that grant appears in the audit trail. The standalone bootstrap grants only the
first owner access to `Home`; because it is then the account's sole accessible
organization, `GET /` redirects directly to `/o/home/`. Standalone enables
console writes by default; managed defaults to control-plane writes and never
creates an implicit organization or membership. `CHAT_RESOURCE_OWNERSHIP`
overrides ownership by resource type; reads and the audit trail remain available.

Teams group members of one organization. They are flat, carry no roles and
grant no access by themselves; `manage_teams` (held by `org:owner` and
`org:admin`) manages them. A team membership requires the account's
organization membership in the same organization, whatever its status, and
removing that membership removes the account from its teams with one
`team_membership.deleted` fact per team. Suspension never cascades. A team can
be deleted only once it has no members. The `team` and `team_membership`
ownership keys are independent; neither enables platform administration.

An `admin:platform` may supply their own verified principal email as the first
owner during standalone tenant creation. That exact account is linked at
creation and appears immediately in `GET /tenants`; a different owner email
stays unlinked until a provider returns that verified email. Platform authority
alone still grants no tenant or organization access.

The base origin also serves `GET /tenants`, tenant selection, the invisible
`GET /oidc/continue` bridge, generic `GET /oidc/callback`, and the
development-only Google and GitHub callbacks. The bridge atomically consumes
the sign-in start, sets the base-origin browser binding, and immediately
redirects to the configured provider. When local administration is enabled, the base origin serves
`/platform` for tenant creation, domain/tenant suspension, and initial-email
status. Every initiating host, including the base origin, consumes its own
handoff and creates its own hostname-bound session. Redirect origins use
configuration, never raw `Host`.

## Interface

Pages are server-rendered in the request language (see Localization), with
the formal register. Signed-in tenant
pages share one application shell: a 260 px sidebar with the brand, the
primary actions (new conversation, search with `Ctrl K`), the scrolling
history, whose entries open a menu (rename, export, delete), the day's budget
and the account menu (the organizations from two on, the management pages the
roles permit, usage, theme, tenant console, sign-out). Collapsed, it is a
52 px rail of icons with tooltips, kept by the `sidebar_state` cookie; below
768 px it becomes a 300 px sheet. Pages outside an organization (the
organization choice and the tenant console) show in the sidebar the last
organization visited, kept by the `last_organization` cookie
(`__Host-last_organization` outside development) and checked against the
person's memberships on every use, else the first organization they belong
to; without a membership the sidebar shows none. Sign-in, tenant choice and notices use a centered card; the platform
console has its own header. Every shell names the configured brand and links
to the source code, as the AGPL requires. Every action works without
JavaScript: form choices are native selects, and the account menu falls back
to plain links, repeated in the main region on narrow screens.

The UI composes shadcn-templ v2 primitives, copied into
`internal/adapter/driving/http/ui/` by its CLI (`components.json`, `go tool
shadcn-templ add <name>`). `make generate` runs `templ generate` and
`shadcn-templ bundle`, which writes the component JS bundle to `assets/js/ui/`;
the shared layout mounts it once with `@ui.Scripts()`. `assets/js/theme.js`
applies the stored light or dark theme before the first paint and
`assets/js/shell.js` runs the account menu and its organization choice;
`assets/js/chat.js` adds copy buttons, Enter to send, a transcript that
follows a streamed reply, and the model and collection pills over their native
selects. The htmx SSE extension is vendored with htmx.
CI warns through `make shadcn-templ-latest` when a newer shadcn-templ version
exists: upgrade with `go get github.com/axadrn/shadcn-templ/v2@latest`, then
re-add the copied primitives with `--overwrite`.

The theme has three layers: `assets/css/theme/palette.css` holds raw values
(the palette of the design system v2 by default), `assets/css/theme/tokens.css`
maps them to semantic roles for light and dark (`primary` is the ink action,
`brand` the blue of links, focus, selection and sending, with translucent
`*-soft` and `*-border` veils and `*-strong` text per status), and
`assets/css/globals.css` holds the application rules. Schibsted Grotesk and
Geist Mono (SIL Open Font License) are vendored under `assets/vendor/fonts`,
since the CSP allows same-origin fonts only. Edit
`.templ` and the CSS sources, then use repository generation targets; do not
edit generated templ, the bundle or compiled CSS. `make assets` copies htmx,
its SSE extension and the fonts from the pinned npm packages into
`assets/vendor/`, which is not committed.

## Localization

The interface and the access email are available in English, French, and
Spanish; French stays the default. Each request resolves its language once,
in this order: the signed-in member's account locale, the locale cookie set by
the language switch (the account menu, or under the card of the sign-in and
notice pages; `POST /locale`), the `Accept-Language` header, then
`CHAT_DEFAULT_LOCALE`. An account locale Chat does not offer (`pt-BR`) is kept
and served in the closest supported language, or in `CHAT_DEFAULT_LOCALE`
without a close one. Responses carry `Content-Language` and
`Vary: Accept-Language, Cookie`. Signed out, `POST /locale` sets the cookie
only. Signed in, it also writes the account locale (`users.locale`), whoever
owns the `member` family: it is the one member field a person changes in Chat,
and every other account write stays refused under control-plane ownership.
The write, its `account.updated` audit fact, and the `member.updated.v1`
publication, which carries the browser request's own Chat-generated request
ID, commit together; choosing the stored value again changes nothing. A
control-plane PUT later replaces the value like any member field. The access email uses
`CHAT_DEFAULT_LOCALE`. Logs, the CLI, and the provisioning API stay in
English. Templates and handlers reference stable message keys, never literal
copy; the scripts read theirs from the `client-messages` JSON block of each
page. English (`internal/i18n/locales/en.json`) is the source catalog; to add
a language, copy it to `internal/i18n/locales/<tag>.json`, named after the
canonical BCP 47 tag, and translate every value. Tests fail on a missing or
unused key or a changed formatting verb.

## Chat

Every organization role holds the `use_chat` permission. A member opens
`/o/{slug}/chat`, picks one of the chat models Xolo lists in the composer's
model dialog, searchable and filtered by declared capability (its declared
description, capabilities, context and price, and what the gateway does with
its messages; a native select without JavaScript,
a plain label when only one model is offered; `CHAT_XOLO_DEFAULT_MODEL` is
preselected when listed), and sends a message. Each later message may go to
another model: the composer of a conversation preselects the model of its
latest message, says that another one receives the whole conversation, and
offers another when Xolo no longer serves it. The composer is a floating
card with round attach, send and stop actions; the draft stays editable while
a reply generates, and the conversation follows the reply with the
message-scroller primitive, with "Aller à la fin" once the member scrolls up.
Conversations are private to one member of one organization and are kept
across reloads.

The sidebar lists the member's 50 most recent conversations, grouped as today,
the previous seven days and older, by calendar day in the server's time zone
(set `TZ`, for example `TZ=Europe/Paris`; the image holds the time zone
database). `Ctrl K` opens a search dialog on every chat page: the recent
conversations of the sidebar, grouped the same way, filter as the member
types, arrows move and Enter opens one. Its footer leads to the search page,
which also serves without JavaScript or from a link: it finds conversations
by title, ignoring case, among all of the member's conversations, highlights
the words found, lists the 50 most recent that match and follows the typing
with htmx. A conversation can be renamed in place, from the
sidebar or the header (the rename page stays the fallback), which keeps its
place in the list, exported as Markdown, or deleted with its messages after a
confirmation dialog; with JavaScript, the deletion waits eight seconds and can
be undone from a notification. A conversation that does not exist renders as
an empty state inside the shell, with a 404. The composer keeps an unsent
draft per account and conversation in the browser's `localStorage`, removed
once the server accepts the message and at sign-out.

The server stores the message with a pending reply, redirects to the
conversation and generates the reply in the background: it asks Xolo
(`POST /chat/completions`, streamed) with the full history, and the page
streams the reply as it comes (server-sent events through the htmx SSE
extension), then renders it as sanitized Markdown with copy buttons. Leaving
the page does not stop the reply; a reload follows it again, and a member
follows at most 16 replies at once. A member generates at most four
replies at once per instance; beyond that, a new message is refused and
given back as a draft. Without
JavaScript the page refreshes until the reply is stored. A reply can be
stopped, keeping its partial text, and the latest one regenerated for the same
history. Replies are generated by the instance that received the message:
another instance shows its result once stored, and Stop reaches only the
instance generating it, or stops a reply whose instance vanished. A reply ends complete, failed with
its kind (gateway unavailable, credentials rejected, quota or rate limit,
model no longer served, conversation longer than the model reads) or stopped
by the member, at shutdown or at 1 MiB with its partial text; the
member message is never lost, and the next message can be sent. One reply runs
per conversation, claimed for a lease, so a pending reply whose generation
vanished in a restart can be resumed from the conversation. At shutdown,
`CHAT_SHUTDOWN_TIMEOUT` is one budget for the HTTP servers and then for storing
the stopped replies: a reply its end leaves pending is taken over once its
lease expires. When Xolo cannot
list models, conversations stay readable and the composer explains why it is
disabled. Without `CHAT_XOLO_API_TOKEN`, the chat pages say that no gateway is
configured. Prompts and replies are never logged; logs carry conversation IDs,
model names and gateway errors only.

Each reply is named after the model of the message it answers, and also
keeps the model Xolo reports serving it, the `model` of its stream chunks,
which its header shows beside it when they differ: for a virtual model such as a smart router, the provider
identifier of the model its pipeline chose (for example
`default-smart via mistral-small-latest`). This is the provider's identifier as
Xolo reports it, not the Xolo model name, and when a pipeline falls back to
another candidate Xolo still names the first one. The Markdown export shows it
on the reply's speaker line.

With `CHAT_XOLO_AUTH=delegated` (managed mode only), the chat has no gateway
of its own: each tenant reaches the endpoint of the service binding the control
plane wrote for the `CHAT_XOLO_SERVICE` application (default `xolo`), through
the App Covenant service binding extension
(`PUT /v1/tenants/{tenantID}/service-bindings/{serviceID}`: `endpoint`,
`audience`, `status`). The chat calls that endpoint directly with the
signed-in member's access token, issued by the identity provider for the
binding's audience, so Xolo applies that member's rights and quotas. The chat
reads each binding by tenant and service ID, so a missing or suspended binding
of another service leaves the gateway's untouched. With Dex,
add `audience:server:client_id:xolo` to `CHAT_AUTH_OIDC_SCOPES` and
`trustedPeers: [chat]` to the `xolo` client. A tenant without an active
binding, or a session without a token for its audience, is explained in the
chat pages; the conversations stay readable. See
[Authentication](docs/authentication.md#delegated-gateway-access-deviation) for
the stored token.

With `CHAT_RAG_SERVICE` set (delegated mode only), a member may address each
message to one RAG collection they can read, chosen beside the model; a
conversation preselects the collection of its latest message. The chat
follows the tenant's binding to that application, written by the control
plane like the gateway's, and calls
RAG's retrieval API there with the same access token: its audience must also
include the RAG binding's, so with Dex add `audience:server:client_id:rag` to
`CHAT_AUTH_OIDC_SCOPES` and `trustedPeers: [chat]` to the `rag` client;
sessions opened before then sign in again. The chat pages list the
collections as they render, within three seconds. Without a RAG binding,
with a suspended one or no readable collection, no choice shows; when RAG
cannot be read, the page says so, a new conversation starts without a
collection and a further message keeps its conversation's.
The chat stores the collection's ID and name with each message, never a
passage.

For a message addressed to a collection, every reply, regenerations and
resumptions included, first retrieves up to six passages from RAG with that
message as typed (without its documents, cut to 2,000 characters). The request to Xolo
then carries a system turn with the citation rules, the history, and the
numbered passages after the last message, for that request only: neither the
rules nor the passages are stored, logged or exported. The reply cites them as
`[n]`, and the chat keeps, per reply, the references of the cited passages
only (number, document name, path, source name, collection name), shown as
source cards under the reply, which each `[n]` chip links to, listed in the
Markdown export, and deleted with the reply.
Without a passage the model gets the rules and says the sources do not hold
the answer. When RAG cannot answer or the collection is no longer readable,
the reply fails with an explanation and nothing is sent to Xolo. The
pseudonymization preview covers what the member typed; the passages reach the
model through Xolo, whose own pseudonymization applies to them. In this mode only, the account menu leads to
`/o/{slug}/chat/usage`: the member's own budget in the organization per day,
month and year, read from Xolo's `GET /quota` each time the page opens, as a
gauge per period, the pace of the month (average per day, days before the
renewal) and the prices of the offered models from `GET /models`. It is the
personal budget or the member's share of the organization's, never the
organization's whole budget; with the application token, Xolo would report the
token's owner, so the page does not exist. The sidebar previews the day's
budget between the history and the account: htmx loads it after the page from
`/o/{slug}/chat/usage/today`, so a slow gateway never holds a page up, and the
preview disappears when the budget is not reported.

A message carries up to five documents: plain text (`.txt`), Markdown (`.md`,
`.markdown`) or CSV (`.csv`) in UTF-8, Word (`.docx`), OpenDocument text
(`.odt`) or PDF, together at most `CHAT_MAX_ATTACHMENT_BYTES`, each read to at
most `CHAT_MAX_DOCUMENT_TEXT_BYTES` of text. Office documents are recognized by
their signature, whatever their name; a scanned PDF is refused, since no
optical character recognition runs, as are protected or damaged documents. The model reads each document after its message as
`<document index="1" format="csv">...</document>`, numbered in order, without
its file name. The text read is kept with the message, and its name, format and
size are shown on it; the file itself is never stored: the composer routes
read it in memory, and an office document is written for the time of its
reading to a temporary file only the server can read, removed at once. The
server therefore needs a writable temporary directory (`TMPDIR`, `/tmp` by
default; mount a `tmpfs` there with a read-only root file system). The go-anon
readers (GPL-3.0) read office documents, which the AGPL license allows. A refused document is named, the message is
given back and the files chosen are listed to attach again. Only the multipart
posts of the two composer routes may send more than 1 MiB, and only once
authorized do they get two minutes to send it.

### Model profiles

With `CHAT_XOLO_PROVISIONING_URL` set, the chat reads what Xolo applies to the
requests of each model it lists: the plugin steps of the middlewares wrapping
the model and of its virtual or personal model pipeline, in the order they
run, with their configuration (never their secrets). It needs a Xolo that
serves the `llm-models` and `personal-models` provisioning families (Xolo
#174); an older one leaves every profile unavailable. The composer of a new conversation then
says whether the gateway is configured to pseudonymize the messages of the
selected model, and the model list says it for each model; an open
conversation does the same. The status is an icon next to the model
in the composer, a checked shield when a pseudonymizer step is found (a
middleware around the model or a plugin of its virtual model), a crossed grey
one otherwise, its label in a tooltip. The notice describes the configuration,
never a guarantee: when its pseudonymizer fails, Xolo passes the message
through as typed. The first consumer of these profiles is the pseudonymization preview;
another consumer reads the steps of its own plugin the same way.

The chat reads Xolo's provisioning API (its own listener, mutual TLS 1.3 only)
with a client certificate whose URI SAN Xolo lists in
`XOLO_PROVISIONNING_API_AUTHORIZED_URIS`; give the chat its own URI. That
certificate may administer the whole Xolo instance, so the chat only sends
`GET` requests; see
[Security and privacy](docs/security-privacy-checklist.md). For each
organization a model belongs to, one read takes its teams, team settings,
middlewares, LLM models and virtual models, all pages, within fifteen seconds,
and serves every model of the organization for `CHAT_XOLO_PROFILE_TTL`; the
personal models of a member are read the same way, for that member alone; a configuration
changed in Xolo shows after that delay at most. A page waits three seconds at
most for the profiles of its models; a read it stops waiting for goes on in
the background for the next pages. While a read is running, the previous
configuration serves; a failed read keeps it and is retried after ten
seconds, and a model whose configuration was never read is shown as unknown.
A configuration no read confirmed for twice `CHAT_XOLO_PROFILE_TTL` never
states that the gateway pseudonymizes: the notice then says it only may.
In `delegated` mode the gateway tenant has the chat tenant's ID, as the
control plane provisions both; in `api_token` mode it is the tenant whose slug
is `CHAT_XOLO_PROVISIONING_TENANT`. The provisioning API must belong to the
Xolo instance that serves the chat's requests: the one `CHAT_XOLO_BASE_URL`
names, or in `delegated` mode the one every `CHAT_XOLO_SERVICE` binding
reaches, each tenant through its own host. A binding to another Xolo instance
would show the configuration of the wrong gateway.

The chat resolves the chain as Xolo does: the model is the virtual model of
its name, otherwise the enabled LLM model of that proxy name; the
organization's middlewares that apply to all models or target it, then those
of the model's team, each by priority then name, then the virtual model's
pipeline and the virtual model it names; a model fallback ends the chain,
since Xolo tries real models from it. No middleware wraps a personal model
(`~/<name>`): its pipeline runs, then the personal model it names. Personal
models are read in `delegated` mode only, where the member's chat ID is their
member ID at Xolo; with the application's token they belong to the token's
owner and are shown as unknown. Models named at run time, a model a personal
pipeline names in an organization that has a virtual model of that name (Xolo
resolves it in the organization of the request's token) and cycles are not
resolved either: the notice then says the pseudonymization is only possible.

### Pseudonymization preview

With the model profiles read, a message whose text or documents hold values
the gateway is configured to replace for its model is held for review before
anything is sent: the conversation shows it as written beside its
pseudonymized version, document by document, with the values detected, and
the member sends it as written, or takes it back to edit, with its documents to
attach again. Sending it sends the texts as typed and read: Xolo pseudonymizes
them itself. One message at a time is in flight per conversation, held or
awaiting its reply. A model without a pseudonymizer step, or whose steps
Xolo cannot use, sends at once; an unreadable profile or a preview that fails
sends without a preview and logs the error only, never the text. Sent messages
keep the values detected: their count unfolds into the list of the review.
The review is a card in place of the message: a summary naming the model with
the values counted per kind, the two versions (side by side, or one at a
time with a segmented choice below 768 px when JavaScript runs), each document
folded with its count, the values grouped by kind, each beside the short
name of its pseudonym, and the two actions in a footer that stays in view.

The preview runs go-anon (GPL-3.0) in the chat with the configuration of each
pseudonymizer step of the model's profile, decoded and refused as Xolo's
plugin does, the same recognizer options in the same order, and the same
language choice: the configured language, or the one detected on the member's
messages, oldest first, up to 4,000 bytes. The steps apply in order, as the
gateway's nodes do. It shows pseudonyms whatever the step's strategy, which
only changes their form at the gateway. Its models are those of
`CHAT_PSEUDONYMIZATION_LANGUAGES` (default `fr`; the French ones take about
72 MB on disk and 160 MiB of memory), loaded at startup from `CHAT_PSEUDONYMIZATION_MODELS_DIR`
(`make models` fills `.models`, one directory per language; the image holds
them under `/usr/share/chat/models`, for its `PSEUDONYMIZATION_LANGUAGES`
build argument, with go-anon's license under `/usr/share/doc/chat`). A message Xolo would read
in a language the chat did not load is sent without a preview. The models come
from the latest go-anon-resources release, which may differ from the gateway's
models, so the preview may differ from the gateway, as its notice says.
`CHAT_PSEUDONYMIZATION_ENABLED=false` turns the preview off; without
`CHAT_XOLO_PROVISIONING_URL` there is no preview, since the profiles carry the
configuration.

## Branding

One image serves any brand: the deployment names and styles the product at
runtime, and no template, stylesheet or core package names a brand.
`CHAT_BRAND_NAME` (default `Chat`) and `CHAT_BRAND_TAGLINE` appear in every
shell, page title and access email. The optional logo, favicon, stylesheet and
assets directory are files the server reads once at startup; an invalid file
stops `serve`. They are served under `/brand/` from memory, the logo, favicon
and stylesheet with content-hashed URLs. The stylesheet loads after
`output.css` and overrides the `--palette-*` variables; it must stay within
the same-origin CSP, so fonts and images it uses come from the assets
directory through relative URLs. `CHAT_SOURCE_URL` is the source link shown on
every page. `CHAT_CONSOLE_URL` turns the sidebar head into an application
switcher that lists the chat, then a plain link to the management console
named by `CHAT_CONSOLE_NAME`; the link carries no token or conversation and is
repeated in the navigation shown without JavaScript. See
[Branding](docs/branding.md) for the variables, the theme variables and the
BeeWii brand pack.

## Database roles and configuration

The database role names are fixed:

- `chat` owns and runs migrations;
- `chat_app` runs the public data plane and is `NOBYPASSRLS`;
- `chat_provisioner` runs the control plane and CLI and is `NOBYPASSRLS`;
- `chat_webhook` runs managed delivery and is `NOBYPASSRLS`, without access
  to accounts, sessions or public application data.

Roles are a deployment prerequisite, not a migration step. Migration `000004`
aborts when any of the three roles is missing, so create them and their
credentials before running migrations, in every environment including a fresh
install. The migration grants minimum table/function privileges; it does not
create credentials. Migration `000011` additionally requires the fourth role;
create it with CONNECT on the database and USAGE on public before upgrading.
Production configuration requires four distinct PostgreSQL usernames and
`sslmode=verify-full` on all four URLs. Principal account resolution uses hardened,
fixed-search-path functions that are not executable by `PUBLIC`.

`scripts/postgres/ensure-roles.dev.sql` covers local development only: it sets
well-known passwords published in this repository and resets them on every run.
`make dev` applies it through Compose. Production creates the roles with real
credentials by another means.

Important variables:

| Variable | Default |
|---|---|
| `CHAT_HTTP_ADDRESS` | `:8080` |
| `CHAT_DATABASE_URL` | local `chat_app` URL |
| `CHAT_DATABASE_MIGRATION_URL` | local `chat` owner URL |
| `CHAT_PROVISIONING_DATABASE_URL` | local `chat_provisioner` URL |
| `CHAT_DATABASE_MAX_CONNS` | `0` (pgx default) |
| `CHAT_DATABASE_AUTO_MIGRATE` | `true` |
| `CHAT_DELETION_RETENTION` | `720h`; one second through 3650 days, fixed at deletion |
| `CHAT_PURGE_POLL_INTERVAL` | `1m`; one second through one hour |
| `CHAT_DEPLOYMENT_MODE` | `standalone` (`standalone` or `managed`) |
| `CHAT_RESOURCE_OWNERSHIP` | empty; comma-separated `resource:local` or `resource:control_plane` overrides |
| `CHAT_BASE_URL` | `http://localhost:8080` |
| `CHAT_SESSION_TTL` | `336h` |
| `CHAT_DEFAULT_LOCALE` | `fr`; must name a catalog in `internal/i18n/locales` |
| `CHAT_PLUGINS_DIR` | empty (plugins disabled) |
| `CHAT_PLUGINS_START_TIMEOUT` | `10s`; one second through two minutes |
| `CHAT_PLUGINS_RESTART_COOLDOWN` | `30s`; one second through one hour |
| `CHAT_PLUGINS_MEM_LIMIT` | empty, or a `GOMEMLIMIT` size such as `512MiB` |
| `CHAT_PLUGINS_SECRET_KEY` | empty (plugin secrets refused), or standard base64 of 32 bytes |
| `CHAT_TENANT_CACHE_TTL` | `5s` (`0` disables, maximum `1m`) |
| `CHAT_AUTH_OIDC_PLATFORM_PERMISSIONS_CLAIM` | `permissions` |
| `CHAT_DEV_PLATFORM_ADMIN_EMAIL` | empty; development only |
| `CHAT_AUTH_REQUEST_TTL` | `10m` |
| `CHAT_AUTH_HANDOFF_TTL` | `1m` (maximum one minute) |
| `CHAT_AUTH_DISCOVERY_TIMEOUT` | `10s` |
| `CHAT_AUTH_PROVIDER_TIMEOUT` | `15s` |
| `CHAT_AUTH_RATE_LIMIT_PER_CLIENT` | `30` per tenant, client, and minute |
| `CHAT_AUTH_RATE_LIMIT_GLOBAL` | `6000` per tenant and minute |
| `CHAT_TRUSTED_PROXIES` | empty (direct exposure, forwarding headers ignored) |
| `CHAT_PROVISIONING_HTTP_ADDRESS` | empty (listener disabled) |
| `CHAT_SMTP_ADDRESS` | `localhost:1025` |
| `CHAT_SMTP_FROM` | `no-reply@localhost`; a bare address, the brand name is added |
| `CHAT_WORKER_MAX_ATTEMPTS` | `5` |
| `CHAT_ACCESS_EMAIL_RETENTION` | `720h` |
| `CHAT_ORPHAN_PRINCIPAL_RETENTION` | `720h` |
| `CHAT_BRAND_NAME` | `Chat`; 1 to 40 characters |
| `CHAT_BRAND_TAGLINE` | empty; at most 60 characters |
| `CHAT_BRAND_LOGO_FILE`, `CHAT_BRAND_FAVICON_FILE` | empty; SVG, PNG or ICO, at most 512 KiB |
| `CHAT_BRAND_STYLESHEET_FILE` | empty; CSS, at most 64 KiB |
| `CHAT_BRAND_ASSETS_DIR` | empty; flat directory of fonts and images |
| `CHAT_SOURCE_URL` | `https://github.com/beewii/chat`; `https` only |
| `CHAT_CONSOLE_URL` | empty (no application switcher); absolute URL without credentials, query or fragment, at most 2048 characters, `https` in production |
| `CHAT_CONSOLE_NAME` | `Console`; 1 to 40 characters |
| `CHAT_XOLO_API_TOKEN` | empty (chat disabled); no whitespace; empty in `delegated` mode |
| `CHAT_XOLO_BASE_URL` | empty; required with a token, `https` in production; empty in `delegated` mode |
| `CHAT_XOLO_AUTH` | `api_token`; or `delegated`: managed mode, the generic OIDC provider alone, each tenant's provisioned service binding |
| `CHAT_XOLO_SERVICE` | `xolo`; application ID (`^[a-z][a-z0-9]{0,15}$`) of the gateway's binding, among the bindings read per service in `delegated` mode |
| `CHAT_RAG_SERVICE` | empty, which disables RAG collections; or an application ID other than `CHAT_XOLO_SERVICE`, of the RAG binding, in `delegated` mode only |
| `CHAT_XOLO_DEFAULT_MODEL` | empty; at most 200 bytes |
| `CHAT_XOLO_RESPONSE_HEADER_TIMEOUT` | `30s`; one second to five minutes |
| `CHAT_XOLO_PROVISIONING_URL` | empty (no model profile); absolute `https` URL of Xolo's provisioning listener, chat enabled |
| `CHAT_XOLO_PROVISIONING_CERT_FILE`, `CHAT_XOLO_PROVISIONING_KEY_FILE`, `CHAT_XOLO_PROVISIONING_CA_FILE` | empty; PEM client certificate, key and the CA of Xolo's listener, required with the URL and refused without it |
| `CHAT_XOLO_PROVISIONING_TENANT` | `default`; slug of the Xolo tenant read in `api_token` mode |
| `CHAT_XOLO_PROFILE_TTL` | `1m`; five seconds to one hour |
| `CHAT_PSEUDONYMIZATION_ENABLED` | `true`; previews messages once model profiles are read |
| `CHAT_PSEUDONYMIZATION_MODELS_DIR` | `.models`; directory of the go-anon models, read at startup |
| `CHAT_PSEUDONYMIZATION_LANGUAGES` | `fr`; distinct languages among `fr`, `en` and `es` |
| `CHAT_MAX_MESSAGE_BYTES` | `16384`; 1024 to 65536 |
| `CHAT_MAX_ATTACHMENT_BYTES` | `10485760` (10 MiB), the files of one message together; 65536 to 52428800 |
| `CHAT_MAX_DOCUMENT_TEXT_BYTES` | `131072`, the text read from one document; 4096 to 1048576 |

Provider variables are listed in `.env.dist`. Empty complete credential sets
disable providers; partial sets fail startup. Production requires HTTPS for
the base URL and OIDC issuer, permits only generic OIDC, requires four distinct
PostgreSQL usernames, requires `sslmode=verify-full` on all database URLs, and
requires `CHAT_SMTP_STARTTLS=true` when SMTP credentials are set.

## Provisioning API and mTLS

The common provisioning contract and independent harness now live in
[App Covenant](https://github.com/beewii/app-covenant), a public repository in
the Beewii organization. The local sibling directory is `../app-covenant`.
Its `0.1.0-draft.3` contract remains a draft; supported capabilities are verified
by the applicable conformance profile.

`make test-contract COVENANT_DIR=../app-covenant` builds that directory's harness
and starts a real managed instance with temporary mTLS certificates and a
separate Compose project using an ephemeral PostgreSQL port. It requires
Docker Compose, OpenSSL, curl, and setsid. Readiness is bounded; exit, error,
and interruption clean up the process, certificates, and Compose resources.
The technical integration test verifies the five tenancy writes, durable values,
unchanged timestamps on retries, conflicts, and tenant isolation. Separately,
it runs the `provisioning` profile scenarios S-01-S-13 with all certificate
variants and a second authorized URI for rate-limit checks. Every applicable
provisioning assertion
must pass and the harness must exit with code 0. Nonconformance, blocked
coverage, transport failures and invalid reports fail the target. The full
report is retained in `.tmp/contract-report.json`. Fixtures use disposable data
and are removed after the run.

Deferred assertions concern GET, ETag and event capabilities or observations
unavailable to the black-box runner. PostgreSQL tests additionally check rejected
writes without mutation, stable timestamps and owner protection across concurrent
provisioning and console writes. The `provisioning` profile verifies only the
runner's applicable assertions;
full contract behavior requires application tests. Application extensions do
not become part of the common contract through this integration.

The [CI workflow](.github/workflows/ci.yaml) runs four independent jobs in parallel:
`checks`, `integration`, `contract` and `image`, which builds and scans the production
image. One failure hides no other result. The jobs run on GitHub-hosted
`ubuntu-latest` runners: the repository is public, so a pull request from a fork
must never run on a self-hosted machine. The `contract` job checks out App Covenant at
immutable commit `c2296d73736f30b612cb2c3963cb50be16cda113` into `.tmp/app-covenant`
and runs `make test-contract COVENANT_DIR=.tmp/app-covenant`.
The JSON report is uploaded when available, including on test failure, and
retained for 30 days. Updating the contract requires an explicit revision change.
The pinned runner supports the `provisioning` profile. Publish App Covenant
changes before updating the SHA in this README and the workflow, then validate
the conformance check on pull requests and `main`. Verify local paired changes
with `make test-contract COVENANT_DIR=../app-covenant`.

App Covenant is checked out anonymously, without credentials, so pull requests
from forks run this check too.

The minimal manifest, request IDs and strict body validation are
implemented, as are per-URI rate limiting and concurrent last-owner protection.

The application provides the full discovery profile at
`GET /v1/manifest?profile=chat-v1`: build commit, registered resources,
event types and role/permission catalogues shared with authorization.
The default manifest stays compatible with the strict common draft. Product
adapters can register typed PUT/GET/list resources from the composition root;
migration `000014_resource_publication` lets their writes publish through the
existing transactional audit, feed and webhooks without importing tenancy into
the product core. The chat registers the `service_binding` resource, owned by the
control plane in managed mode and read-only (`local`) in standalone mode; the
example resource exists only in tests. See
[Provisioning discovery and resource extensions](docs/provisioning-resources.md)
for the profile, registration contract, migration and rollback boundaries.
The application supports per-resource ownership, authenticated reads before
adoption,
`provision export --output <new-file>` and an explicit webhook detachment
command. Adoption preserves existing UUIDs and the database. Migration
`000015_leaf_resource_deletion` permits conditional deletion of domains and
organization memberships, preserving the last-owner guard and atomic facts.
See [Adopting and detaching an instance](docs/provisioning-adoption.md) for the
maintenance procedure, export format and remaining scope boundaries.

Resource lifecycle supports scheduled DELETE for tenants, organizations and
members, read-only `deleted` representations, an explicit version-bound export acknowledgement,
and atomic worker purge after retention. Migration `000016_resource_lifecycle`
requires a coordinated rollout. The worker uses narrow maintenance functions
without runtime table DELETE grants. Product cleanup runs in the same transaction;
failure preserves the scope for retry. See [Resource lifecycle](docs/resource-lifecycle.md)
for routes, defaults, product hooks, terminal events and backup limitations.
Migration `000017_teams` adds teams and team memberships under forced RLS; a
pending organization or member deletion freezes them, and purges remove them
with their parent. Its down migration refuses to run while teams exist.

The provisioning API implements unit GET, paginated resource lists, ETags,
the change feed, and conditional PUTs (`If-Match`).
`make test-contract` also exercises these application checks against PostgreSQL
and mTLS, including traversal of more than 1000 members, suspended resources,
isolation and representation/ETag consistency under concurrent writes. The
App Covenant runner checks the `provisioning` profile; deferred assertions do
not certify these capabilities. The application synchronization simulator
captures a cursor before enumeration, catches writes during pagination, replays
duplicate deliveries after interrupted reads, and rebuilds after retention
expiration. It compares the result with a complete settled enumeration, including
suspended resources. The change journal supplies transactional audit and
publication records for effective provisioning writes and local-console facts.
Webhooks provide subscriptions, signed delivery, managed maintenance and delivery
status. Application tests exercise a real managed worker and an HTTPS receiver;
the independent runner covers only the `provisioning` profile.

The change journal uses migration `000009_change_journal` and requires
PostgreSQL 18.
Each effective PUT appends one created/updated fact; identical normalized PUTs
append none. Resource, audit and publication commit or roll back together.
The audit records the authenticated URI SAN and selected request ID. The CLI
uses `urn:chat:cli:provision` with one generated ID per invocation; the
`urn:chat:` namespace cannot be authorized as a certificate identity.
`/admin/audit` displays both account and URI actors. Local console writes carry
the HTTP request ID and retain their per-fact semantics; a membership role and
status change emits two facts. Standalone bootstrap records all five created
resources, omitting the domain fact when no domain was supplied.

Restricted database triggers publish facts from `tenancy_events` and
`platform_events` into the global `change_publication` table. Its records
contain only resource keys, resulting ETags, event IDs/types, sequence, request
ID and timestamp. Internal `account.*` facts map to contract `member.*.v1`
types. Runtime roles cannot write publication directly; the provisioner and dedicated
webhook worker can read it. Historical audit rows are preserved but are not backfilled as
new changes or assigned reconstructed ETags.

A shared sequence and nonblocking horizon protect replay from transactions
that commit out of order. `refresh_change_horizon()` must run in a short,
separate read-committed transaction; subsequent feed reads must stay at or below
its result. An open writer keeps the previous horizon; commit or rollback lets
it advance. Sequence gaps are valid, and sequence order is not commit order.
The event reader releases the horizon lock before opening a read-only,
repeatable-read transaction for the floor, horizon and publication page. A
concurrent retention purge cannot produce a successful page with missing facts.

Stop old writers before applying migration 000009 and starting the new binary.
Its down migration destroys publication history and URI-attributed audit facts.
The managed webhook worker performs retention; standalone deployments schedule
owner maintenance. See
[change journal maintenance](docs/security-maintenance.md#change-journal-maintenance).
The App Covenant runner covers the `provisioning` profile; journal behavior is
covered by application PostgreSQL and mTLS integration tests.

The current API is described below.

Managed mode requires `CHAT_PROVISIONING_HTTP_ADDRESS`; standalone mode
allows it for discovery and reads while locally owned resources reject writes.
Any explicit `control_plane` ownership also requires this listener. It
requires its database URL plus:

- `CHAT_PROVISIONING_TLS_CERT_FILE`;
- `CHAT_PROVISIONING_TLS_KEY_FILE`;
- `CHAT_PROVISIONING_CLIENT_CA_FILE`;
- `CHAT_PROVISIONING_ALLOWED_CLIENT_URI_SANS` (comma-separated allowlist).

The listener uses TLS 1.3 and `RequireAndVerifyClientCert`. A client certificate
must contain exactly one URI SAN and it must exactly match the allowlist.
Common Name and forwarded certificate headers are ignored.

Every authorized request on this listener, including discovery, health checks
and invalid requests, consumes the URI's budget before body decoding or service
calls. `CHAT_PROVISIONING_RATE_LIMIT_PER_URI` defaults to 600 and must be
positive. `CHAT_PROVISIONING_RATE_LIMIT_WINDOW` defaults to `1m` and must be
between `1s` and `1m`. Each URI has an independent fixed window starting with
its first request. Certificates sharing a URI share the same budget, regardless
of IP address or forwarded headers. Rejections return `429 rate_limited` and
`Retry-After` rounded up to positive seconds, without reading the body or
mutating state. The selected request ID is echoed and logged as usual.
Counters are in memory, local to each process/replica, and reset on restart;
they are not a fleet-wide quota. Clients should retry with jitter after the
supplied delay. The integration fixture uses 500 requests per 15 seconds for
each URI; its second URI exceeds that budget while the primary suite stays
below it. PostgreSQL checks verify that rejected PUTs preserve all five stored
representations and their timestamps.

The provisioning listener preserves a single incoming `X-Request-ID` containing
exactly 32 lowercase hexadecimal characters. Missing, multiple, uppercase or
malformed values are replaced with a random ID. The selected ID is echoed on
success and error responses and carried into service contexts and logs;
rejected header values are never logged.

`GET /v1/manifest` is available only on this provisioning listener,
behind the same certificate authorization and request middleware as the PUTs.
It returns exactly `name` (`chat`), `version` (the build's application version,
`dev` for local builds, `unknown` if unavailable), and `contract_version`
(`0.1.0-draft.3`), with `Cache-Control: no-store`. It has no database reads or
writes. The contract version identifies the target wire draft and permits the
harness to run; the manifest alone does not certify conformance.

| Method and route | Complete JSON representation |
|---|---|
| `PUT /v1/tenants/{tenantID}` | `slug`, `name`, `status` |
| `PUT /v1/tenants/{tenantID}/domains/{hostname}` | `status` |
| `PUT /v1/tenants/{tenantID}/organizations/{organizationID}` | `slug`, `name`, `status` |
| `PUT /v1/tenants/{tenantID}/members/{memberID}` | `email`, optional `display_name`, optional `locale`, `tenant_role`, `status` |
| `PUT /v1/tenants/{tenantID}/organizations/{organizationID}/members/{memberID}` | `role`, `status` |
| `PUT /v1/tenants/{tenantID}/organizations/{organizationID}/teams/{teamID}` | `slug`, `name`, `status` |
| `PUT /v1/tenants/{tenantID}/organizations/{organizationID}/teams/{teamID}/members/{memberID}` | `status` |

Team slugs are unique within an organization and team UUIDs never move to
another organization or tenant (`409 conflict`). A team membership whose team
or organization membership is missing returns `404 parent_not_found`. As a
chat extension, `DELETE` removes a team membership, or a team without
memberships (`409 conflict` otherwise); both are idempotent when absent and
publish `team_membership.deleted.v1` or `team.deleted.v1`.

Each PUT path also supports GET, returning the same normalized representation
without IDs or timestamps in the body. Successful unit GET and PUT return
`ETag: W/"u-<unix-microseconds>"` from the same stored row as the representation.
No-op writes, sign-ins and identity attachment preserve the validator. The
microsecond timestamp collision limitation from the contract still applies.

Every PUT accepts optional `If-Match: *` or a comma-separated list of entity
tags. Without it, the write remains unconditional. A matching existing resource
is updated normally; a matching no-op returns 200 without a new audit fact.
A missing resource or stale validator returns `412 precondition_failed`, even
for an otherwise identical body. Malformed header syntax returns
`400 invalid_precondition`. A syntactically valid unknown tag simply does not
match. As specified by this contract, weak and strong forms compare by their
opaque value (`W/"u-42"` matches `"u-42"`); this intentionally differs from
standard HTTP strong comparison for If-Match. The condition is checked under
the write transaction's row/scope locks before last-owner enforcement, so a
failed condition changes neither the resource nor its journal. Treat validators
as opaque values, never as an ordering or a client-side timestamp.

Collection GET paths are:

- `/v1/tenants`;
- `/v1/tenants/{tenantID}/domains`;
- `/v1/tenants/{tenantID}/organizations`;
- `/v1/tenants/{tenantID}/members`;
- `/v1/tenants/{tenantID}/organizations/{organizationID}/members`.

Pass `limit` (1-1000, default 100) and then repeat that effective limit with
`cursor` from the previous page. Each page is
`{"items":[{"key":{...},"representation":{...},"etag":"..."}],"next_cursor":null}`;
a non-null `next_cursor` indicates continuation. Keys sort ascending by UUID or
bytewise hostname, independent of names, emails and statuses. Lists include
suspended resources. A missing unit returns `404 not_found`; a missing list
parent returns `404 parent_not_found`; an empty collection has `items: []`
and `next_cursor: null`.
Unsupported or repeated query parameters are rejected.

```sh
curl --cacert ca.pem --cert client.pem --key client.key \
  'https://localhost:8443/v1/tenants?limit=100'
```

List cursors are signed and bound to the database instance, collection, parent
scope and page size. They expire 24 hours after the first page; continuation
does not extend that lifetime. A malformed, modified or wrong-scope token
returns `400 invalid_cursor`; an expired recognized token returns
`410 cursor_expired`. Start a fresh traversal after expiration. Pages are not
one snapshot; use the change feed to reconcile writes during traversal.

Migration `000008_provisioning_reads` preserves account timestamps during
identity attachment and initializes a cursor key accessible only to the
provisioning role and migration owner. Apply migrations before running the new
binary. Replicas sharing the database can resume each other's cursors across
restarts. A rollback removes the key and invalidates existing cursors; a cloned
independent instance must receive a different key. Cursor keys and response
bodies must stay out of logs. GET responses use `Cache-Control: no-store`.

`GET /v1/events/cursor` accepts no query parameters and returns
`{"cursor":"..."}` at the safe publication horizon. Capture it before reading
any resource collection. `GET /v1/events?cursor=...&limit=100` requires that
cursor; `limit` defaults to 100 and accepts 1-1000. The response is
`{"items":[...],"next_cursor":"...","has_more":false}`. Follow `next_cursor`
until `has_more` is false, then retain it for the next poll. Empty pages still
return a usable cursor, including advancement through settled sequence gaps.
The feed has the same mTLS, URI rate limit, request ID and no-store protections
as resource reads. Unknown or repeated parameters are rejected.

Each item is a CloudEvents 1.0 envelope with `id`, `source`, `type`, `time`,
`datacontenttype: application/json`, `sequence` (a decimal JSON string),
`requestid`, and `data`. Data contains exactly `resource_type`, `key`, and
`etag`; it excludes actor identity and resource representations. Deduplicate
deliveries by `(source, id)`, not by resource key: multiple facts about the same
resource remain distinct. GET the resource's current representation when
processing a fact; replaying an old event must not overwrite newer state.

Migration `000010_change_feed_identity` persists the CloudEvents source as a
UUID URN, independent of hostnames and identical on replicas sharing the
database. Event cursors are signed with the persistent cursor key and bound to
this feed identity. They are distinct from list cursors and independent of page
size. They have no renewable wall-clock deadline: the durable retention floor
determines expiration. Malformed, modified or wrong-instance cursors return
`400 invalid_cursor`; a recognized position below that floor returns
`410 cursor_expired`, even after the publication table becomes empty.

Full reconstruction belongs to the consumer:

1. Capture `C0`, then start a new local generation and enumerate all tenants,
   domains, organizations, members, organization memberships, teams and team
   memberships, including suspended resources. Follow every collection cursor.
2. Replay events from `C0`, upserting current GET representations. For a newly
   discovered tenant, organization or team, also enumerate its child collections.
   Acknowledge a page only after all its reads and local writes succeed; retries
   may redeliver facts and must be idempotent.
3. Once caught up, publish the new local generation and continue polling from
   its durable checkpoint, including after downtime without a webhook notice.
4. On 410 from either a list or event traversal, abandon the whole in-progress
   generation and its deduplication state. Capture a fresh `C0` and restart all
   collections; retaining an old partial generation can retain stale resources.

No snapshot endpoint or server-side console cache is needed. Existing resources
without publication history are recovered by enumeration. Configure publication
retention longer than the required offline recovery and reconstruction windows.
Apply migration 000010 before starting the new binary, and stop older writers
before enabling conditional clients: old binaries ignore `If-Match`. Rolling
back 000010 preserves journal rows but reapplying it changes the feed identity
and invalidates old event cursors. An independent database clone must receive
both a new feed UUID and a new cursor signing key before accepting traffic;
replicas and ordinary restarts retain both.

Statuses are `active` or `suspended`. `tenant_role` is `owner` or `member`, and
a membership `role` is `owner`, `admin`, or `member`. Both are required: an
identical `PUT` converges every mutable field, so an omitted role would demote
an owner. JSON must use `application/json`, contain
one value, use no unknown fields, and stay below 1 MiB. An omitted or empty
`display_name` clears it and is omitted from the returned representation;
explicit `display_name: null` returns `400 invalid_representation` without a
write. `locale` follows the same omission and null rules; it is trimmed, then
must be empty or a canonical tag (2-3 lowercase letters, optional title-case
script, optional uppercase or 3-digit region, at most 12 bytes), otherwise
`400 invalid_representation`. Its case is never rewritten, and a valid tag Chat
does not offer is stored and returned unchanged. It takes part in the identical
PUT comparison, so repeating the same locale keeps the ETag and publishes
nothing. A `0.1.0-draft.2` writer that never sends `locale` keeps working,
but each of its PUTs clears a stored locale, as omission requires. Incorrect JSON field types return `400 invalid_json`. Create, update, and
no-op requests all return `200 OK` with the normalized representation. Stable
error envelopes use 400, 404, 409, 410, 412, 415, or 500 without database details.

Demoting or suspending the last active tenant or organization owner returns
`409 last_owner`, without changing any fields, timestamps or audit events.
Bootstrap before the first owner remains valid, as do owner-preserving no-ops
and suspension of the tenant or organization itself. Tenant counts use active
owner accounts; organization counts use active owner memberships, independently
of account or ancestor status. An inactive owner or an owner of another scope
cannot satisfy the guard.

Provisioning and console mutations share transaction-scoped PostgreSQL advisory
locks keyed by tenant or organization. Counts and writes run in the same
read-committed transaction after acquiring the lock, so concurrent removals of
different owners cannot both succeed, even across replicas. The change needs
no schema migration. During rollout, suspend owner-changing writes until all
replicas run this version; older binaries do not participate in these locks.

The provisioning listener uses no CORS, browser sessions or HTMX. GET/list reads
and all lifecycle routes share its authentication and middleware.
Member PUTs support explicit provider identities or verified-email pre-provisioning and never enqueue
application email; the managed control plane owns onboarding communication.

Without an explicit identity, changing a member's normalized email detaches its
principal atomically with the update and audit event. Existing sessions and
pending sign-in handoffs lose access to that account; other tenant accounts
remain usable. The member keeps its ID, roles and memberships. The replacement
must sign in with a verified matching email before access is restored. Identical
normalized retries preserve the link and ETag. See
[Authentication](docs/authentication.md) for session and owner semantics.
This requires no migration. Pause email-changing provisioning writes until all
replicas run the fix. It prevents new stale bindings but cannot infer historical
reassignments: review previously changed accounts separately.

Member provisioning supports the optional field
`"identity":{"issuer":"https://issuer.example/","subject":"subject"}`.
The mTLS control plane asserts this exact provider identity; contact email is
not used to merge people. PUT, GET and lists return the declaration. Retain it
on replacement PUTs: omission removes the declaration and detaches the account;
explicit null is rejected. Retaining identity while changing contact email
preserves the link. Changes participate in ETags and the identifier-only feed.
Conflicts return `409 identity_conflict` for another principal already linked
to the account, or `409 principal_conflict` for a second account in one tenant.
No account or identity state is committed on failure.

Apply migration `000012_provisioned_identities` with provisioning and sign-ins
paused, then replace all replicas before resuming. It rejects duplicate legacy
principal bindings within a tenant. Rollback requires resolving principals
without verified emails, then discards declared identity metadata. See
[Authentication](docs/authentication.md#explicit-provisioned-identities) for
trust, validation, email fallback, conflicts and rollback semantics. This is an
application extension of the current contract draft; the independent harness
covers only the `provisioning` profile.

Authentication implements OIDC back-channel logout on
`POST /oidc/backchannel-logout` at the base origin, with principal-wide session
and handoff revocation, strict signed-token validation, durable replay guards
and worker purge. Migration `000013_backchannel_logout` is required. Deploy all
replicas before activating provider delivery; see
[authentication](docs/authentication.md#oidc-back-channel-logout) for registration,
the five-minute token profile, concurrency guarantees and rollback. The legacy
tenant-identity fallback is removed from production authentication.

## Privacy lifecycle

A global principal intentionally correlates one identity across tenants. The
outbox identifiers are transient personal data. The required purpose,
transparency, rights-search, purge, and retention decisions are documented in
[the security and GDPR checklist](docs/security-privacy-checklist.md), with
current EDPB and CNIL sources. Validate the 30-day operational defaults against
the deployed product's actual legal and backup requirements before production.

Certificates load at startup. Rotate a server certificate with a rolling
restart. Rotate a client CA by deploying an old+new bundle, rotating clients,
then deploying the new-only bundle. One replica may briefly lose provisioning
availability; retrying idempotent PUTs is safe.

## Upgrade and rollback boundary

Migration `000006` is not compatible with old binaries. Stop replicas, back up
the database, apply it with the owner URL, deploy the new server and worker,
then verify every callback and hostname. The migration preserves accounts and
consolidates existing identity links; it explicitly aborts if one provider
subject maps to contradictory normalized emails. All old sessions and pending
browser flows are invalidated.

Migration `000007` is a forward-compatible repair required after `000006`. It
restores database-generated IDs for newly linked provider identities and grants
the application worker permission to delete expired outbox rows. Apply it
before accepting new sign-ins or running the standalone worker.

The standalone Home bootstrap is an application-only change and applies only
to tenants created after deployment. It requires no migration and does not
backfill existing tenants. During a multi-replica rollout, briefly suspend
standalone tenant creation until every replica runs the new binary, so an older
replica cannot create a tenant without `Home`.

Migration `000018` adds the chat tables. Its rollback refuses while any
conversation exists: export and delete them first, or prefer a forward fix.
Migration `000019` adds the documents of chat messages; its rollback refuses
while any document is stored. Migration `000020` accepts Word, OpenDocument and
PDF documents; its rollback refuses while any of them is stored. Migration
`000023` holds messages for their pseudonymization review; its rollback refuses
while a message is held: send or withdraw it first. Rolling back migration
`000025` unlinks every conversation from its RAG collection; rolling back
`000026` discards every cited-passage reference and shows the RAG failures as
the gateway's. From `000023`, a
server reading model profiles (`CHAT_XOLO_PROVISIONING_URL`) loads the
pseudonymization models at startup and refuses to start without them: the
image holds them; elsewhere, run `chat pseudonymization fetch` before the
upgrade, or set `CHAT_PSEUDONYMIZATION_ENABLED=false`.

Rolling back 000006 discards new sessions, platform audit, and outbox history
and expands global identity links back onto tenant accounts. Treat rollback as
a maintenance operation and prefer a forward fix after production writes.

See [Security maintenance](docs/security-maintenance.md), the
[security and GDPR checklist](docs/security-privacy-checklist.md), and
[Add a vertical slice](docs/adding-a-vertical-slice.md) before extending the
chat.


## Managed webhooks

Webhook management exposes `PUT` and
`GET /v1/webhook-subscriptions/{subscriptionID}`, plus
`GET /v1/webhook-subscriptions`. These routes share the provisioning listener's
mTLS authorization, URI budget and request logging. IDs are canonical UUIDs.
List pagination has the same 100/1000 limits, fixed 24-hour cursor lifetime,
immutable UUID ordering and key/representation/etag envelope as other lists.
These subscription endpoints are an application extension: App Covenant's
current draft specifies the delivery wire protocol, not subscription CRUD.

A full PUT body contains `url`, `status` (`active` or `suspended`) and `secrets`.
The URL must use HTTPS, have no credentials or fragment, and fit in 2048 bytes.
Supply one or two distinct secrets, each `whsec_` followed by canonical padded
base64 encoding of 32 cryptographically random bytes. Generate them outside the
application and provision over mTLS. Secrets are never returned: GET, PUT and
list representations contain only `url` and `status`. Do not copy a GET body
back to PUT without restoring the secrets from the console's secret store.
`If-Match` has the same optional semantics as other PUTs. Rotating or reordering
secrets preserves the public ETag; changing URL or status updates it. Secret-only
updates therefore require coordination by the authorized control plane and are
not protected against another secret-only update by the public ETag.

New subscriptions begin at the current safe publication horizon. They receive
future published facts, not a historical backfill. The console still captures
its own feed cursor before reconstruction and polls independently of webhooks.
Suspension pauses claims and preserves the checkpoint. Resuming catches up from
retained publication. The subscription applies to all seven resource families;
there are no filters or subscription deletion endpoint.

Run `chat worker` as a separate process. In every mode it processes access
emails using `CHAT_DATABASE_URL`, including mail queued before adoption.
When `webhook_subscription` is owned by `control_plane`, it also runs webhook
delivery using `CHAT_WEBHOOK_DATABASE_URL`. Locally owned webhooks require an
empty subscription store; detach explicitly before restarting that worker.
The webhook loop copies one immutable CloudEvent
at a time per subscription from the safe publication prefix into
`webhook_deliveries`, advancing its enqueue checkpoint in the same transaction.
There is at most one pending/processing row per subscription, so a disconnected
receiver cannot create an unbounded pending queue. Delivery rows survive pruning
of the publication source. Terminal rows are retained for diagnostics.

Workers claim with `SKIP LOCKED` and an expiring, uniquely identified lease.
Network calls run after commit. Only the current lease and configuration
revision can acknowledge a row; an old worker cannot acknowledge a newer
attempt. Configuration changes take effect on the next claim. An HTTP request
already in flight can still reach the former destination or use the former
keys, so allow an overlap window during rotation.

Delivery uses HTTPS POST and `application/cloudevents+json`, with the event UUID
as `webhook-id`. Following
[Standard Webhooks 1.0.0](https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md),
HMAC-SHA256 signs the exact `id.timestamp.body` bytes. Retries preserve the body
and ID while refreshing the Unix-second attempt timestamp and signature. During
rotation supply both old and new keys, accept either signature at the receiver,
then PUT only the new key after cutover. Receivers verify before decoding, reject
attempt timestamps outside the contract's +/-300-second window, and deduplicate
by `(source, id)`. A 2xx must acknowledge durable acceptance.

The client verifies TLS using system roots, optionally extended by the PEM file
`CHAT_WEBHOOK_CA_FILE`. It never follows redirects or ambient HTTP proxies;
responses are bounded to 64 KiB and headers to 16 KiB. Allow outbound HTTPS to the
trusted console in deployment network policy. Authorized mTLS operators control
the destination; do not expose subscription management to tenant users.

Transport failures, 408, 429 and 5xx retry with exponential delay from 5 seconds,
capped at 15 minutes plus 0-25% jitter. Other non-2xx responses fail permanently.
Retry-After does not override this bounded schedule. Default limits are:

| Setting (all prefixed `CHAT_`) | Default | Validation |
| --- | --- | --- |
| `WEBHOOK_POLL_INTERVAL` | `1s` | positive, at most 1 minute |
| `WEBHOOK_TIMEOUT` | `10s` | positive, at most 1 minute |
| `WEBHOOK_LEASE` | `30s` | greater than timeout, at most 10 minutes |
| `WEBHOOK_MAX_ATTEMPTS` | `24` | 1-100 |
| `WEBHOOK_DELIVERY_LIFETIME` | `24h` | greater than lease |
| `WEBHOOK_DELIVERY_RETENTION` | `168h` | positive |
| `CHANGE_AUDIT_RETENTION` | `2160h` | positive |
| `CHANGE_PUBLICATION_RETENTION` | `168h` | positive |

Attempt and lifetime limits also cover abandoned leases. Cancellation stops
claims and interrupts HTTP; interrupted work becomes available after its lease.
A receiver offline for an hour remains within the default retry schedule. Its
correct recovery still depends on polling the feed, or rebuilding on 410.

`GET /v1/webhook-subscriptions/{subscriptionID}/delivery-status` exposes pending
and failed counts, unqueued retained event count, oldest pending and unqueued
fact times, last successful delivery time, enqueue sequence (a string), and
`history_lost_at`. It accepts no query parameters. The enqueue sequence is not
the console's replay checkpoint. If retention overtakes an idle subscription,
the worker records `history_lost_at` before advancing to the retained floor;
that sticky marker calls for consumer reconstruction. Monitor it, nonzero failed
counts and increasing oldest-event age. Status reads contain no signing secrets
or event bodies. Counts of terminal failures decrease when retention purges them.

Each attempt logs subscription/event IDs, attempt, fixed result code, duration,
queue age and event age. Aggregate successful `event_age_ms` values for a p95
latency measure; polling interval alone is not an end-to-end SLA under backlog,
retries or slow receivers. The status endpoint exposes lag even when no delivery
succeeds. No metrics dependency or generic job engine is introduced.

Apply migration `000011_webhooks` before deploying this server and worker.
In production, run migrations separately, set `CHAT_DATABASE_AUTO_MIGRATE=false`
and keep owner credentials out of runtime processes.
Its rollback destroys subscriptions, secrets, queue rows and checkpoints;
stop workers first. It preserves the event feed and resource data. The managed
worker performs audit/publication, orphan-principal and terminal-delivery
maintenance at startup and hourly. Review retention values for the deployment
before first startup, and protect database backups containing signing secrets.

## License

The Chat core is distributed under the [AGPL-3.0-only](LICENSE.md) license,
with the additional permission granted by [LICENSE-EXCEPTION](LICENSE-EXCEPTION):
a plugin may be distributed under any license when it

1. runs as its own executable, outside the application;
2. communicates with it only through the plugin SDK gRPC services and, for a
   plugin that serves a user interface, the HTTP requests the host forwards
   under the SDK contract;
3. incorporates no source code of the core other than the SDK.

The permission does not cover changes to the core, dynamic loading, direct
database access, undocumented internal interfaces, forks, or third-party
components; see the LIMITS section of the exception.

- The plugin SDK (`pkg/pluginsdk`) is distributed under the Apache License 2.0.
- Bundled plugins under `plugins/` are part of the core and are AGPL-3.0-only.
- Section 13 of the AGPL requires offering the corresponding source code to
  every user who interacts with Chat over a network: every page links to
  `CHAT_SOURCE_URL`, and a deployment that changes the code must point it at
  its own source.
- The exception covers the code whose rights holders grant it, not go-anon
  (GPL-3.0), which keeps its own license and ships with the image under
  `/usr/share/doc/chat`.
- Revisions committed before the AGPL relicensing remain available under the
  MIT license they were committed with.
