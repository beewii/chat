// Package xoloprovisioning reads, from the Xolo provisioning API, what the
// gateway applies to the requests of a chat model: the plugin steps of the
// middlewares wrapping it and of its virtual model pipeline, with their
// configuration (domain.ModelProfile). It never reads a prompt or a reply.
//
// The API is served over mutual TLS 1.3 on a listener of its own; the
// composition root supplies the HTTP client holding the client certificate,
// which refuses redirects and ambient proxies. That certificate may write to
// the whole gateway instance, so the client only sends GET requests, each
// with a random X-Request-ID. Bodies are bounded, and errors keep the status
// and the error code of the API's envelope, never a body or a credential.
// Every failure is domain.ErrProfileUnavailable. The API's representations
// are complete: a page without its items, a representation without one of
// the keys the resolution reads, or a graph without its nodes or edges is
// malformed, so the read fails rather than take a missing value for an empty
// one, which could hide what the gateway applies.
//
// The API is that of the one Xolo instance serving the chat's requests: in
// delegated mode, every tenant's binding reaches it through the tenant's own
// host, which the configuration cannot check.
//
// A model ID is "<org>/<name>" or "<org>/<team>/<name>", as GET /models lists
// it. The tenant is the chat's own tenant ID in delegated mode, since the
// control plane provisions the chat and the gateway under the same IDs, or
// the configured tenant slug, looked up once for all the reads, when the
// chat reaches one gateway with its own token. The organization comes from
// the model ID's first segment (GET
// /v1/xolo/tenants/{tid}/organizations?slug=), then one snapshot reads its
// teams, team settings, middlewares and virtual models, every page of each,
// within fifteen seconds. Snapshots are kept per tenant and organization for
// the configured time to live, at most 1024 of them; a
// new organization is refused while 1024 others are being read. A
// read runs in a goroutine of its own, detached from the request that
// started it, and one at a time per organization: a caller waits for it only
// while it has no snapshot, and only as long as its own context allows, so a
// stalled API never holds a page past its deadline, and a read whose callers
// left still fills the cache. A stale snapshot serves at once while it is
// read again; a failed read keeps it, or its failure when there is none, and
// is retried after ten seconds at most.
//
// The resolution mirrors xolo/internal/adapter/proxy/plugin_hook_adapter.go,
// team_scope.go and xolo/internal/pipeline: the team is the model ID's
// second segment when it is the slug of a team of the organization; enabled
// middlewares with a pipeline that apply to all models or target the virtual
// model run first, by priority then name, the organization's (attached to no
// team) before the team's, and the middlewares of other teams never run;
// then the virtual model's pipeline runs, and the virtual model its model
// node names, at most four deep. In each pipeline, the steps are the plugin
// nodes the engine runs before the first model or model fallback node, in
// the engine's topological order; a plugin node without a configuration has
// the empty object. A model fallback ends the chain, in a middleware as in a
// virtual model: its candidates are real models, so neither the next
// middlewares nor any virtual model's pipeline run after it. In a middleware,
// any other model node wraps the requested model whatever its data, which is
// therefore not read: the reasons below for an inexact model node concern
// virtual models. A pipeline names no model qualified with a team, which the
// gateway refuses, and a model of another organization runs no pipeline. A
// middleware target of a kind other than llm or virtual never matches.
//
// The profile is not exact (Exact false) when the gateway may apply a step
// the snapshot cannot place: a middleware targeting LLM models wraps an LLM
// model of unknown ID (the API does not list them) and counts as applying, a
// model named at run time through a model_name port, a model node whose
// model cannot be read, several model nodes ready at once (the engine takes
// the first in its stored order, which the API does not give), a personal
// model, a cycle, a pipeline four virtual models deep or without a model
// node, or a plugin node naming no plugin. A snapshot no read confirmed for
// twice the time to live, because reads fail or nothing asked for it, still
// gives its steps, never an exact profile. Models
// outside an organization (unqualified or personal) get an empty, inexact
// profile without a read. The order of independent nodes follows the API's
// order, by ID, which the gateway's stored order may not.
package xoloprovisioning
