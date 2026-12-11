# Repository guidance

## Project and source routing

This repository is Beewii Chat, a self-hostable, brandable, server-first chat client for the language models served by the Xolo gateway. It uses Go 1.27.3, PostgreSQL, Cobra, templ, HTMX, and Tailwind CSS.

- Read `docs/concepts/vision.md` before any feature work: it states the intent, invariants, and non-goals every change must respect.
- Read `README.md` for the overview and `docs/README.md` to find the page on setup, architecture, operations, and reference.
- Before changing a package, read its `doc.go`; package documentation is normative.
- Use `docs/development/adding-a-vertical-slice.md` for product slices, `docs/reference/authentication.md` before touching authentication or an identity provider, `docs/development/security-privacy-checklist.md` before introducing personal data, and `docs/development/background-jobs.md` before adding deferred work. `docs/development/recipes.md` records other extension decisions.

## Change rules

- Read a file before modifying it; never edit blind. Do not add documentation comments to code that is outside the task.
- Make the simplest cohesive change that satisfies the task. Do not create single-use abstractions or speculative error handling for impossible cases. Do not add placeholder users, tenants, roles, generic repositories, job abstractions, or production dependencies not justified by the task.
- Keep core packages dependent on the standard library and packages from the same bounded context only. Move code to an adapter instead of weakening this boundary to make a change compile.
- Keep CLI dependencies injected through `cli.Options`; do not introduce hidden globals.
- Treat the member `locale` as the only member field Chat writes itself while the control plane owns `member` (App Covenant `0.1.0-draft.3`): `POST /locale` writes only that column, its audit fact, and one `member.updated.v1` with a Chat request ID in one transaction, and a repeated value is a no-op. Keep every other member field refused locally, and resolve the interface language from the account locale, then the cookie, `Accept-Language`, and `CHAT_DEFAULT_LOCALE`.
- Keep prompts, replies, and documents between the chat and Xolo; never route them through the console. RAG is the one other recipient: for a message addressed to a collection, it receives only the retrieval query (that message as typed), never the history, the replies, or document text, and the passages it returns go to Xolo in that request only. Keep the references of cited passages, never their text. Never store uploaded files, only their bounded extracted text. Images in replies are the one opt-in exception: the member's browser loads only those whose origin the tenant owner lists in `image_origins`, as the Content Security Policy `img-src` and the Markdown filter both enforce; the server never fetches them.
- Never hard-code a brand name, logo, or brand color in templates or styles; read them from the runtime brand configuration.
- Read configuration only from `CHAT_*` variables. Give each field a default and an explicit validation rule.
- Change the database only through numbered up/down migration pairs embedded from `internal/adapter/driven/persistence/migrations`.
- Keep HTTP server-rendered and keep every existing middleware protection active for every route.
- Write idiomatic Go: define narrow interfaces at the consumer, propagate `context.Context`, wrap errors with `%w`, add focused tests, and comment only non-obvious logic.
- Keep code, comments, documentation, and logs in English with plain ASCII punctuation.
- Never write UI copy or user-facing validation messages in templates, handlers, or scripts: add a key to `internal/i18n/locales/en.json`, translate it in every other catalog, and render it with `t(ctx, key)` (scripts read the `client-messages` block). Translations use the formal register ("vous", "usted"), with no exclamation marks and no emoji, and may use the accented letters their language requires. French stays the default language.
- After a structural change, update the affected `docs/` pages and package `doc.go` files in the same change, and `README.md` only when the overview changes.
- Preserve unrelated user changes. After generators or formatters run, inspect the diff and revert none of the user's work.

## Generated files

Do not manually edit templ-generated `*_templ.go` files, the plugin SDK `pkg/pluginsdk/pluginv1/*.pb.go` files (`make proto`), built plugins in `bin/plugins` (`make plugins`), compiled `assets/css/output.css`, vendored `assets/vendor/htmx.min.js`, `assets/vendor/htmx-ext-sse.min.js`, `assets/vendor/htmx-ext-morph.min.js` and `assets/vendor/fonts/`, the shadcn-templ bundle `assets/js/ui/` and `internal/adapter/driving/http/ui/scripts_bundle.go`, or the shadcn-templ stylesheets `assets/css/tw-animate.css` and `assets/css/shadcn-tailwind.css`. Edit the source and regenerate with repository commands.

## Plugin SDK

