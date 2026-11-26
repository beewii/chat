package httpadapter

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	appcomponents "github.com/beewii/chat/internal/adapter/driving/http/components"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

// conversationMode is what the conversation page offers besides the thread:
// renaming the conversation or confirming its deletion.
type conversationMode string

const (
	conversationRead   conversationMode = ""
	conversationRename conversationMode = "rename"
	conversationDelete conversationMode = "delete"
)

// titleState is the rename form: the title submitted and why it was refused.
type titleState struct {
	Draft string
	Error string
}

type searchState struct {
	Organization tenantdomain.Organization
	Shell        appcomponents.Shell
	Query        string
	// Searched is false until the member types a query.
	Searched bool
	Results  []searchResult
}

type searchResult struct {
	Href  string
	Title string
	Date  string
}

// searchConversations finds the member's conversations by title. The search
// field asks for its results alone (HX-Target) as the member types; a page
// or boosted navigation gets the whole page.
func (h *handler) searchConversations(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil {
		h.renderNewChat(w, r, http.StatusServiceUnavailable, chatState{})
		return
	}
	access := organizationAccessFromRequest(r)
	state := searchState{Organization: access.Organization, Query: r.URL.Query().Get("q")}
	state.Searched = strings.TrimSpace(state.Query) != ""
	if state.Searched {
		conversations, err := h.chat.SearchConversations(r.Context(), chatOwner(r), state.Query)
		if err != nil {
			h.chatFailure(w, r, "search conversations", err)
			return
		}
		now := time.Now()
		for _, conversation := range conversations {
			state.Results = append(state.Results, searchResult{
				Href:  conversationPath(access.Organization.Slug, conversation.ID),
				Title: conversation.Title,
				Date:  appcomponents.ConversationDate(r.Context(), conversation.UpdatedAt, now),
			})
		}
	}
	// Search as you type refreshes the results only: no shell, so the
	// organization is remembered by the search page itself.
	if isHTMX(r) && r.Header.Get("HX-Target") == searchResultsID {
		h.render(w, r, http.StatusOK, searchResults(state))
		return
	}
	state.Shell = h.organizationShell(w, r, access)
	state.Shell.ActiveConversation = searchPath(access.Organization.Slug)
	h.renderPageOrFragment(w, r, http.StatusOK, searchPage(state), searchMain(state))
}

func (h *handler) renameConversationForm(w http.ResponseWriter, r *http.Request) {
	h.renderConversationMode(w, r, http.StatusOK, composerState{}, conversationRename, titleState{})
}

func (h *handler) renameConversation(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil {
		h.notFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		h.renderConversationMode(w, r, http.StatusBadRequest, composerState{}, conversationRename, titleState{Error: t(r.Context(), formUnreadable)})
		return
	}
	title, conversationID := r.PostFormValue("title"), r.PathValue("conversationID")
	err := h.chat.RenameConversation(r.Context(), chatOwner(r), conversationID, title)
	var validation *chatdomain.ValidationError
	switch {
	case err == nil:
		h.redirectToConversation(w, r, conversationID)
	case errors.As(err, &validation):
		h.renderConversationMode(w, r, http.StatusUnprocessableEntity, composerState{}, conversationRename, titleState{Draft: title, Error: titleError(r.Context(), validation)})
	default:
		h.chatFailure(w, r, "rename conversation", err)
	}
}

func (h *handler) deleteConversationForm(w http.ResponseWriter, r *http.Request) {
	h.renderConversationMode(w, r, http.StatusOK, composerState{}, conversationDelete, titleState{})
}

// deleteConversation deletes at once. chat.js defers the post, so the member
// can undo for a few seconds, and asks for a 204 (HX-Request) to tell a
// deletion from a redirect to sign in; without JavaScript the confirmation
// is the last step.
func (h *handler) deleteConversation(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil {
		h.notFound(w, r)
		return
	}
	if err := h.chat.DeleteConversation(r.Context(), chatOwner(r), r.PathValue("conversationID")); err != nil {
		h.chatFailure(w, r, "delete conversation", err)
		return
	}
	if isHTMX(r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, chatPath(organizationAccessFromRequest(r).Organization.Slug), http.StatusSeeOther)
}

