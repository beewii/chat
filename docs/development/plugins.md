# Plugins

A plugin extends the application without changing its core. It is a separate
executable that `serve` starts as a child process and talks to over gRPC
through [hashicorp/go-plugin](https://github.com/hashicorp/go-plugin). Plugins
build against the plugin SDK, `github.com/beewii/chat/pkg/pluginsdk`, a
separate Apache-2.0 module described in
[its README](../../pkg/pluginsdk/README.md); the gRPC contract is
[`pluginv1/plugin.proto`](../../pkg/pluginsdk/pluginv1/plugin.proto).

## Plugins and gateway plugins

This document calls these hosted programs "plugins". The Xolo gateway has
plugins of its own, which pseudonymize or otherwise act on a request inside the
gateway before the model answers; Chat reads their configuration
(`PluginStep`) and previews the pseudonymizer (`PluginPseudonymizer`). Name
those "gateway plugins" in code and documentation, and never name a bundled
plugin after a Xolo plugin.

A plugin receives no prompt, reply, document, retrieval query or passage: they
stay on the chat-to-Xolo path described in [Vision](../concepts/vision.md).

## License

The core is AGPL-3.0-only. [LICENSE-EXCEPTION](../../LICENSE-EXCEPTION) lets a
plugin use any license when it:

1. runs in a process separate from the application;
2. communicates with it only through the SDK gRPC services and, for a plugin
   that serves a user interface, the HTTP requests the host forwards under the
   SDK contract;
3. incorporates no source code of the core other than the SDK.

Bundled plugins under `plugins/` are part of the core: they are AGPL
`package main` programs of the root module and may import `internal/`.

## Lifecycle

Plugins run on Unix-like systems: the directory checks follow POSIX paths and
modes, and Linux alone kills a plugin when the host dies.

1. `serve` scans `CHAT_PLUGINS_DIR` once, without recursion. An empty value
   disables plugins; a missing or empty directory is only a warning.
2. Each candidate starts as a child process, one after another, before the
   HTTP servers accept requests. The handshake allows gRPC only, with mutual
   TLS negotiated by go-plugin. `CHAT_PLUGINS_START_TIMEOUT` bounds each
   plugin's start and, separately, its `Describe` and `Initialize` calls; a
   stop signal during a start waits for that bound.
3. The host calls `Describe`. The plugin name must equal the file name, so
   names are unique.
4. The host calls `Initialize` with the broker ID of the Host service and a
   random UI token, regenerated on every start.
5. A plugin that fails any step is skipped with a warning; the others start.
6. A dead plugin with a UI is restarted when its UI is next requested, at most
   once per `CHAT_PLUGINS_RESTART_COOLDOWN` counted from its previous start
   attempt, successful or not. Requests for that plugin, the one that started
   the restart included, wait for it only until their own deadline (20
   seconds, see Pages) and then get the 503 notice; the restart carries on,
   bounded by the start timeout, and the next request finds the plugin
   running. Shutdown cancels a restart in progress and waits for it.
7. On shutdown the host stops every plugin after the HTTP servers have drained
   and before the database pools close. On Linux the kernel also kills a plugin
   when the host dies.

The handshake is `pluginsdk.Handshake()`. Its cookie only tells a binary that
the host started it; `ProtocolVersion` carries compatibility, and a breaking
change to `pluginv1` increments it. The SDK is tagged `pkg/pluginsdk/vX.Y.Z`.

## Environment and limits

A plugin does not inherit the host environment: the database URLs and keys
are not passed to it. It receives only go-plugin's own variables,
`CHAT_PLUGIN_LOG_LEVEL` and, when `CHAT_PLUGINS_MEM_LIMIT` is set,
`GOMEMLIMIT`. This filter keeps secrets out of a plugin's environment by
default; it is not a sandbox (see the trust model).

`pluginsdk.Serve` points `slog.Default` at stderr in the format go-plugin
forwards, so plugin log records reach the host log at their level.

## Settings

The Host service stores, per tenant, one configuration JSON object and named
secrets for each plugin. The host takes the plugin name from the plugin
connection, never from the request, so a plugin reaches its own settings only.

- Tenant IDs are lowercase UUIDs; secret keys match `^[a-z][a-z0-9_.-]{0,62}$`.
- Configuration JSON and secret values are limited to 64 KiB; a configuration
  also once stored, as it reads back, so a document read can always be saved
  again. A configuration jsonb cannot hold, such as one with `\u0000`, is
  `InvalidArgument`.
- Secrets are sealed with AES-256-GCM under `CHAT_PLUGINS_SECRET_KEY`
  (standard base64 of 32 bytes), with the tenant, plugin and key as additional
  data, so a row moved to another place no longer opens. Without a key the
  secret calls fail with `FailedPrecondition`; configuration still works.
- Key rotation is not supported: changing the key makes every stored secret
  unreadable.
- Every call for an unknown tenant is `NotFound`. A tenant pending deletion
  keeps its settings readable and refuses every write, deleting a missing
  secret included (`FailedPrecondition`). Other failures are `Internal`
  without details. The tenant purge removes the settings.
- Settings are not part of the provisioning export, so they must never hold
  personal data.

## Pages

A plugin built with `pluginsdk.ServeWithUI(impl, handler)` serves pages. At
`Initialize` the SDK listens on a loopback port of the plugin process and
reports it; the host mounts the pages at `/plugins/<name>/`, for the tenant
owner only (`manage_plugins`). Every global protection of the host applies
first: authentication, the permission, the security headers, the 1 MiB body
limit and the cross-origin check.

The host forwards the method, the path below the base path, the query and the
body, and these headers:

- injected: `X-Chat-Tenant-Id`, `X-Chat-User-Id`, `X-Chat-Locale`,
  `X-Chat-Plugin-Base-Path` (`/plugins/<name>/`), `X-Chat-Request-Id`,
  `X-Chat-Source-URL`, `X-Chat-Brand-Stylesheet` (the same-origin URL of the
  `CHAT_BRAND_STYLESHEET_FILE` stylesheet, empty without one) and
  `X-Chat-Plugin-Token`;
- removed from the client request: every `X-Chat-*` header, `Cookie`,
  `Authorization`, `Proxy-Authorization` and any trailer, so the plugin
  never sees the session;
- unchanged: the `HX-*` headers.

The SDK refuses a request without the UI token, which only the host knows and
which changes on every plugin start, removes it, and hands the handler the
`HostClient` and the `Request` (`pluginsdk.RequestFromContext`) in the request
context.

A plugin answers like the host: a full document by default, the fragment of
the page when the request carries `HX-Request`. Links and form actions in
its HTML are public paths, built under `Request.BasePath`; redirect and HTMX
navigation targets are plugin paths, such as `/?saved=1`, which the host maps
under the base path. On the way back the host drops `Set-Cookie`,
`Clear-Site-Data`, `Refresh`, `Service-Worker-Allowed`, every security
header, every `X-Chat-*` header and the cache headers, so its own headers
are the only ones and every plugin page is `Cache-Control: no-store`.
Interim (1xx) responses and trailers are not relayed. The host maps
`Location` and the HTMX navigation headers (`HX-Redirect`, `HX-Location`,
also in its JSON form, `HX-Push`, `HX-Push-Url`, `HX-Replace-Url`; `false`
passes unchanged in the history headers) under the base path, keeping
escaped segments. An absolute target on the plugin's own loopback origin
counts as a plugin path, `/` when it has none. A `Location` on another
origin, or with an escaped dot segment, is a 502; such an HTMX header is
dropped. The host reads a plugin response whole, at most 4 MiB, before it
answers: nothing is streamed, and a response cut off midway or above the
limit is a 502. A plugin request lasts at most 20 seconds from the moment
the proxy takes it, request body, the wait for a plugin restart and response
included, so the host can still answer within its own 30-second write
timeout.

A bundled plugin page links the host assets the shared layout does
(`/assets/js/theme.js`, `/assets/css/output.css`, htmx and the shadcn-templ
bundle of `ui.Scripts()`, which the same build hashes alike), then the brand
stylesheet of `Request.BrandStylesheet`, and composes the components of
`internal/adapter/driving/http/components` and `ui/` without copying them.
`assets/css/globals.css` scans `plugins/**/*.templ`, so their classes are in
`output.css`. A third-party plugin links the same host stylesheets or serves
its own under its base path.

The host Content Security Policy applies unchanged: scripts, styles, images
and fonts from the host origin only (`/assets` or the plugin base path), no
inline script or style, and `frame-ancestors 'none'`, so plugin pages are
full navigations, never frames. Like every page of a signed-in member, a
plugin page also allows the image origins of the tenant, since an htmx
navigation from it into a conversation keeps its policy; a plugin cannot
change that list.

An unknown plugin, or one without pages, is a 404; a plugin that is not
running and cannot restart yet is a 503; a plugin that fails to answer is a
502. Each is rendered as a host page or fragment.

## Trust model

A plugin runs as the same operating-system user as `serve`, with no
namespace, credential or filesystem restriction. It can read anything the
host process can, including the host environment through
`/proc/<pid>/environ`, and it can reach the other plugins' processes. The
environment filter and the mutual TLS of the gRPC channel are narrow
protections against accidental exposure and other local clients, not a
boundary against a hostile plugin. Through the Host service a plugin reaches
only its own settings, but for any tenant ID. Install only plugins trusted
with the application's secrets and the data of every tenant. Only the operator may
write to the plugins directory.

## Build, name and install

- Name: `^[a-z][a-z0-9-]{0,62}$`, equal to the executable file name and to the
  `Name` returned by `Describe`.
- Build a bundled plugin with `make plugin-<name>` or all of them with
  `make plugins`, into `bin/plugins/` (`CGO_ENABLED=0`, `-trimpath`).
- Ship: the image builds every bundled plugin into `/plugins`, owned by root
  and read-only, and sets `CHAT_PLUGINS_DIR=/plugins`. A derived image adds
  a third-party plugin with `COPY --chown=0:0 --chmod=0555`.
- Install: put the executable directly in `CHAT_PLUGINS_DIR`. In
  development, `bin/plugins` is a build output of `make plugins`, which
  removes any file that is not a bundled plugin: point `CHAT_PLUGINS_DIR`
  at another directory to try other plugins. It must be a
  regular executable file, not writable by group or others; a symbolic link
  must point at a file directly in the directory. The directory itself must not be
  writable by group or others, nor any directory on its path, including those that
  hold a symbolic link followed on the way, unless it has the sticky bit (as
  `/tmp` does). The plugins, the directory and every directory on its path
  must be owned by root or by the account running `serve`. Otherwise `serve`
  refuses to start, or skips the plugin.
