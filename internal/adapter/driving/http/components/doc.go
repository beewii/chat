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
// never decide what the viewer may do. Its Console AppLink, set from
// configuration, turns the sidebar head into the applications menu (the chat,
// current, then a plain link to the console, repeated in the fallback
// navigation); without it the head shows the brand alone. The product name is rendered by
// BrandName only, from DefaultBrandName until the brand is configurable; no
// other component names a brand. UI copy is French. usage.templ holds
// UsagePeriods, the member's budget per period from a UsageBudget, with the
// progress primitive for a limited period; amounts are written the French
// way and dates in the server's time zone.
package components