// exportConversation downloads the conversation as Markdown: its title, then
// each message as it reads in the thread, with the names of its documents. The content is the member's own,
// so it is written as stored.
func (h *handler) exportConversation(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil {
		h.notFound(w, r)
		return
	}
	conversation, messages, err := h.chat.Conversation(r.Context(), chatOwner(r), r.PathValue("conversationID"))
	if err != nil {
		h.chatFailure(w, r, "export conversation", err)
		return
	}
	// The export only names the model: it reads no profile.
	models, err := h.chat.Models(r.Context(), tenantFromRequest(r).ID, gatewayToken(r))
	if err != nil {
		h.logger.WarnContext(r.Context(), "list chat models", "error", err)
	}
	ctx := r.Context()
	parts := []string{"# " + conversation.Title}
	// Each reply is named after the model of the message it answers.
	var model, label string
	for _, message := range messages {
		if message.Role == chatdomain.RoleUser {
			model = message.Model
			label = appcomponents.ModelLabel(model, models)
		}
		switch {
		case message.Status == chatdomain.StatusReview:
			// Not sent: it waits for the member's review.
		case message.Role == chatdomain.RoleUser:
			part := "**" + t(ctx, "chat.export.you") + "**\n\n" + message.Content
			if len(message.Documents) > 0 {
				names := make([]string, len(message.Documents))
				for i, document := range message.Documents {
					names[i] = document.Name
				}
				part += "\n\n> " + t(ctx, "chat.export.documents", strings.Join(names, ", "))
			}
			parts = append(parts, part)
		case message.Status == chatdomain.StatusPending:
			parts = append(parts, "**"+t(ctx, "chat.export.speaker", label)+"**\n\n> "+t(ctx, "chat.export.pending"))
		default:
			speaker := t(ctx, "chat.export.speaker", label)
			// The gateway names the served model: it reads literally, as the
			// references below do.
			if served := appcomponents.ServedModel(message, model, label); served != "" {
				speaker = t(ctx, "chat.export.speaker_served", label, markdownText(served))
			}
			reply := "**" + speaker + "**"
			if message.Content != "" {
				reply += "\n\n" + message.Content
			}
			switch message.Status {
			case chatdomain.StatusStopped:
				reply += "\n\n> " + t(ctx, "chat.stopped")
			case chatdomain.StatusFailed:
				reply += "\n\n> " + appcomponents.FailureTitle(ctx, message.Failure)
			}
			// The references of the passages the reply cites, never their
			// text, which the chat does not keep.
			if len(message.Citations) > 0 {
				reply += "\n\n" + t(ctx, "chat.sources") + "\n"
				for _, citation := range message.Citations {
					citation.DocumentName, citation.DocumentPath = markdownText(citation.DocumentName), markdownText(citation.DocumentPath)
					citation.SourceName, citation.CollectionName = markdownText(citation.SourceName), markdownText(citation.CollectionName)
					reply += "\n- " + appcomponents.CitationLine(citation)
				}
			}
			parts = append(parts, reply)
		}
	}
	header := w.Header()
	header.Set("Content-Type", "text/markdown; charset=utf-8")
	header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": exportFileName(conversation.Title)}))
	header.Set("Cache-Control", "no-store")
	if _, err := w.Write([]byte(strings.Join(parts, "\n\n") + "\n")); err != nil {
		h.logger.WarnContext(r.Context(), "write conversation export", "error", err)
	}
}

// markdownPunctuation escapes the ASCII punctuation Markdown reads as
// syntax, and the ampersand of entities.
var markdownPunctuation = strings.NewReplacer(`\`, `\\`, "`", "\\`", `*`, `\*`, `_`, `\_`, `[`, `\[`, `]`, `\]`, `(`, `\(`, `)`, `\)`,
	`#`, `\#`, `!`, `\!`, `<`, `\<`, `>`, `\>`, `|`, `\|`, `~`, `\~`, `{`, `\{`, `}`, `\}`, `&`, `\&`)

// markdownText is text from outside the conversation, such as a document
// name RAG gives, as Markdown reads it literally: on one line, with its
// punctuation escaped, so it adds no link, image, HTML or block.
func markdownText(text string) string {
	return markdownPunctuation.Replace(strings.Join(strings.Fields(text), " "))
}

// exportFileName keeps the letters, digits, single spaces, hyphens and
// underscores of a title, so the name is safe on every file system.
func exportFileName(title string) string {
	name := strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, title)), " ")
	if name == "" {
		name = "conversation"
	}
	return name + ".md"
}

func titleError(ctx context.Context, err *chatdomain.ValidationError) string {
	switch {
	case err.Message == "must not be empty":
		return t(ctx, "chat.title_empty")
	case strings.HasPrefix(err.Message, "must be at most"):
		return t(ctx, "chat.title_too_long", 80)
	default:
		return t(ctx, "chat.title_invalid")
	}
}

// searchResultsID is the region the search field refreshes.
const searchResultsID = "search-results"

func searchPath(organizationSlug string) string {
	return chatPath(organizationSlug) + "/search"
}

// titlePart is a run of a result's title, a match of the words searched or
// not.
type titlePart struct {
	text  string
	match bool
}

// titleParts cuts a title around the matches of query, ignoring case, as the
// search does.
func titleParts(title, query string) []titlePart {
	query = strings.TrimSpace(query)
	if query == "" {
		return []titlePart{{text: title}}
	}
	pattern := regexp.MustCompile("(?i)" + regexp.QuoteMeta(query))
	var parts []titlePart
	start := 0
	for _, match := range pattern.FindAllStringIndex(title, -1) {
		if match[0] > start {
			parts = append(parts, titlePart{text: title[start:match[0]]})
		}
		parts = append(parts, titlePart{text: title[match[0]:match[1]], match: true})
		start = match[1]
	}
	if start < len(title) {
		parts = append(parts, titlePart{text: title[start:]})
	}
	return parts
}
