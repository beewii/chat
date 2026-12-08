# Vision

Beewii Chat is a self-hostable chat client for large language models. Members
of an organization hold private conversations with the models their tenant may
use, attach documents, and see what would be pseudonymized before they send.
Every model is reached through the Xolo gateway, which owns providers, models,
quotas, spend and pseudonymization.

The chat is free software under the AGPL-3.0 and carries no fixed brand: each
deployment names and styles it, so it can ship as Beewii Chat, under a partner
brand, or under a customer's own.

This page states the intent that every change must respect.

## On the data path, with Xolo and RAG

Prompts, replies and document text go from the member's browser to the chat,
from the chat to Xolo, and back. When the member addresses a message to a RAG
collection, each generation of its reply starts with one more step: the chat
sends that message, as typed, to RAG as the retrieval query, with the
member's own token, and adds the passages RAG returns to the request it sends
to Xolo, for that request only. The chat keeps the references of the passages a reply
cites, never their text. Nothing else is on that path: RAG never receives the
history, the replies or the documents, and passages reach the model only
through Xolo. The chat calls Xolo's OpenAI-compatible API and RAG directly and
stores the conversation in its own database, under row-level security.

One more recipient is opt-in: a tenant owner may list HTTPS origins whose
images replies show. The member's browser then loads each image a reply
points to on those origins, with no referrer. Its URL is written by the
model, so the origin may learn from it part of the conversation, besides the
member's address; the console says so where the owner lists them. No origin
is allowed by default, and images from any other origin are never shown: a
notice naming their host takes their place, so a member can report it.

Out of that path, the chat may read from Xolo's provisioning API what the
gateway applies to each model, such as its pseudonymization rules, so that it
shows them and previews them faithfully, and from RAG the collections the
member may read; those reads carry no conversation content.

The Beewii console is out of band. In `managed` mode it provisions tenants,
domains, organizations, members, memberships, teams and each tenant's gateway
through App Covenant over mTLS. It never sees a conversation. When the console
is down, nothing new is provisioned, but members keep chatting with the state
already provisioned. In `standalone` mode the chat administers its own tenancy
and reaches one Xolo with a static token.

## What the chat does

- Conversations: a member picks a model the gateway lists, with its
  capabilities, context and price, and converses, and may pick another before
  any message; the chat says that the model picked receives the whole
  conversation. Replies stream in, can be stopped and regenerated, and render
  as sanitized Markdown, each named after its model, with the images of the
  origins the tenant owner allows.
- History: conversations are grouped by recency, searched by title, renamed,
  deleted with a short undo, and exported as Markdown.
- Collections: a member may address each message to one RAG collection they
  can read. Its reply is then written from the passages RAG returns, cites
  them as `[n]`, and lists the cited sources under it.
- Documents: a message carries up to five TXT, MD, CSV, DOCX, ODT or PDF
  files. Their text is extracted and kept, bounded; the files themselves are
  never stored.
- Model profiles: the chat reads what the gateway applies to the selected
  model, the plugins of its middlewares and of its pipeline with their
  configuration, and tells the member whether the gateway is configured to
  pseudonymize their messages. Features that depend on a gateway plugin build
  on these profiles.
- Pseudonymization preview: before sending, the chat shows which values Xolo
  would replace, with the rules the gateway applies to the model, side by
  side, and holds the message until the member confirms, edits or withdraws
  it.
- Usage: with delegated gateway access, a member sees their own budget as Xolo
  reports it.
- Tenant administration: tenant owners manage accounts, organizations and
  members in the tenant console when the chat is standalone; in managed mode
  the families the console owns are read-only here. In every mode they list
  the origins replies may show images from.

## Invariants

- Xolo is the only model provider. Gateway failures are classified
  (unavailable, rejected credentials, quota or rate limit, model withdrawn)
  and explained to the member, never parsed from transport text.
- The chat sends texts as typed and read. Xolo pseudonymizes them; the chat
  only previews that pseudonymization and never sends pseudonymized text.
  The retrieval query reaches RAG as typed; passages reach the model through
  Xolo, which pseudonymizes them with the rest of the request. Xolo applies
  the rules of the model a request goes to, so a member who picks another
  model is told that the whole conversation goes to it.
- A page loads images only from its own origin and from the origins its
  tenant owner lists, each a bare HTTPS origin on a public DNS name; its
  Content Security Policy allows exactly those.
- RAG receives only the retrieval query of a message addressed to a
  collection. Passages serve one request to Xolo and are never stored, logged
  or exported; the chat keeps only the references of the passages a reply
  cites.
- Conversations are private to one member of one organization. The tenant
  console never reads them.
- Conversation data has a bounded, configurable retention, an export, and is
  deleted with its member or organization. Logs never carry prompts, replies,
  document text, file names, retrieval queries or passages.
- The brand comes from runtime configuration. Templates, styles and core
  packages never name a brand.
- Core packages depend on the standard library only. Xolo, document formats,
  the pseudonymization engine and branding live in adapters.

## Non-goals

- No other model provider, no direct provider keys, no provider routing: that
  is Xolo's job.
- No file storage, no retrieval index, no shared knowledge base: collections
  and their index live in RAG, which the chat only queries.
- No billing or spend administration; the member's budget is read-only.
- No identity provider management and no bundled identity provider.
- No demo data, seed scripts or simulated features. A feature the backend
  cannot serve yet is absent from the UI, not shown as unavailable.
- No per-tenant branding: the brand is set per deployment.
