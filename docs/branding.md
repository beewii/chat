# Branding

The chat carries no fixed brand. One image serves any deployment, which names
and styles the product at runtime: Beewii Chat, a partner brand, or a
customer's own. No template, stylesheet or core package names a brand; the
repository ships a neutral one, called `Chat`, with the default palette.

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

The name and tagline appear next to the logo in every shell. The name ends
every page title and names the sender and the product in access emails.
`CHAT_SOURCE_URL` is the source link every page shows: the chat is AGPL-3.0,
and a deployment that changes the code must point it at its own source.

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
  --palette-primary-600: #1f5fbf;
  --palette-primary-700: #1a4f9f;
  --palette-font-brand: "Brand", var(--palette-font-sans);
}
```

Override the layer 1 variables of `assets/css/theme/palette.css` only:

- `--palette-primary-50` to `--palette-primary-900`: actions, links, focus,
  accents;
- `--palette-neutral-50` to `--palette-neutral-950`: text, surfaces, borders;
- `--palette-surface-950` to `--palette-surface-600` and
  `--palette-surface-accent`: dark mode surfaces;
- `--palette-success-*`, `--palette-warning-*`, `--palette-danger-*`: status
  colors;
- `--palette-white`;
- `--palette-font-sans`, `--palette-font-mono` and `--palette-font-brand`,
  the typeface of the product name.

`assets/css/theme/tokens.css` maps these values to semantic roles for light
and dark (`.dark`); keep the contrast those roles require, at least 4.5:1 for
text and 3:1 for controls. Overriding a semantic role or a component rule is
not a supported contract and may break with any release.

## BeeWii brand pack

The Beewii Chat deployment keeps its brand pack in its deployment repository,
not here:

- the BeeWii monogram as logo and favicon;
- a stylesheet that maps the primitives of the BeeWii Design System (brand
  blue, slate neutrals, ink dark surfaces, its green, amber and red) to the
  `--palette-*` variables, and Quicksand to `--palette-font-brand`;
- Quicksand (SIL Open Font License) in the assets directory;
- `CHAT_BRAND_NAME` and `CHAT_BRAND_TAGLINE` as the deployment names the
  product.

The pack is mounted read-only into the container, for example as a Kubernetes
ConfigMap or a Compose volume, and the `CHAT_BRAND_*` variables point at it.

## Later

Per-tenant branding, provisioned by the console as an App Covenant resource,
is not supported yet; see the [Roadmap](roadmap.md).
