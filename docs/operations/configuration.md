# Configuration

`make setup` and `make dev` create `.env` from `.env.dist` only when it is
missing. The Go process never reads `.env`; outside Make, inject `CHAT_*`
variables with the shell, orchestrator, or secret manager.

## Variables

The exhaustive list, with provider variables, is `.env.dist`. The main variables are:

| Variable | Default |
|---|---|
| `CHAT_HTTP_ADDRESS` | `:8080` |
| `CHAT_SHUTDOWN_TIMEOUT` | `10s`; positive, one budget for the HTTP servers and then for storing stopped replies |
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
| `CHAT_AUTH_OIDC_SCOPES` | `openid,profile,email`; must include `openid`, and the audiences of the gateway and RAG bindings in `delegated` mode |
| `CHAT_DEV_PLATFORM_ADMIN_EMAIL` | empty; development only |
| `CHAT_AUTH_REQUEST_TTL` | `10m` |
| `CHAT_AUTH_HANDOFF_TTL` | `1m` (maximum one minute) |
| `CHAT_AUTH_DISCOVERY_TIMEOUT` | `10s` |
| `CHAT_AUTH_PROVIDER_TIMEOUT` | `15s` |
| `CHAT_AUTH_RATE_LIMIT_PER_CLIENT` | `30` per tenant, client, and minute |
| `CHAT_AUTH_RATE_LIMIT_GLOBAL` | `6000` per tenant and minute |
| `CHAT_TRUSTED_PROXIES` | empty (direct exposure, forwarding headers ignored) |
| `CHAT_PROVISIONING_HTTP_ADDRESS` | empty (listener disabled) |
| `CHAT_PROVISIONING_TLS_CERT_FILE`, `CHAT_PROVISIONING_TLS_KEY_FILE`, `CHAT_PROVISIONING_CLIENT_CA_FILE`, `CHAT_PROVISIONING_ALLOWED_CLIENT_URI_SANS` | empty; required with the listener, see [Provisioning API](../reference/provisioning-api.md#listener-and-mtls) |
| `CHAT_PROVISIONING_RATE_LIMIT_PER_URI` | `600`; positive |
| `CHAT_PROVISIONING_RATE_LIMIT_WINDOW` | `1m`; one second through one minute |
| `CHAT_SMTP_ADDRESS` | `localhost:1025` |
| `CHAT_SMTP_FROM` | `no-reply@localhost`; a bare address, the brand name is added |
| `CHAT_SMTP_STARTTLS` | `false`; `true` required in production when SMTP credentials are set |
| `CHAT_WORKER_MAX_ATTEMPTS` | `5` |
| `CHAT_ACCESS_EMAIL_RETENTION` | `720h` |
| `CHAT_ORPHAN_PRINCIPAL_RETENTION` | `720h` |
| `CHAT_WEBHOOK_DATABASE_URL` | local `chat_webhook` URL |
| `CHAT_WEBHOOK_CA_FILE` | empty; PEM roots added to the system roots for webhook delivery |

Webhook delivery settings are listed in [Managed webhooks](../reference/webhooks.md#retries-and-limits).

## Branding

See [Branding](branding.md) for the files and the stylesheet.

| Variable | Default |
|---|---|
| `CHAT_BRAND_NAME` | `Chat`; 1 to 40 characters |
| `CHAT_BRAND_TAGLINE` | empty; at most 60 characters |
| `CHAT_BRAND_LOGO_FILE`, `CHAT_BRAND_FAVICON_FILE` | empty; SVG, PNG or ICO, at most 512 KiB |
| `CHAT_BRAND_STYLESHEET_FILE` | empty; CSS, at most 64 KiB |
| `CHAT_BRAND_ASSETS_DIR` | empty; flat directory of fonts and images |
| `CHAT_SOURCE_URL` | `https://github.com/beewii/chat`; `https` only |
| `CHAT_CONSOLE_URL` | empty (no application switcher); absolute URL without credentials, query or fragment, at most 2048 characters, `https` in production |
| `CHAT_CONSOLE_NAME` | `Console`; 1 to 40 characters |

## Gateway

See [Chat](../concepts/chat.md) for the two access modes and RAG collections.

| Variable | Default |
|---|---|
| `CHAT_XOLO_API_TOKEN` | empty (chat disabled); no whitespace; empty in `delegated` mode |
| `CHAT_XOLO_BASE_URL` | empty; required with a token, `https` in production; empty in `delegated` mode |
| `CHAT_XOLO_AUTH` | `api_token`; or `delegated`: managed mode, the generic OIDC provider alone, each tenant's provisioned service binding |
| `CHAT_XOLO_SERVICE` | `xolo`; application ID (`^[a-z][a-z0-9]{0,15}$`) of the gateway's binding, among the bindings read per service in `delegated` mode |
| `CHAT_RAG_SERVICE` | empty, which disables RAG collections; or an application ID other than `CHAT_XOLO_SERVICE`, of the RAG binding, in `delegated` mode only |
| `CHAT_XOLO_DEFAULT_MODEL` | empty; at most 200 bytes |
| `CHAT_XOLO_RESPONSE_HEADER_TIMEOUT` | `30s`; one second to five minutes |

## Pseudonymization

See [Pseudonymization](../concepts/pseudonymization.md).

| Variable | Default |
|---|---|
| `CHAT_XOLO_PROVISIONING_URL` | empty (no model profile); absolute `https` URL of Xolo's provisioning listener, chat enabled |
| `CHAT_XOLO_PROVISIONING_CERT_FILE`, `CHAT_XOLO_PROVISIONING_KEY_FILE`, `CHAT_XOLO_PROVISIONING_CA_FILE` | empty; PEM client certificate, key and the CA of Xolo's listener, required with the URL and refused without it |
| `CHAT_XOLO_PROVISIONING_TENANT` | `default`; slug of the Xolo tenant read in `api_token` mode |
| `CHAT_XOLO_PROFILE_TTL` | `1m`; five seconds to one hour |
| `CHAT_PSEUDONYMIZATION_ENABLED` | `true`; previews messages once model profiles are read |
| `CHAT_PSEUDONYMIZATION_MODELS_DIR` | `.models`; directory of the go-anon and indecis models, read at startup |
| `CHAT_PSEUDONYMIZATION_LANGUAGES` | `fr`; distinct languages among `fr`, `en` and `es`, for the `crf` engine |
| `CHAT_PSEUDONYMIZATION_ENGINES` | `crf,indecis`; distinct detection engines among `crf` and `indecis` |

## Messages

See [Chat](../concepts/chat.md#documents).

| Variable | Default |
|---|---|
| `CHAT_MAX_MESSAGE_BYTES` | `16384`; 1024 to 65536 |
| `CHAT_MAX_ATTACHMENT_BYTES` | `10485760` (10 MiB), the files of one message together; 65536 to 52428800 |
| `CHAT_MAX_DOCUMENT_TEXT_BYTES` | `131072`, the text read from one document; 4096 to 1048576 |

## Production rules

Provider variables are listed in `.env.dist`. Empty complete credential sets
disable providers; partial sets fail startup. Production requires HTTPS for
the base URL and OIDC issuer, permits only generic OIDC, requires four distinct
PostgreSQL usernames, requires `sslmode=verify-full` on all database URLs, and
requires `CHAT_SMTP_STARTTLS=true` when SMTP credentials are set.
