// Package xolo is the driven adapter for the Xolo LLM gateway and its
// OpenAI-compatible API: GET /models and POST /chat/completions.
//
// Completions are always streamed: Stream reads server-sent events until
// [DONE] and treats a stream that ends earlier as a gateway failure. Like the
// OpenAI API, Xolo sends each event as one data line holding one JSON chunk;
// a data field split over several lines is read as malformed.
//
// Every request sends the configured bearer token to the configured base URL.
// Tokens must never be logged or included in errors. The composition root
// supplies the HTTP client: it refuses redirects and bounds the wait for
// response headers. A model list request is also bounded as a whole, body
// included, at most ten seconds, well under the public server's write
// deadline, so a stalled gateway cannot hold the pages that list models.
// Response bodies are read through explicit size limits.
// Transport failures, timeouts, server errors and malformed bodies map to
// domain.ErrGatewayUnavailable; 401 and 403 map to domain.ErrGatewayRejected,
// 429 to domain.ErrGatewayRateLimited, a 404 on completions to
// domain.ErrModelUnavailable, and a 413 or the OpenAI error code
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
package xolo
