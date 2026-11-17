// Package domain defines the chat vocabulary, message invariants and gateway
// failure kinds.
package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// ErrGatewayUnavailable covers network failures, timeouts, server errors
	// and malformed gateway responses.
	ErrGatewayUnavailable = errors.New("chat gateway unavailable")
	// ErrGatewayRejected means the gateway refused the credentials: the
	// application's token, or the member's ID token, missing or expired.
	ErrGatewayRejected = errors.New("chat gateway rejected the request")
	// ErrGatewayRateLimited means a quota or rate limit stopped the request.
	ErrGatewayRateLimited = errors.New("chat gateway quota or rate limit reached")
	// ErrModelUnavailable means the gateway no longer serves the model.
	ErrModelUnavailable = errors.New("chat model unavailable")
	// ErrContextTooLong means the conversation exceeds what the model or the
	// gateway accepts in one request.
	ErrContextTooLong = errors.New("chat conversation exceeds the model context")
	ErrNoModels       = errors.New("chat gateway offers no chat model")
	ErrUnknownModel   = errors.New("chat model is not offered by the gateway")
	// ErrNotFound hides conversations that do not exist and those owned by
	// someone else alike.
	ErrNotFound = errors.New("chat conversation not found")
	// ErrReplyInProgress refuses a new message while a reply is pending.
	ErrReplyInProgress = errors.New("a reply is still being generated")
	// ErrTooManyReplies refuses one more reply for a member who already has
	// as many generating as a member may at once.
	ErrTooManyReplies = errors.New("too many replies generating at once")
	// ErrTooManyFollows refuses to follow one more reply for a member who
	// already follows as many as a member may at once.
	ErrTooManyFollows = errors.New("too many replies followed at once")
	// ErrNotLatestReply refuses to regenerate a reply that is not the last
	// message of its conversation.
	ErrNotLatestReply = errors.New("only the latest reply can be regenerated")
	// ErrReviewPending refuses a new message while one is held for review.
	ErrReviewPending = errors.New("a message is held for review")
	// ErrNoReview refuses to send or withdraw a message that is no longer
	// held for review.
	ErrNoReview = errors.New("the message is not held for review")
)

// MaxReplyBytes bounds a stored assistant reply.
const MaxReplyBytes = 1 << 20

// MaxModelIDBytes bounds the model identifier stored with a conversation.
const MaxModelIDBytes = 200

const maxTitleRunes = 80

type ValidationError struct{ Field, Message string }

func (e *ValidationError) Error() string { return fmt.Sprintf("%s: %s", e.Field, e.Message) }

// Model is a chat model exposed by the gateway. ID is the value sent back to
// the gateway; Name and Description are for display.
type Model struct {
	ID          string
	Name        string
	Description string
	// Capabilities is nil when the gateway does not declare them.
	Capabilities *ModelCapabilities
	// ContextLength is in tokens, 0 when unknown.
	ContextLength int
	// Price is nil when the gateway does not communicate it.
	Price *ModelPrice
	// Alias marks another name of a model listed earlier: it is served, but
	// not offered again for a new conversation.
	Alias bool
}

// ModelCapabilities are the capabilities the gateway declares for a model.
type ModelCapabilities struct {
	Vision, Tools, Reasoning bool
}

// ModelPrice is in units of Currency per 1,000 tokens.
type ModelPrice struct {
	Prompt, Completion float64
	Currency           string
}

// ModelChoice is the model list of a new conversation with its preselection.
// Profiles holds what the gateway applies to each model: nil when the
// gateway's configuration is not read at all, and without the models whose
// profile could not be read.
type ModelChoice struct {
	Models   []Model
	Selected string
	Profiles map[string]ModelProfile
}

// Owner scopes every conversation to one member of one organization.
type Owner struct {
	TenantID       string
	OrganizationID string
	UserID         string
}

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	// RoleSystem carries the rules of one request to the gateway; it is
	// never stored.
	RoleSystem Role = "system"
)

