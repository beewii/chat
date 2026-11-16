// Package rag is the driven adapter for the retrieval REST API of RAG
// (beewii/rag#52): GET /organizations/{organization_id}/collections and
// POST /organizations/{organization_id}/retrieve, under the API base of the
// tenant's RAG binding endpoint, such as https://acme.rag.example/api/v1.
//
// Every call carries the member's delegated access token as a bearer token,
// at the endpoint of the access it is given; the adapter holds no credential
// of its own. Tokens, retrieval queries and passages never enter errors or
// logs. The composition root supplies the HTTP client, which refuses
// redirects and bounds the wait for response headers; each call is also
// bounded as a whole, body included, and response bodies are read through
// explicit size limits.
//
// RAG answers errors as application/problem+json with a stable code. A 401
// or 403 maps to domain.ErrGatewayRejected, a 404 with the code
// collection_not_found to domain.ErrUnknownCollection, a 400 with the code
// invalid_query to domain.ErrRetrievalRefused, and every other
// status, a transport failure, a timeout or a malformed body to
// domain.ErrRAGUnavailable. Errors keep the status and the code when it is a
// well-formed identifier, never the title or any other member. Collections
// whose identifier or name the chat could not store are left out of a list.
package rag
