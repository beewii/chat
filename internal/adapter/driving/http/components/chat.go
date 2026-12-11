package components

import (
	"context"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/a-h/templ"

	selectui "github.com/beewii/chat/internal/adapter/driving/http/ui/select"
	"github.com/beewii/chat/internal/adapter/driving/http/ui/textarea"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// failureNotice explains a failed reply and what the member can do.
type failureNotice struct {
	Title, Body string
}

func failureNoticeOf(ctx context.Context, failure chatdomain.Failure) failureNotice {
	switch failure {
	case chatdomain.FailureRejected:
		return failureNotice{t(ctx, "chat.failure.rejected_title"), t(ctx, "chat.failure.rejected_body")}
	case chatdomain.FailureRateLimited:
		return failureNotice{t(ctx, "chat.failure.rate_limited_title"), t(ctx, "chat.failure.rate_limited_body")}
	case chatdomain.FailureContextTooLong:
		return failureNotice{t(ctx, "chat.failure.context_too_long_title"), t(ctx, "chat.failure.context_too_long_body")}
	case chatdomain.FailureModelUnavailable:
		return failureNotice{t(ctx, "chat.failure.model_unavailable_title"), t(ctx, "chat.failure.model_unavailable_body")}
	case chatdomain.FailureRAGUnavailable:
		return failureNotice{t(ctx, "chat.failure.rag_unavailable_title"), t(ctx, "chat.failure.rag_unavailable_body")}
	case chatdomain.FailureCollectionUnreadable:
		return failureNotice{t(ctx, "chat.failure.collection_unreadable_title"), t(ctx, "chat.failure.collection_unreadable_body")}
	default:
		return failureNotice{t(ctx, "chat.failure.unavailable_title"), t(ctx, "chat.failure.unavailable_body")}
	}
}

// CitationLine is the reference of a cited passage as a reply lists it, in
// plain text: its number as the reply cites it, the document and its path,
// then the source and the collection.
func CitationLine(c chatdomain.Citation) string {
	line := "[" + strconv.Itoa(c.Number) + "] " + c.DocumentName
	if c.DocumentPath != "" && c.DocumentPath != c.DocumentName {
		line += " (" + c.DocumentPath + ")"
	}
	if origin := citationOrigin(c); origin != "" {
		line += " - " + origin
	}
	return line
}

// citationOrigin names where a cited document comes from: its source, then
// its collection.
func citationOrigin(c chatdomain.Citation) string {
	var origin []string
	for _, name := range []string{c.SourceName, c.CollectionName} {
		if name != "" {
			origin = append(origin, name)
		}
	}
	return strings.Join(origin, ", ")
}

// FailureTitle names why a reply failed, as its notice does.
func FailureTitle(ctx context.Context, failure chatdomain.Failure) string {
	return failureNoticeOf(ctx, failure).Title
}

// ChatSwap is how the forms of a conversation swap the page they lead to:
// the whole body, as a boosted navigation does, cross-faded where the
// browser supports view transitions.
const ChatSwap = "innerHTML transition:true"

// Composer is the message form of a new or open conversation.
type Composer struct {
	Action string
	Draft  string
	// FieldError explains why the server refused the message.
	FieldError string
	// ModelLabel names the model the message goes to.
	ModelLabel string
	// Models and Selected offer the model of the message. Model is the one
	// it goes to when no model can be offered, as when the gateway cannot
	// list them for an open conversation.
	Models   []chatdomain.Model
	Selected string
	Model    string
	// Current is the model of an open conversation's latest message:
	// choosing another tells that the whole conversation goes to it.
	Current string
	// Profiles tell what the gateway applies to each model; nil when the
	// chat does not read them.
	Profiles map[string]chatdomain.ModelProfile
	// Collections offer the RAG collection of the message beside the
	// model, with Collection the one chosen, empty for none; none is offered
	// when the list is empty. CollectionsFailed says that they could not be
	// read: Collections then hold at most the conversation's own.
	Collections       []chatdomain.Collection
	Collection        string
	CollectionsFailed bool
	// Disabled refuses input; Help then says why.
	Disabled bool
	Help     string
	// StopPath is the path of the reply being generated: the composer then
	// offers Stop instead of Send.
	StopPath string
	// SwapOOB renders the composer as an out-of-band swap, which a finished
	// stream carries.
	SwapOOB bool
	// AttachLimit bounds the documents of one message, all together;
	// Reattach names the documents to choose again after a refusal.
	AttachLimit int64
	Reattach    []string
}

// pseudonymizations are the notices of the models the composer may send to,
// each with whether it is the one selected. A notice names its model as the
// model select does (labels, from OfferedLabels), so the one shown stays true
// without JavaScript once the member picks another.
func (c Composer) pseudonymizations(ctx context.Context, labels map[string]string) []pseudonymizationNotice {
	if c.Profiles == nil {
		return nil
	}
	type named struct{ id, name string }
	models := []named{{c.Model, c.ModelLabel}}
	if len(c.Models) > 0 {
		models = models[:0]
		for _, model := range c.Models {
			models = append(models, named{model.ID, labels[model.ID]})
		}
	}
	var notices []pseudonymizationNotice
	for _, model := range models {
		notice, ok := Pseudonymization(ctx, c.Profiles, model.id)
		if !ok || model.id == "" {
			continue
		}
		notices = append(notices, pseudonymizationNotice{
			ModelPseudonymization: notice,
			Model:                 model.id,
			ModelName:             model.name,
			Text:                  t(ctx, "composer.pseudonymization_status", model.name, lowerFirst(notice.Label)),
			Selected:              len(c.Models) == 0 || model.id == c.Selected,
		})
	}
	return notices
}

// collectionItems are the collections the message may be addressed to, none
// first, as the native select and the listbox offer them.
func (c Composer) collectionItems(ctx context.Context) []selectui.ItemData {
	items := make([]selectui.ItemData, 0, len(c.Collections)+1)
	items = append(items, selectui.ItemData{Value: "", Label: t(ctx, "composer.collection_none")})
	for _, collection := range c.Collections {
		items = append(items, selectui.ItemData{Value: collection.ID, Label: collection.Name})
	}
	return items
}

// lowerFirst lowers the first letter of s, which a notice continues after
// the model name.
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	first, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(first)) + s[size:]
}