type MessageStatus string

const (
	// StatusReview marks a member message held until the member reviews the
	// preview of its pseudonymization: sent, it becomes complete; withdrawn,
	// it is deleted and given back as a draft.
	StatusReview MessageStatus = "review"
	// StatusPending marks an assistant turn stored before the gateway is
	// called; one generation claims it and finishes it.
	StatusPending  MessageStatus = "pending"
	StatusComplete MessageStatus = "complete"
	// StatusFailed marks an assistant turn the gateway could not finish. It
	// keeps any partial content and is never sent back to the gateway.
	StatusFailed MessageStatus = "failed"
	// StatusStopped marks an assistant turn interrupted before its end; its
	// partial content stays part of the history.
	StatusStopped MessageStatus = "stopped"
)

type Failure string

const (
	FailureNone             Failure = ""
	FailureUnavailable      Failure = "unavailable"
	FailureRejected         Failure = "rejected"
	FailureRateLimited      Failure = "rate_limited"
	FailureModelUnavailable Failure = "model_unavailable"
	FailureContextTooLong   Failure = "context_too_long"
	// FailureRAGUnavailable and FailureCollectionUnreadable fail the reply of
	// a conversation linked to a RAG collection before the gateway is asked:
	// RAG could not answer, or the member may no longer read the collection.
	FailureRAGUnavailable       Failure = "rag_unavailable"
	FailureCollectionUnreadable Failure = "collection_unreadable"
)

