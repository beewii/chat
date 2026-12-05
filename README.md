# Beewii Chat

Beewii Chat is a self-hostable, brandable chat client for large language
models reached through the Xolo gateway. Members of an organization hold
conversations with the models their tenant may use, attach documents, and
preview what would be pseudonymized before sending. Prompts and replies go
straight to Xolo: the Beewii console only provisions tenants, members and
gateways out of band. See [Vision](docs/concepts/vision.md) for the intent.

It is a server-first Go application with a Cobra CLI, PostgreSQL row-level
security, tenant and organization provisioning, direct OAuth/OpenID Connect
authentication, templ and HTMX pages, Tailwind CSS, HTTP safety middleware,
and one explicit CI pipeline.

## Features

- Private conversations with the models Xolo serves, streamed replies that
  survive a reload, and the model of each message chosen in the composer.
- Text, Markdown, CSV, Word, OpenDocument and PDF documents read into the
  message, never stored as files.
- RAG collections per message, with citations kept as references only.
- The gateway's pseudonymization stated per model, and a preview of the
  values it would replace before a message is sent.
- Delegated gateway access, so Xolo applies each member's rights and budget,
  and a page of the member's own budget.
- Tenants, organizations, flat teams and members, with two independent role
  axes: tenant (`owner`, `member`) and organization (`owner`, `admin`,
  `member`), isolated by PostgreSQL row-level security and audited.
- An App Covenant provisioning API over mTLS, with ETags, conditional writes,
  paginated lists, a change feed and signed webhooks, for a managed control
  plane.
- Runtime branding: one image serves any brand.
- Out-of-process plugins built on an Apache-2.0 SDK.
- Server-rendered interface in French, English and Spanish.

## Quick start

With Go 1.27, Node.js 24, Docker with Compose, Bash and Make:

```sh
make setup
make dev
```

`make dev` starts PostgreSQL and Mailpit, applies migrations and serves the
application on <http://localhost:8080>, with mail on <http://localhost:8025>.
Set `CHAT_DEV_PLATFORM_ADMIN_EMAIL` in `.env` to the verified email of a local
identity provider, sign in, then create the first tenant. Set
`CHAT_XOLO_BASE_URL` and `CHAT_XOLO_API_TOKEN` to reach a Xolo gateway. See
[Getting started](docs/development/getting-started.md).

## Documentation

| Section | For |
|---|---|
| [Concepts](docs/README.md#concepts) | vision, architecture, host routing, interface, chat, pseudonymization and localization |
| [Operations](docs/README.md#operations) | deployment, configuration, upgrades, branding and maintenance |
| [Reference](docs/README.md#reference) | command line, provisioning API, webhooks and authentication |
| [Development](docs/README.md#development) | local stack, tests, releases and extension guides |

The [documentation index](docs/README.md) lists every page.

## Built with

Go, PostgreSQL 17 or later, Cobra, templ, HTMX, Tailwind CSS,
[shadcn-templ](https://github.com/axadrn/shadcn-templ) and
[go-anon](https://github.com/bornholm/go-anon).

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
