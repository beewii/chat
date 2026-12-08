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
// never decide what the viewer may do. The sidebar collapses to an icon rail
// (CollapsibleIcon); the organizations, from two on, and the management
// pages live in the account menu. Its Console AppLink, set from
// configuration, turns the sidebar head into the applications menu (the chat,
// current, then a plain link to the console, repeated in the fallback
// navigation); without it the head shows the brand alone. The product name is rendered by
// BrandName only, from DefaultBrandName until the brand is configurable; no
// other component names a brand. UI copy comes from the message catalogs of
// internal/i18n in the request language, through t(ctx, key); the strings
// the scripts show are rendered once per page by ClientMessages. usage.templ holds
// UsageOverview, the member's budget per period from a UsageBudget with an
// SVG gauge for a limited period (drawn with attributes, which the CSP
// allows), the pace of the month and the ModelTariffs of the offered models,
// and UsageToday, the sidebar's preview of the day; amounts, sizes and dates
// take their separators, units and month names from the catalogs, and dates
// are in the server's time zone. pseudonymization.templ
// holds ReviewCard, the review of a held message, and ReplacementValues, the
// values detected grouped by kind, each beside the short name of its
// pseudonym, which a sent message unfolds.
// chat.templ holds the Thread, wrapped in the message-scroller primitive, the
// messages and the ChatComposer with its model dialog (a command list with
// search and capability filters) and its collection listbox (the select
// primitive), whose pills chat.js swaps in for the native selects. Every
// control of the composer row is 40 px tall (composerPill, composerSelect,
// roundButton). markdown.go renders a reply's sanitized Markdown, keeps
// only the images of the origins WithImageOrigins put in the context, each
// loaded lazily with no referrer, puts a notice naming the host in place of
// every other image, frames its code blocks and tables, and,
// through ReplyMarkdown, turns its
// stored [n] citations into chips linking to the source cards citedSources
// draws under the reply (SourceID); both passes run after sanitizing and add
// only trusted markup. conversation.templ holds the actions of a
// conversation (ConversationActions, ConversationMenu), TooltipButton, and
// the search (a command list of the recent conversations) and deletion
// dialogs the shell renders on every chat page.
package components
