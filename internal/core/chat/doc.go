// Package chat owns the LLM chat product. Models and completions come from an
// external gateway reached through consumer-owned driven ports; the core never
// sees transport details or gateway credentials. Gateway failures surface as
// domain.ErrGatewayUnavailable, ErrGatewayRejected, ErrGatewayRateLimited or
// ErrModelUnavailable, so callers can explain them without parsing transport
// errors.
//
// A new conversation offers the gateway's chat models and preselects the
// configured default when the gateway lists it, otherwise the first model.
// Starting one requires a model the gateway currently lists, under any of its
// names; a model listed again under another name is an Alias, served but
// offered only once.
//
// Conversations are private to one member of one organization (Owner). The
// gateway is stateless: every turn sends the full history of complete messages
// and non-empty stopped replies. A member message is stored with a pending
// reply before the gateway is called, so a gateway failure never loses it, and
// a conversation holds at most one pending reply.
//
// GenerateReply claims the pending reply for a lease longer than its timeout,
// streams it and stores its final state: complete, failed (with its kind and
// partial text) or stopped (with its partial text). Cancelling the caller,
// failing to deliver a fragment or reaching MaxReplyBytes ends it as stopped;
// the final state is stored
// on a detached context. A caller that loses the claim waits briefly for the
// winner. A reply whose generation vanished, for instance in a crash, can be
// claimed again once its lease expires. Failed replies record why: the gateway
// was unavailable, rejected the credentials, reached a quota or rate limit, no
// longer serves the model, or refused a conversation longer than the model
// reads. The history is sent whole, never truncated behind the member's back:
// a conversation too long for its model asks for a new one.
//
// Message content is personal data: the core never logs it, and logs carry
// conversation identifiers, model names and gateway errors only.
package chat