`pkg/pluginsdk` is a nested Go module under Apache-2.0 and the only public surface of a plugin. It imports no package of the root module. Every hand-written `.go` and `.proto` file in it starts with `// SPDX-License-Identifier: Apache-2.0`; no file outside it carries an SPDX header. Keep product identity out of `plugin.proto` (no file option such as `go_package`): `buf.gen.yaml` maps the import path. `make architecture` enforces these rules.

Bundled plugins live in `plugins/<name>/` as AGPL `package main` programs of the root module and may import `internal/`. `internal/adapter/driven/pluginhost` runs them: never pass the host environment to a plugin, and never give a plugin direct database access; it reaches its settings through the Host service only. Name these hosted programs "plugins" and the Xolo gateway plugins (`PluginStep`, `PluginPseudonymizer`) "gateway plugins"; never name a bundled plugin after a Xolo plugin. See `docs/development/plugins.md`.

- A plugin's UI copy lives in the host catalogs under `plugin.<name>.*`, translated in every catalog, and each bundled plugin defines `plugin.<name>.title` and `plugin.<name>.description`. The only UI text not taken from a catalog is the console fallback to the display name and description a plugin without those keys describes itself with.
- Bundled plugin pages compose `internal/adapter/driving/http/components` and the `ui/` primitives without copying them, link the brand stylesheet the host states, and answer a full document, or the fragment of an `HX-Request`, with the host assets and no inline script or style: the host Content Security Policy applies unchanged.
- The plugin proxy never forwards the client's `Cookie` or `Authorization`, never relays a plugin's `Set-Cookie` or security headers, keeps redirects under `/plugins/<name>/`, and stays off the uploads mux.

## shadcn-templ components

- Prefer a shadcn-templ primitive from `internal/adapter/driving/http/ui/...` before creating an equivalent application component. Check that it exists in shadcn-templ v2 and use its documented props; customize it through theme tokens and its `Class` prop.
- shadcn-templ v2 is installed with its CLI (`go tool shadcn-templ`, module `github.com/axadrn/shadcn-templ/v2`, configured by `components.json`). Add a primitive with `go tool shadcn-templ add <name>` using its registry name (`dropdown-menu`, not `dropdownmenu`): the CLI copies its source into `internal/adapter/driving/http/ui/` and its scripts into the bundle. The copied sources belong to the repository; do not rewrite or reformat them (`make fmt` runs `templ fmt` on the application templates only), re-add them with `--overwrite` after a CLI bump instead. Render navigation links styled as buttons with `components.LinkButton`, which keeps the link role the `Button` primitive would replace.
- `make generate` runs `templ generate` and `shadcn-templ bundle`, which rebuilds `assets/js/ui/shadcn-templ-<hash>.js` and `ui/scripts_bundle.go`. Render `@ui.Scripts()` exactly once from the shared layout; the bundle is served with the other embedded assets.
- Keep theme changes in the Tailwind sources: palette values in `assets/css/theme/palette.css`, semantic roles in `assets/css/theme/tokens.css`, and application rules in `assets/css/globals.css`.
- Put application-owned components in `internal/adapter/driving/http/components` and compose the primitives rather than copying them.

## Development and verification

- Run `make setup` once to install pinned Go and Node dependencies. Use `make dev` for the local stack: it starts PostgreSQL and Mailpit, applies pending migrations on server startup, regenerates templ output, builds and watches Tailwind CSS, and rebuilds/restarts the server on Go or CSS changes.
- During development, run focused tests such as `go test ./internal/adapter/driving/http -run TestName`.
- Add tests for changed behavior, including error paths and boundaries. For web behavior, cover the full HTML document and HTMX fragment where applicable.
- Run `make verify` before completion.
- Also run `make docker-build` for Docker, dependency, asset-pipeline, or release changes. If Docker is unavailable, report that explicitly.

Keep detailed formatting policy in the repository tooling and CI rather than duplicating it here.

## Review checklist

Review changes for bypassed HTTP protections, drift from the `CHAT_*` prefix, unsafe or incomplete migrations, manual generated-file edits, unjustified dependencies, demo-specific code or seed data, hard-coded branding, prompts, document content, retrieval queries, or passages in logs, content outside the chat-to-Xolo path other than the retrieval query sent to RAG and the images of tenant-listed origins, and stored passage text. For plugins, also review that no credential, host environment, chat content or database access reaches a plugin, that plugin pages stay behind `manage_plugins`, and that the SDK boundary holds. Confirm tests cover the behavior and relevant failure boundaries.
