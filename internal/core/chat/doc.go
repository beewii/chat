// Package chat owns the LLM chat product. Models and completions come from an
// external gateway reached through consumer-owned driven ports; the core never
// sees transport details or the application's gateway credentials. Gateway
// failures surface as domain.ErrGatewayUnavailable, ErrGatewayRejected,
// ErrGatewayRateLimited or ErrModelUnavailable, so callers can explain them
// without parsing transport errors.
//
// Without Options.Gateways, every call reaches the gateway configured for the
// whole application (a zero domain.GatewayAccess). With it, delegated mode,
// each call of a member reaches the endpoint of the service binding the
// control plane wrote for their tenant to Options.GatewayService, read by
// tenant and service ID (GatewayDirectory), with the token
// Options.Credentials derives from the member's session for the binding's
// audience, an opaque credential the core only relays and never logs. A
// binding is a link, never a credential, and each service of a tenant
// resolves on its own: a tenant without a binding to the service fails with
// domain.ErrGatewayNotConfigured, one whose binding is suspended, which
// revokes the link, with domain.ErrServiceSuspended, which matches
// ErrGatewayNotConfigured, and a session without a token for that audience
// with domain.ErrGatewayRejected, all before the gateway is called. A reply
// generates with the token of the request that started it, and keeps the
// model the gateway reports serving it (Reply.ServedModel), such as the
// provider identifier a virtual model routed it to. Quota reads the
// member's own budget in the organization, and fails with
// domain.ErrQuotaUnavailable outside delegated mode, where the gateway would
// report the application's owner instead. NormalizeServiceBinding validates
// the bindings the control plane writes, without changing them: an
// application ID, an absolute endpoint without credentials, query or
// fragment, https when required, an audience of 1 to 255 bytes without
// control characters, and an active or suspended status. A tenant may hold
// several bindings, one per provider.
//
// A new conversation offers the gateway's chat models and preselects the
// configured default when the gateway lists it, otherwise the first model.
// Starting one requires a model the gateway currently lists, under any of its
// names; a model listed again under another name is an Alias, served but
// offered only once.
//
// Each member message is addressed to a model and to at most one RAG
// collection, its choice (Message.Model and Message.Collection), which its
// reply, the reply's regenerations and its resumption are generated with
// (domain.ChoiceOf). The conversation holds the choice of its latest member
// message, which the next one starts from. SendMessage checks a choice only
// where it differs from the conversation's, as a start checks its own: a
// model the gateway lists now, otherwise domain.ErrUnknownModel, and a
// collection the member may read now; an empty model keeps the
// conversation's choice. A model the member switches to receives the whole
// conversation, documents included, and the gateway pseudonymizes it under
// that model's rules.
//
// With Options.RAG and Options.RAGService, in delegated mode, a member may
// address a message to one RAG collection they can read (domain.Collection),
// kept with the message as RAG named it then. Collections reads them through
// the tenant's binding to RAGService, with the token Credentials derives for
// that binding's audience, within collectionBudget: it offers none, without
// an error, when RAG is not configured or the tenant has no active RAG
// binding, and fails when RAG refuses the token or cannot answer
// (domain.ErrRAGUnavailable), which only hides the choice. A start, or a
// message, with a collection other than the conversation's reads them again
// and refuses one the member may not read now with
// domain.ErrUnknownCollection, and any failure to read them with
// domain.ErrRAGUnavailable; a message without one never calls RAG.
//
// Every generation of a reply to a message addressed to a collection, to the
// first message or a follow-up, a regeneration or a resumption, retrieves
// again: that message as typed, without its documents and cut to RAG's
// bound, is the query of at
// most domain.RetrievalLimit passages (domain.Passage), read with the
// member's token for the RAG binding. The request to the gateway is then
// domain.AugmentedTurns: a system turn with the citation rules (rely on the
// sources only, cite them as [n], say so when they do not hold the answer,
// answer in the language of the question), the history, and the numbered
// passages after the last user turn, for this request only. Neither the
// system turn nor the passages are stored or logged. A query RAG refuses
// gives no passage, and the model gets the rules alone. When RAG cannot
// answer, the binding is gone or the member may no longer read the
// collection, the reply fails with domain.FailureRAGUnavailable or
// domain.FailureCollectionUnreadable and the gateway is not asked. A complete
// or stopped reply keeps the references of the passages it cites
// (domain.Citations): each valid [n] once, in number order, with the
// document name and path, source and collection names, never the text; an
// out-of-range number is ignored.
//
// With Options.Profiles, the model choice also carries the profile of each
// listed model it can read for its owner (domain.ModelProfile): the plugin
// steps the gateway runs on the model's requests, in order, each with its
// origin (a middleware, a virtual model or the owner's personal model) and
// its configuration, an opaque JSON object without the plugin's secrets, and
// whether the configuration read resolved every rule (Exact). A personal
// model's profile is read for its owner alone. Consumers pick
// the steps of the plugin they understand (StepsOf), such as
// PluginPseudonymizer, and interpret its configuration in their own adapter.
// A profile that cannot be read (domain.ErrProfileUnavailable), or not within
// three seconds for the whole list, is left out and logged without content;
// it never fails or holds up the model list. Models lists the models alone,
// for the pages that only name one.
//
// Conversations are private to one member of one organization (Owner). The
// gateway is stateless: every turn sends the full history of complete messages
// and non-empty stopped replies. A member message is stored with a pending
// reply before the gateway is called, so a gateway failure never loses it, and
// a conversation holds at most one pending reply.
//
// Sending a message, starting a conversation or regenerating the latest
// reply starts the reply's generation in the background, on a context that
// outlives the request: a member who leaves still finds the reply. The
// generation claims the pending reply for a lease longer than its timeout,
// streams it and stores its final state, fenced by the claim's token:
// complete, failed (with its kind and partial text) or stopped (with its
// partial text). Stop, Close at shutdown or reaching MaxReplyBytes ends it as
// stopped; the final state is stored on a detached context, which Stop
// awaits, and Close awaits until its own context ends, then cancels. A member generates at most
// MaxConcurrentReplies replies at once in one instance: each one reserves its
// place before anything is stored, and beyond them a new message,
// conversation, regeneration or resumption is refused with
// domain.ErrTooManyReplies. FollowReply
// delivers the text generated so far, then each fragment, to the followers of
// the same member, and the final state; leaving detaches the follower only. A
// member follows at most 16 replies at once (domain.ErrTooManyFollows). A
// reply generated by another instance is awaited without its fragments; a
// wait that Stop or Close ends returns domain.ErrReplyInProgress, since the
// reply is still pending. A reply whose generation vanished, for instance in a crash,
// is claimed again once its lease expires. Stop reaches the replies this
// process generates, including one it claims just before Stop does, and
// claims and stops pending ones no generation holds, unclaimed or left by an
// instance that vanished; a Stop that lands while the reply is being claimed
// stops it before it reaches the gateway. Regenerate
// replaces the latest finished reply with a new one, with its own ID. Failed replies record why: the gateway
// was unavailable, rejected the credentials, reached a quota or rate limit, no
// longer serves the model, or refused a conversation longer than the model
// reads. The history is sent whole, never truncated behind the member's back:
// a conversation too long for its model asks for a new one.
//
// A member renames a conversation with a title of 1 to 80 characters,
// whitespace collapsed, which keeps its place in the list; searches titles,
// ignoring case, where a blank query or one longer than any title finds
// nothing without asking the store; and deletes a conversation, which then
// stops the replies this process generates for it; a failed deletion leaves
// them running.
//
// A member message carries up to MaxDocuments documents. The TextExtractor
// reads each one before anything is stored, so a refused document stores
// nothing, and the refusal (domain.DocumentError) names it: unsupported,
// unreadable, a scan without text, empty, or with more than
// MaxDocumentTextBytes of text, which is refused rather than truncated. The text read is stored with the message,
// and the gateway receives it after the message as numbered blocks with
// their format, never their file names.
//
// With Options.Pseudonymizer and Options.Profiles, a message is previewed
// before it is stored: the pseudonymizer steps of its model's profile whose
// configuration the gateway can use (Pseudonymizer.Check) run on its text,
// then on each document, on one session, with the member turns of the
// conversation as the gateway's language sample (domain.DetectionSample). A
// message whose preview replaces a value is stored held (StatusReview) with
// its previews and replacements, and nothing generates until ConfirmMessage
// sends it as typed, to the model it was previewed for; WithdrawMessage
// gives it back as a draft with its model and collection, deleting the
// conversation it leaves empty. A conversation holds one message in flight,
// held or awaiting its reply (domain.ErrReviewPending), which is refused
// before any preview runs. A preview takes one of the member's
// MaxConcurrentReplies places, as the reply would, and a held message gives
// it back, so a member never runs more previews at once than replies. No usable step,
// nothing replaced, an unreadable profile, read within three seconds, or a
// failing preview sends the message at once; only the error is logged. The
// gateway always receives the texts as typed: it pseudonymizes them itself.
// A profile whose pseudonymizer configuration the gateway cannot use is not
// exact.
//
// Message content is personal data: the core never logs it, and logs carry
// conversation identifiers, model names and gateway errors only.
package chat