// Conversation holds the choice of its latest member message, which the
// next one starts from: its Model, and the RAG Collection it is addressed
// to, as RAG named it then, nil for none.
type Conversation struct {
	ID         string
	Title      string
	Model      string
	Collection *Collection
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// NewConversation is a conversation to start, with the choice of its first
// message.
type NewConversation struct {
	Title      string
	Model      string
	Collection *Collection
}

type Message struct {
	ID        int64
	Role      Role
	Content   string
	Status    MessageStatus
	Failure   Failure
	CreatedAt time.Time
	// Documents are attached to a member message, in their order.
	Documents []Document
	// Preview is the pseudonymized text of a held member message, empty when
	// it equals Content or once the message is sent. Replacements are the
	// values the preview detected in the message and its documents; they
	// stay once it is sent.
	Preview      string
	Replacements []Replacement
	// Citations are the references of the passages a reply cites, in their
	// number order.
	Citations []Citation
	// ServedModel is the model the gateway reported serving a reply, empty
	// when it reported none.
	ServedModel string
	// Model and Collection are the choice of a member message: the model
	// and the RAG collection it is addressed to, nil for none, which its
	// reply is generated with. A reply carries neither (ChoiceOf).
	Model      string
	Collection *Collection
}

// MemberMessage is a member message ready to store, addressed to Model and
// Collection, nil for none. A Held message waits for the member to review
// its Preview and those of its Documents. Replacements cover the message and
// its Documents.
type MemberMessage struct {
	Content      string
	Preview      string
	Replacements []Replacement
	Documents    []Document
	Held         bool
	Model        string
	Collection   *Collection
}

// Draft is a held message given back to the member to edit, with the
// choice it was addressed to; ConversationDeleted reports that the message
// was the conversation's only one, so the conversation went with it.
// Documents names the documents it carried, which are not kept and must be
// attached again.
type Draft struct {
	Content    string
	Model      string
	Collection *Collection
	// ConversationDeleted tells that the withdrawn message was the
	// conversation's only one: the conversation went with it, and a new one
	// takes the draft with its Model and Collection.
	ConversationDeleted bool
	Documents           []string
}

// Reply is the final state of a pending assistant turn.
type Reply struct {
	Status  MessageStatus
	Failure Failure
	Content string
	// Citations are the references of the passages a complete reply cites.
	Citations []Citation
	// ServedModel is the model the gateway reported serving the reply.
	ServedModel string
}

// Turn is one message of the history sent to the gateway.
type Turn struct {
	Role    Role
	Content string
}

// NormalizeMessage trims surrounding whitespace and enforces a non-empty,
// valid UTF-8 message of at most maxBytes bytes. NUL is refused: the store
// cannot keep it.
func NormalizeMessage(content string, maxBytes int) (string, error) {
	content = strings.TrimSpace(content)
	switch {
	case !utf8.ValidString(content) || strings.ContainsRune(content, 0):
		return "", &ValidationError{Field: "message", Message: "must be valid text"}
	case content == "":
		return "", &ValidationError{Field: "message", Message: "must not be empty"}
	case len(content) > maxBytes:
		return "", &ValidationError{Field: "message", Message: fmt.Sprintf("must be at most %d bytes", maxBytes)}
	}
	return content, nil
}

// NormalizeTitle collapses the whitespace of a title the member chose and
// enforces a non-empty, valid UTF-8 title of at most 80 characters.
func NormalizeTitle(title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	switch {
	case !utf8.ValidString(title) || strings.ContainsRune(title, 0):
		return "", &ValidationError{Field: "title", Message: "must be valid text"}
	case title == "":
		return "", &ValidationError{Field: "title", Message: "must not be empty"}
	case utf8.RuneCountInString(title) > maxTitleRunes:
		return "", &ValidationError{Field: "title", Message: fmt.Sprintf("must be at most %d characters", maxTitleRunes)}
	}
	return title, nil
}

// TitleFrom derives a single-line conversation title of at most 80
// characters from its first message.
func TitleFrom(content string) string {
	title := strings.Join(strings.Fields(content), " ")
	if utf8.RuneCountInString(title) <= maxTitleRunes {
		return title
	}
	runes := []rune(title)
	return strings.TrimSpace(string(runes[:maxTitleRunes-3])) + "..."
}

// History returns the turns sent to the gateway: complete messages and the
// non-empty part of stopped replies. Held messages, pending and failed
// replies are left out. A member message is followed by its documents,
// numbered from 1. The gateway receives the texts as typed and read, never a
// preview: pseudonymizing them is its job.
func History(messages []Message) []Turn {
	turns := make([]Turn, 0, len(messages))
	for _, message := range messages {
		if message.Status == StatusComplete || (message.Status == StatusStopped && message.Content != "") {
			content := message.Content
			for i, document := range message.Documents {
				content += "\n\n" + documentBlock(i+1, document)
			}
			turns = append(turns, Turn{Role: message.Role, Content: content})
		}
	}
	return turns
}

// ChoiceOf returns the model and the RAG collection of the message id
// among messages: a member message's own, and for a reply those of the
// member message it answers. It returns none when id is not there.
func ChoiceOf(messages []Message, id int64) (string, *Collection) {
	i := slices.IndexFunc(messages, func(message Message) bool { return message.ID == id })
	for ; i >= 0; i-- {
		if messages[i].Role == RoleUser {
			return messages[i].Model, messages[i].Collection
		}
	}
	return "", nil
}

// FailureFor classifies why the gateway could not finish a reply.
func FailureFor(err error) Failure {
	switch {
	case errors.Is(err, ErrGatewayRejected):
		return FailureRejected
	case errors.Is(err, ErrGatewayRateLimited):
		return FailureRateLimited
	case errors.Is(err, ErrModelUnavailable):
		return FailureModelUnavailable
	case errors.Is(err, ErrContextTooLong):
		return FailureContextTooLong
	default:
		return FailureUnavailable
	}
}

// IsGatewayFailure reports whether err comes from the gateway rather than
// from the chat itself.
func IsGatewayFailure(err error) bool {
	return errors.Is(err, ErrGatewayUnavailable) || errors.Is(err, ErrGatewayRejected) ||
		errors.Is(err, ErrGatewayRateLimited) || errors.Is(err, ErrModelUnavailable) || errors.Is(err, ErrContextTooLong) || errors.Is(err, ErrNoModels) ||
		errors.Is(err, ErrGatewayNotConfigured)
}
