package components

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// SidebarID names the application sidebar for its triggers.
const SidebarID = "app-sidebar"

// SidebarCookie is written by the shadcn-templ sidebar script: "false" once
// the member hides the sidebar.
const SidebarCookie = "sidebar_state"

// Shell is the navigation around a signed-in tenant page. OrganizationSlug
// is empty outside an organization, such as in the tenant console: the
// sidebar then has no organization switcher or organization links.
type Shell struct {
	OrganizationSlug string
	OrganizationName string
	// Organizations feeds the organization switcher, the current one
	// included.
	Organizations []OrganizationOption
	// HomeHref is the organization home, empty when it leads to the chat.
	// ChatHref starts a conversation, empty without the chat permission.
	HomeHref string
	ChatHref string
	// ConversationGroups are the member's most recent conversations by
	// recency; ActiveConversation is the href of the conversation the page
	// shows. SearchHref searches them all, empty without the chat.
	ConversationGroups []ConversationGroup
	ActiveConversation string
	SearchHref         string
	Collapsed          bool
	// DeleteTarget opens the deletion dialog on its conversation, the page
	// of .../delete; nil otherwise.
	DeleteTarget *ConversationLink
	// Console is the management console of the application switcher; its
	// empty Href leaves the sidebar head static.
	Console AppLink
	User    UserMenu
}

// AppLink is another application of the deployment, reached by a plain
// link that carries no token or conversation.
type AppLink struct {
	Href string
	Name string
}

// ConversationLink is one conversation of the sidebar.
type ConversationLink struct {
	ID    string
	Href  string
	Title string
}

// OrganizationOption is one organization of the switcher with the member's
// role in it.
type OrganizationOption struct {
	Slug string
	Name string
	Role string
}

// UserMenu lists who is signed in and the destinations of the account menu.
type UserMenu struct {
	// ID identifies the signed-in account. FirstName greets the member; it
	// is empty when the identity names no one, only an email.
	ID        string
	Name      string
	FirstName string
	Email     string
	// MembersHref and TeamsHref are empty without the permission to manage
	// members or teams. UsageHref shows the member's own budget, empty unless
	// the gateway knows the member.
	MembersHref string
	TeamsHref   string
	UsageHref   string
	// UsageCurrent is set on the usage page, which the budget preview of the
	// sidebar then marks as current.
	UsageCurrent  bool
	TenantConsole bool
}

// Initials returns the avatar fallback of a name: the first letter of its
// first two words, upper-cased.
func Initials(name string) string {
	words := strings.Fields(name)
	var initials strings.Builder
	for _, word := range words[:min(2, len(words))] {
		first, _ := utf8.DecodeRuneInString(word)
		initials.WriteRune(unicode.ToUpper(first))
	}
	return initials.String()
}

// ofName writes "de <name>", elided before a vowel ("d'Atelier Nord").
func ofName(name string) string {
	first, _ := utf8.DecodeRuneInString(name)
	if strings.ContainsRune("AEIOUYÀÂÄÉÈÊËÎÏÔÖÙÛÜaeiouyàâäéèêëîïôöùûü", first) {
		return "d'" + name
	}
	return "de " + name
}
