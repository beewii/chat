// Package driven declares the gateway and persistence dependencies required by
// chat use cases.
package driven

import (
	"context"
	"time"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// ModelCatalog lists the chat models the gateway the access reaches serves.
type ModelCatalog interface {
	ListModels(context.Context, domain.GatewayAccess) ([]domain.Model, error)
}

// Completer streams the next assistant turn of a history. It calls onDelta
// for each text fragment in order and stops with onDelta's error. served is
// the model the gateway reports serving the request, such as the provider
// identifier a virtual model routed it to, empty when it reports none; it is
// returned with an error too.
type Completer interface {
	Stream(ctx context.Context, access domain.GatewayAccess, model string, turns []domain.Turn, onDelta func(string) error) (served string, err error)
}

// QuotaReader reads the budget of the member the access authenticates inside
// organizationID. It fails with domain.ErrQuotaUnavailable when the gateway
// does not report it.
type QuotaReader interface {
	Quota(ctx context.Context, access domain.GatewayAccess, organizationID string) (domain.Quota, error)
}

// ModelProfiles reads what the gateway applies to the requests of a model for
// owner: the organization models of the owner's tenant, and the owner's own
// personal models, which no other member sees. It fails with
// domain.ErrProfileUnavailable when the gateway's configuration cannot be
// read.
type ModelProfiles interface {
	ModelProfile(ctx context.Context, owner domain.Owner, model string) (domain.ModelProfile, error)
}

// GatewayDirectory reads the binding the control plane wrote for a tenant to
// reach the service serviceID. It fails with domain.ErrGatewayNotConfigured
// when the tenant has no binding to that service, and reports a suspended one
// as inactive.
type GatewayDirectory interface {
	Binding(ctx context.Context, tenantID, serviceID string) (domain.TenantGateway, error)
}

// RAG reads what the member may retrieve from RAG, reached through access,
// the tenant's RAG binding with the member's token. ListCollections lists the
// collections of the organization the member may read; Retrieve returns the
// passages of one of them, best first. Both fail with domain.ErrGatewayRejected
// when RAG refuses the token or the member, and with domain.ErrRAGUnavailable
// when it cannot answer; Retrieve fails with domain.ErrUnknownCollection for a
// collection the member may not read, and with domain.ErrRetrievalRefused for
// a query RAG refuses.
type RAG interface {
	ListCollections(ctx context.Context, access domain.GatewayAccess, organizationID string) ([]domain.Collection, error)
	Retrieve(ctx context.Context, access domain.GatewayAccess, retrieval domain.Retrieval) ([]domain.Passage, error)
}

// GatewayCredentials turns the member's session token into the token the
// gateway accepts for audience. It fails with domain.ErrGatewayRejected when
// the session token cannot serve that audience, which a new sign-in fixes.
type GatewayCredentials interface {
	Token(ctx context.Context, sessionToken, audience string) (string, error)
}

// Pseudonymizer previews the pseudonymization the gateway applies to a text.
// steps are the pseudonymizer steps of the model's profile, in the order they
// run; sample is the text the gateway detects the language on
// (domain.DetectionSample); session is the state an earlier call for the same
// message returned, nil for the first, and the result carries the next one.
// Check tells whether the gateway can use the configuration of a step: it
// passes a request through as typed when it cannot.
type Pseudonymizer interface {
	Pseudonymize(ctx context.Context, steps []domain.PluginStep, sample string, session []byte, text string) (domain.Pseudonymized, error)
	Check(config []byte) error
}

// TextExtractor reads the text of an attached document and tells its
// format. It fails with domain.ErrUnsupportedDocument for a format it does
// not read, domain.ErrUnreadableDocument for one it cannot and
// domain.ErrScannedDocument for a scan without text; any other error is an
// infrastructure failure. Empty text is no error.
type TextExtractor interface {
	ExtractText(ctx context.Context, upload domain.Upload) (domain.DocumentFormat, string, error)
}

// ConversationStore persists conversations. Every operation is scoped to the
// owner and returns domain.ErrNotFound for another owner's conversation.
type ConversationStore interface {
	// CreateConversation stores the conversation, its first message with its
	// documents, addressed to the conversation's model and collection, and a
	// pending reply, which it returns. A held message is stored with its
	// previews and returned alone.
	CreateConversation(ctx context.Context, owner domain.Owner, conversation domain.NewConversation, first domain.MemberMessage) (domain.Conversation, domain.Message, error)
	// SubmitMessage stores a member message with its documents and a pending
	// reply, which it returns; a held message is stored and returned alone.
	// The message's model and collection become the conversation's. It fails
	// with domain.ErrReplyInProgress while a reply is pending and
	// domain.ErrReviewPending while a message is held.
	SubmitMessage(ctx context.Context, owner domain.Owner, conversationID string, message domain.MemberMessage) (domain.Message, error)
	// ConfirmMessage sends a held message: it drops its previews, stores a
	// pending reply and returns it. It fails with domain.ErrNoReview when the
	// message is no longer held.
	ConfirmMessage(ctx context.Context, owner domain.Owner, conversationID string, messageID int64) (domain.Message, error)
	// WithdrawMessage deletes a held message with its documents, and its
	// conversation when it was the only message, and returns it as a draft
	// naming the documents, with its model and collection. A conversation
	// that remains takes back the choice of its latest member message. It
	// fails with domain.ErrNoReview when the message is no longer held.
	WithdrawMessage(ctx context.Context, owner domain.Owner, conversationID string, messageID int64) (domain.Draft, error)
	// ClaimReply claims a pending reply unclaimed for at least lease and
	// returns the conversation with all its messages, and the claim token
	// that finishes the reply. token is empty when the reply is finished or
	// claimed by another generation.
	ClaimReply(ctx context.Context, owner domain.Owner, conversationID string, replyID int64, lease time.Duration) (conversation domain.Conversation, messages []domain.Message, token string, err error)
	// FinishReply sets the final state of a pending reply still held by token,
	// with the references of the passages it cites, never their text, and
	// returns it. A reply that is no longer pending, or that another
	// generation claimed since, is returned unchanged.
	FinishReply(ctx context.Context, owner domain.Owner, conversationID string, replyID int64, token string, reply domain.Reply) (domain.Message, error)
	// RegenerateReply replaces the conversation's last message, a finished
	// reply, with a new pending reply, which it returns. The new reply has
	// its own ID, so nothing still holding the old one can finish it. It
	// fails with domain.ErrNotLatestReply or domain.ErrReplyInProgress.
	RegenerateReply(ctx context.Context, owner domain.Owner, conversationID string, replyID int64) (domain.Message, error)
	Conversation(ctx context.Context, owner domain.Owner, conversationID string) (domain.Conversation, []domain.Message, error)
	// ListConversations returns the most recently active conversations
	// first.
	ListConversations(ctx context.Context, owner domain.Owner, limit int) ([]domain.Conversation, error)
	// SearchConversations returns the conversations whose title contains
	// query, ignoring case, the most recently active first.
	SearchConversations(ctx context.Context, owner domain.Owner, query string, limit int) ([]domain.Conversation, error)
	// RenameConversation sets the title of a conversation without changing
	// its activity, so it keeps its place in the list.
	RenameConversation(ctx context.Context, owner domain.Owner, conversationID, title string) error
	// DeleteConversation deletes a conversation and its messages.
	DeleteConversation(ctx context.Context, owner domain.Owner, conversationID string) error
}
