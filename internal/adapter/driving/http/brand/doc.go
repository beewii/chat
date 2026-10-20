// Package brand loads the runtime brand of a deployment and serves its files.
//
// Load reads the configured logo, favicon, stylesheet and assets directory
// once at startup and validates them: type by extension and content, size
// limits, and a stylesheet without @import or absolute URL. It also requires
// an https source URL, which every page links to. A bad file or URL is a
// startup error.
//
// The stylesheet check is best effort: it gives the operator a clear error,
// and CSS escapes can get past it. The page content security policy, which
// allows same-origin styles, fonts and images only, is the control the
// browser enforces either way.
//
// The logo, favicon and stylesheet paths are trusted operator configuration
// and are read wherever they lead, symbolic links included, because volume
// mounts such as Kubernetes ConfigMaps and secrets are links. The assets
// directory is enumerated, so it is flat and read through os.Root: no entry
// can lead outside it, and hidden entries, such as the ..data links of
// Kubernetes volumes, are skipped.
//
// Pack serves the files under Prefix from memory. The logo, favicon and
// stylesheet get content-hashed URLs cached as immutable; assets keep their
// names, which the stylesheet references relatively, and are revalidated by
// ETag. Every response carries a sandboxing content security policy, so an
// SVG opened on its own runs and loads nothing. The package never names a
// brand: the zero Pack is the default brand of the components package.
package brand
