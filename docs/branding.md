# Branding

The chat carries no fixed brand. One image serves any deployment, which names
and styles the product at runtime: Beewii Chat, a partner brand, or a
customer's own. No template, stylesheet or core package names a brand; the
repository ships a neutral one, called `Chat`, with the default palette: the palette of the design system v2
(neutrals tinted toward hue 265, a blue brand, a honey highlight), Schibsted
Grotesk and Geist Mono.

## Variables

| Variable | Default | Rule |
|---|---|---|
| `CHAT_BRAND_NAME` | `Chat` | 1 to 40 characters, no surrounding spaces or control characters |
| `CHAT_BRAND_TAGLINE` | empty | at most 60 characters, same rule |
| `CHAT_BRAND_LOGO_FILE` | empty | `.svg`, `.png` or `.ico`, at most 512 KiB |
| `CHAT_BRAND_FAVICON_FILE` | empty | `.svg`, `.png` or `.ico`, at most 512 KiB |
| `CHAT_BRAND_STYLESHEET_FILE` | empty | `.css`, UTF-8, at most 64 KiB |
| `CHAT_BRAND_ASSETS_DIR` | empty | flat directory, at most 32 files, 2 MiB each, 8 MiB in all |
| `CHAT_SOURCE_URL` | `https://github.com/beewii/chat` | absolute `https` URL |
| `CHAT_CONSOLE_URL` | empty | absolute URL without credentials, query or fragment, at most 2048 characters, `https` in production |
| `CHAT_CONSOLE_NAME` | `Console` | same rule as `CHAT_BRAND_NAME` |

The name and tagline appear next to the logo in every shell. The name ends
every page title and names the sender and the product in access emails.
`CHAT_SOURCE_URL` is the source link every page shows: the chat is AGPL-3.0,
and a deployment that changes the code must point it at its own source.

`CHAT_CONSOLE_URL` turns the head of the sidebar into an application switcher:
the menu lists the chat, current, then the console under `CHAT_CONSOLE_NAME`,
a plain link opened in the same tab. No name is written in the code, so a
brand names its console here. Empty, the head shows the brand alone.

`serve` reads the files once, before it opens anything else, and refuses to
start when one is missing, empty, too large, of another type than its
extension says, or when the stylesheet breaks the rules below. The worker uses
the name only.

## Files

The logo, favicon and stylesheet are served under `/brand/` with
content-hashed names (`/brand/theme-<hash>.css`) and a one-year immutable
cache, so a new file reaches browsers with the next deployment. The logo is
decorative: the name always follows it. Assets are served under
`/brand/assets/<name>`, revalidated daily by ETag; names use letters, digits,
dots, dashes and underscores, and end with `.woff2`, `.woff`, `.svg`, `.png`,
`.webp`, `.jpg` or `.jpeg`. The directory is read through `os.Root`, so no
entry can lead outside it, and hidden entries, such as the `..data` links of a
Kubernetes volume, are skipped. Every brand response carries a sandboxing
content security policy: an SVG opened on its own runs and loads nothing.

## Stylesheet

The stylesheet loads after `output.css`. The pages keep their content security
policy, which allows same-origin styles and fonts only, so the server refuses a
stylesheet with `@import` or an absolute URL (`https:`, `data:`, `//`). That
check only gives an early, clear error; the policy is what the browser
enforces.
Reference assets with relative URLs, which resolve under `/brand/`:

```css
@font-face {
  font-family: "Brand";
  font-display: swap;
  src: url("assets/brand.woff2") format("woff2");
}

:root {
  --palette-brand-600: #1f5fbf;
  --palette-brand-700: #1a4f9f;
  --palette-font-brand: "Brand", var(--palette-font-sans);
}
```

Override the layer 1 variables of `assets/css/theme/palette.css` only:

- `--palette-brand-50` to `--palette-brand-900`: links, focus, selection, the
  send action;
- `--palette-neutral-0` to `--palette-neutral-950` (with 25 and 550): text,
  surfaces, borders and the ink of the primary action;
- `--palette-ink-sidebar`: the light sidebar;
- `--palette-dark-950` to `--palette-dark-750`: dark mode surfaces;
- `--palette-honey-*`: text highlights;
- `--palette-success-*`, `--palette-warning-*`, `--palette-danger-*`,
  `--palette-info-*`: status colors;
- `--palette-teal-*`, `--palette-rose-*`, `--palette-violet-*`,
  `--palette-amber-*`: tints of avatars and application tiles;
- `--palette-font-sans`, `--palette-font-mono` and `--palette-font-brand`,
  the typeface of the product name.

`assets/css/theme/tokens.css` maps these values to semantic roles for light
and dark (`.dark`). Translucent roles (`*-soft`, `*-border`, hover and
selection veils) mix a palette color with transparency, so they follow an
override. Keep the contrast those roles require, at least 4.5:1 for text and
3:1 for controls.

The design system v2 renamed the palette: `--palette-primary-*` became
`--palette-brand-*`, `--palette-surface-*` became `--palette-dark-*`, and
`--palette-white` became `--palette-neutral-0`. A stylesheet written for the
former names no longer applies and must be renamed. Overriding a semantic role or a component rule is
not a supported contract and may break with any release.

## BeeWii brand pack

The Beewii Chat deployment keeps its brand pack in its deployment repository,
not here:

- the BeeWii monogram as logo and favicon;
- no color stylesheet: the default palette and typefaces are those of the
  BeeWii Design System v2;
- `CHAT_BRAND_NAME` and `CHAT_BRAND_TAGLINE` as the deployment names the
  product, and `CHAT_CONSOLE_NAME=BeeWii Console` with `CHAT_CONSOLE_URL`
  pointing at the deployment's console.

The pack is mounted read-only into the container, for example as a Kubernetes
ConfigMap or a Compose volume, and the `CHAT_BRAND_*` variables point at it.

## Later

Per-tenant branding, provisioned by the console as an App Covenant resource,
is not supported yet; see the [Roadmap](roadmap.md).
