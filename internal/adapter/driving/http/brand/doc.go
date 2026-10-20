// Package brand loads the runtime brand of a deployment and serves its files.
//
// Load reads the configured logo, favicon, stylesheet and assets directory
// once at startup and validates them: type by extension and content, size
// limits, and a stylesheet that stays within the same-origin content security
// policy (no @import, no absolute URL). A bad file is a startup error. The
// assets directory is flat and read through os.Root, so no entry can escape
// it; hidden entries, such as the ..data links of Kubernetes volumes, are
// skipped.
//
// Pack serves the files under Prefix from memory. The logo, favicon and
// stylesheet get content-hashed URLs cached as immutable; assets keep their
// names, which the stylesheet references relatively, and are revalidated by
// ETag. Every response carries a sandboxing content security policy, so an
// SVG opened on its own runs and loads nothing. The package never names a
// brand: the zero Pack is the default brand of the components package.
package brand