type pseudonymizationNotice struct {
	ModelPseudonymization
	Model     string
	ModelName string
	Text      string
	Selected  bool
}

// MessageView is how a message renders in its conversation.
type MessageView struct {
	// Model is the model the message was addressed to, named ModelLabel.
	Model      string
	ModelLabel string
	// ReplyPath is the path of the reply's routes; MessagePath that of a
	// held message's.
	ReplyPath   string
	MessagePath string
	// Latest marks the last message, whose reply can be regenerated.
	Latest bool
}

// MessageViews are the views of a conversation's messages, oldest first,
// each named after the model it was addressed to: a reply, the one of the
// member message it answers. models name them; replyPath and messagePath
// give each message its routes.
func MessageViews(messages []chatdomain.Message, models []chatdomain.Model, replyPath, messagePath func(int64) string) []MessageView {
	views := make([]MessageView, len(messages))
	var model string
	for i, m := range messages {
		if m.Role == chatdomain.RoleUser {
			model = m.Model
		}
		views[i] = MessageView{Model: model, ModelLabel: ModelLabel(model, models), ReplyPath: replyPath(m.ID), MessagePath: messagePath(m.ID), Latest: i == len(messages)-1}
	}
	return views
}

// replyLabel names a reply's article after its model, and the model that
// served it when that one is worth naming.
func replyLabel(ctx context.Context, m chatdomain.Message, view MessageView) string {
	if served := ServedModel(m, view.Model, view.ModelLabel); served != "" {
		return t(ctx, "chat.reply_from_served", view.ModelLabel, served)
	}
	return t(ctx, "chat.reply_from", view.ModelLabel)
}

// ServedModel is the model that served a reply when it is worth naming
// beside the model it was addressed to, model, named label: one the gateway
// reported that is neither of them, such as the provider identifier a
// virtual model routed the reply to.
func ServedModel(m chatdomain.Message, model, label string) string {
	served := m.ServedModel
	if served == "" || served == model || served == label || served == model[strings.LastIndex(model, "/")+1:] {
		return ""
	}
	return served
}

func messageID(m chatdomain.Message) string {
	return "message-" + strconv.FormatInt(m.ID, 10)
}

func (c Composer) textarea(ctx context.Context) textarea.Props {
	attributes := templ.Attributes{"aria-describedby": "composer-help"}
	if c.FieldError != "" {
		attributes["aria-describedby"] = "composer-error composer-help"
		attributes["aria-invalid"] = "true"
	}
	placeholder := t(ctx, "composer.placeholder")
	if c.Disabled {
		placeholder = ""
	}
	return textarea.Props{
		ID:          "composer",
		Name:        "message",
		Value:       c.Draft,
		Rows:        2,
		Placeholder: placeholder,
		// While a reply generates, the draft stays editable rather than
		// disabled, so Stop posts it; only sending waits for the end.
		Disabled:   c.Disabled && c.StopPath == "",
		Class:      "max-h-[260px] min-h-14 resize-none border-0 bg-transparent px-[18px] pt-3.5 pb-1 text-[16px] leading-[26px] shadow-none [field-sizing:content] focus-visible:ring-0 disabled:cursor-not-allowed disabled:bg-transparent disabled:opacity-100 dark:bg-transparent dark:disabled:bg-transparent",
		Attributes: attributes,
	}
}

// elidesOf reports whether French elides "de" before name ("d'Orange"): the
// catalogs then pick the elided form of a message that ends with the name.
func elidesOf(name string) bool {
	first, _ := utf8.DecodeRuneInString(name)
	return strings.ContainsRune("AEIOUYÀÂÄÉÈÊËÎÏÔÖÙÛÜaeiouyàâäéèêëîïôöùûü", first)
}
