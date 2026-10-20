// Package components holds application-owned templ components of the HTTP
// adapter. They compose the shadcn-templ primitives of the ui subpackage,
// copied there by the shadcn-templ CLI, through their props and Class; the
// class sets of the shared controls live in classes.go.
//
// shell.templ holds AppShell, CenteredShell, ConsoleShell, BrandName and
// LiveRegions; page.templ the management building blocks (PageHeader,
// ConsoleTabs, StatusBadge, ResourceList and its rows, FormCard and its
// fields, TableCard, ErrorAlert, InfoNotice). A Shell value carries what the
// sidebar shows; the HTTP adapter builds it from the request so templates
// never decide what the viewer may do. The product name comes from the Brand
// the handler stores in the request context (WithBrand, BrandFrom); no
// component names a brand itself. UI copy is French.
package components
