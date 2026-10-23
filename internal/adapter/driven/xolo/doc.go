// Package xolo is the driven adapter for the Xolo LLM gateway and its
// OpenAI-compatible API: GET /models, POST /chat/completions and GET /quota.
//
// Completions are always streamed: Stream reads server-sent events until
// [DONE] and treats a stream that ends earlier as a gateway failure. Like the
// OpenAI API, Xolo sends each event as one data line holding one JSON chunk;
// a data field split over several lines is read as malformed. Stream also
// returns what the chunks report of the reply: the model that answered (the
// provider's name, which Xolo resolves before a fallback), and the prompt and
// completion tokens of the final chunk when the provider publishes them. An
// implausible count or model name is ignored.
//
// A call with a zero domain.GatewayAccess sends the configured bearer token
// to the configured base URL. A tenant access instead calls its BaseURL, the
// endpoint of the tenant's service binding, with the member's delegated token.
// Tokens must never be logged or included in errors. The composition root
// supplies the HTTP client: it refuses redirects and bounds the wait for
// response headers. A model list or quota request is also bounded as a
// whole, body included, at most ten seconds, well under the public server's write
// deadline, so a stalled gateway cannot hold the pages that list models.
// Response bodies are read through explicit size limits.
// Transport failures, timeouts, server errors and malformed bodies map to
// domain.ErrGatewayUnavailable; 401 and 403 map to domain.ErrGatewayRejected,
// 429 to domain.ErrGatewayRateLimited, a 404 on completions to
// domain.ErrModelUnavailable, a 404 on the quota to
// domain.ErrQuotaUnavailable, and a 413 or the OpenAI error code
// context_length_exceeded to domain.ErrContextTooLong. Errors keep the status and the error code or
// type of the gateway's error body when it is a well-formed identifier, never
// its message, which may quote the request: errors are logged, and message
// content never enters them.
//
// The model list keeps only chat models: entries whose output modalities
// include embeddings are dropped, and so are identifiers longer than a
// conversation stores. Xolo repeats a model under each name that grants it
// (organization-wide, then per team). Every name stays listed, since a
// conversation may have started under any of them, and the entries after the
// first per organization and model name are marked as aliases. It reads each model's description, context
// length, image input, tools and reasoning parameters and price, and Xolo's
// declarations: capabilities only when Xolo says they are declared, a price
// only with its currency and when both amounts are between zero and one
// million per 1,000 tokens.
//
// The quota is the member's own budget in one organization, per day, month
// and year: a source (personal, shared or none), an ISO 4217 currency and,
// per period, the amount spent, an optional budget and the reset time, in
// millionths of the currency. Any other source, a missing currency or a
// negative amount is a malformed body.
package xolo
