# Security and GDPR checklist

This checklist helps design a feature. It does not make a future product
automatically compliant, and it replaces neither legal analysis nor security
and accessibility testing appropriate to the context.

Official sources checked on September 10, 2026:

- [EDPB - Guidelines 4/2019 on Article 25, data protection by design and by default](https://www.edpb.europa.eu/documents/guideline/guidelines-42019-on-article-25-data-protection-by-design-and-by-default_en);
- [CNIL - Guidance on respecting individual rights](https://www.cnil.fr/fr/respecter-les-droits-des-personnes);
- [CNIL - Guidance on data retention periods](https://www.cnil.fr/fr/passer-laction/les-durees-de-conservation-des-donnees).

The global-principal and access-email design was rechecked against those
official sources on September 10, 2026.

## Global identity and access-email decision

The global principal intentionally creates an inter-tenant correlation: the
same `(issuer, subject)` and normalized verified email connect a person to all
matching tenant accounts. This is necessary for one authentication and tenant
selection, but it is broader than isolated per-tenant identities. Before
production, the controller must record this purpose and legal basis, describe
the correlation in the privacy notice, include it in rights-request searches,
and confirm that tenant administrators never receive the cross-tenant view.

Explicit identity provisioning adds a second correlation authority: the mTLS
control plane may assert the exact `(issuer, subject)` for a tenant account.
It is trusted to associate the intended person with that account. Contact email
does not prove identity or merge global principals; a newly provisioned principal
has no verified email until its provider supplies one. One principal may have
only one account per tenant. Include this control-plane purpose, authorization
and correction procedure in the deployment's existing correlation decision.
Declared identities are visible through authorized provisioning reads, not in
public responses, audit publication, webhooks or logs. Ordinary audit keeps
the actor and account identifiers, without copying issuer/subject values.

Back-channel logout retains issuer/jti SHA-256 digests and token expiry only
in its replay table, without a subject, principal reference or raw token. Both
workers delete expired entries at startup and hourly. The principal retains
its latest logout timestamp to reject authentication already in flight; that
single value is overwritten by subsequent logout and deleted with the principal.
Include this security purpose and worker availability in the data inventory.
Logout tokens, provider subjects and raw jti values must not enter logs.

The `access_email_outbox` is transient personal data even though it contains
only `tenant_id` and `user_id`: those identifiers resolve to a recipient. The
email address and body are loaded only during delivery, never copied into the
outbox or logs, and the email carries no token. Delivery is retried at most
`CHAT_WORKER_MAX_ATTEMPTS` times. Sent and permanently failed rows are
deleted after `CHAT_ACCESS_EMAIL_RETENTION` (30 days by default).

Principals are retained while they are linked to a tenant account or hold the
platform role. Once neither condition remains, the worker deletes them after
`CHAT_ORPHAN_PRINCIPAL_RETENTION` (30 days by default), cascading identity,
session, and handoff data. Platform audit rows keep no email and make their
actor nullable when that deletion occurs. The managed webhook worker runs the
same `delete_orphan_principals` maintenance function at startup and hourly. The product owner must validate or
override both defaults against the actual purposes, disputes, statutory duties,
backup schedule, and privacy notice; the defaults are engineering choices, not
legal safe harbors.

This implements the minimization and lifecycle controls recommended by the
[EDPB Guidelines 4/2019 on Article 25](https://www.edpb.europa.eu/documents/guideline/guidelines-42019-on-article-25-data-protection-by-design-and-by-default_en).
The [CNIL retention guidance](https://www.cnil.fr/fr/passer-laction/les-durees-de-conservation-des-donnees)
requires the controller to select and document periods according to each
purpose rather than retaining personal data indefinitely.

The points below are engineering recommendations to evaluate against the actual
purposes, data, people, and jurisdictions.

## Plugin settings

Plugin configuration and secrets (`plugin_configs`, `plugin_secrets`) are not
part of the provisioning export or of any data subject request tooling. They
must never hold personal data: a plugin stores only its own technical
settings, such as a greeting text or an API token. A secret is write-only in
the plugin pages: they show whether one is stored, never its value, and leave
the input blank. Secrets are sealed with
`CHAT_PLUGINS_SECRET_KEY`; keep that key out of Git and images, and plan
for its loss, since rotation is not supported and a new key makes every
stored secret unreadable.

## Image origins

A tenant owner may let replies show images from listed HTTPS origins
(`image_origins`). Every listed origin becomes a recipient: the member's
browser loads the image without a click, so the origin receives the member's
IP address, user agent and reading time, and the URL, written by the model,
which a prompt injection in a document, a passage or a tool result can fill
with conversation content. Treat each origin as a processor of the
deployment's data inventory, list only origins that host no user-published
content and no open redirect, and keep the list empty unless the purpose
requires it. Each row holds the adding account's identifier, cleared when
that member is purged; the origins themselves are configuration, not
personal data, and are not part of the provisioning export. A refused image
leaves a notice naming its host as text: nothing is fetched, and the host
shows only when it is a plain DNS name, never an IP address.

## Provisioning export data

`provision export --output <new-file>` is an explicit operator export of account
email, optional display name, optional interface locale and declared
issuer/subject, plus resource keys and roles. It writes only to a new private file (0600), never personal data on
stdout. It excludes principal IDs, browser sessions, tokens and webhook secrets.
Include these files and any control-plane copies in the deployment's existing
data inventory and deletion procedure. Store them in an access-controlled
directory, transfer through an authenticated encrypted channel, and remove them
when reconciliation is complete. The checksum detects incomplete/corrupt output;
it is not an authenticity signature. See [adoption](../operations/provisioning-adoption.md).

## Before building

- [ ] The user purpose and every secondary purpose are written down.
- [ ] Every collected data item is necessary for an identified purpose.
- [ ] Derived data, exports, attachments, and logs are included in the inventory.
- [ ] Every recipient of conversation content is named with what it receives:
      Xolo for the conversation, RAG for the retrieval query only.
- [ ] The controller, processors, and their roles are identified.
- [ ] The legal basis, information provided to individuals, and required evidence
      are validated with appropriate legal expertise.
- [ ] Default settings are the least intrusive ones compatible with the service.

## Access and security

- [ ] Every access is limited by need, role, and scope; denial is the default.
- [ ] Tenant context comes from a normalized provisioned hostname, organization
      access is checked separately, and every tenant-scoped database operation
      runs with transaction-local RLS context.
- [ ] Operator, support, and administrative access is logged and reviewed. The
      tenant console writes every change to the append-only `tenancy_events`
      table, readable at `/admin/audit`; decide who reviews it and how often.
- [ ] A `tenant:owner` supervises its tenant without reading any organization's
      contents. Reaching contents requires granting itself a membership, which
      is recorded. Treat that record as the control, and give the table a
      retention period below.
- [ ] Secrets never enter Git, images, or logs.
- [ ] Inputs, sizes, formats, and uploads are bounded on the server.
- [ ] State-changing requests have cross-origin protection and explicit
      authorization.
- [ ] Encryption in transit, backups, restoration, rotation, and incident
      response are defined according to the actual risk.
- [ ] Dependencies and images are locked, scanned, and updated through a known
      process.
- [ ] Production uses an HTTPS public URL, an HTTPS OIDC issuer, PostgreSQL
      `sslmode=verify-full`, and HSTS at the reverse proxy.
- [ ] Authentication rate limits identify real clients at the trusted edge;
      forwarding headers are accepted only from explicitly trusted proxies.
- [ ] Identity provider tokens stay out of the database. The chat stores
      only the derived `external_identities` row; anything that persists an access
      or ID token adds a new category of secret to protect and to delete. The
      one exception is `CHAT_XOLO_AUTH=delegated`: the access token issued
      for the gateway's audience is kept on `session_handoffs` and `sessions`
      until the session ends, no later than the token, to authenticate the
      member to their tenant's gateway. It is
      never rendered or logged, goes with its session at sign-out, logout and
      tenant purge, and the database backups then hold live credentials for
      at most the token lifetime.
- [ ] The identity provider appears in the processor inventory: it holds the
      credentials and usually more profile data than the application does.
- [ ] Provisioning mTLS identities, certificate authorities, control-plane
      operators, and privileged database roles have documented owners and
      auditable access paths.
- [ ] With `CHAT_XOLO_PROVISIONING_URL`, the chat holds a client certificate
      of Xolo's provisioning API. Xolo grants no per-certificate scope: that
      certificate may read and write the whole Xolo instance (tenants,
      providers, pipelines, quotas). The chat only sends `GET` requests, but a
      leaked key, or a compromised chat, could rewrite the gateway's
      pseudonymization. Issue the chat its own URI SAN, so Xolo's audit and
      rate limit tell it apart, keep the key with the other server secrets,
      rotate it with the CA's process, and remove the URI from
      `XOLO_PROVISIONNING_API_AUTHORIZED_URIS` once the chat no longer reads
      model profiles. The reads carry pipeline configurations, team slugs
      and IDs, and model names; plugin secrets are never returned. A
      pseudonymization block list may still name sensitive values: it stays
      in the chat's memory, never in logs or pages. In `delegated` mode the
      chat also reads the personal models of each member who lists one,
      keyed by tenant and member, and uses them for that member alone: a
      member's personal pipelines, which may hold personal terms, never serve
      another member.

## Chat conversations

- [ ] Prompts and replies are personal data, possibly sensitive: members may
      type anything. They live only in `chat_conversations`,
      `chat_messages` and `chat_attachments`, under forced tenant RLS, private
      to one member of one organization, and never enter logs, audit,
      publication or webhooks.
- [ ] Attached documents are read as text in memory, up to five per message
      within `CHAT_MAX_ATTACHMENT_BYTES`; the file is never stored or written
      to disk. The text read is kept with its file name, format and size, and
      goes with its message when it is deleted or purged. Xolo receives the
      text without the file name: names may themselves be personal data, so
      they are shown to the member only.
- [ ] The pseudonymization preview runs in the chat process, with go-anon
      models baked into the image: the message and its documents never leave
      the chat for it. A held message keeps its pseudonymized texts until it is
      sent or withdrawn, and its replacements, which hold the original values
      detected (never a secret's), stay with the sent message as personal data
      deleted with it. The preview never changes what Xolo receives: the
      texts as typed and read, which Xolo pseudonymizes itself. It covers
      what the member typed and attached, not the RAG passages added to a
      request, which Xolo pseudonymizes with the rest of it. Its notice
      says the preview applies the gateway's configuration but may differ
      from it, since the gateway passes a message through as typed when its
      pseudonymizer fails. Logs carry the error of a failed preview, never the
      text.
- [ ] An office document is written, for the time of its reading only, to a
      temporary file with mode 0600, removed before the reading returns. An
      archive over 10,000 entries or 64 MiB once expanded is refused before it
      is read, and a parser panic only refuses the document.
- [ ] Every prompt and the conversation history go to the Xolo gateway, and
      through it to the model providers it routes to. A member may pick
      another model before any message: that model's provider then receives
      the whole history, documents included, under the pseudonymization rules
      Xolo applies to it, which the composer says before sending. Record
      both in the processor inventory, with where they process and retain
      data. In `delegated` mode, the gateway is the endpoint of the tenant's
      service binding, written by the control plane, and it also receives the
      member's access token and organization ID, to apply and report the
      member's own budget. The binding itself holds no personal data.
- [ ] For a message addressed to a RAG collection, RAG receives the
      retrieval query, that message as typed, before each generation of its
      reply, with the member's access token for the `rag` audience, at
      the endpoint of the tenant's RAG service binding. It receives nothing
      else of the conversation: no history, no reply, no document text, no
      file name. Xolo's pseudonymization does not apply to that query. Record
      RAG in the processor inventory, with where it processes and retains
      queries; the chat's retention does not cover RAG's own logs or caches.
      The passages it returns are added to the last user turn of one request
      to Xolo, which pseudonymizes them with the rest of the request, and are
      never stored, logged, exported or rendered. Retrieval queries and
      passages never enter logs, audit, publication or webhooks.
- [ ] The chat stores, per reply, the references of the passages it cites,
      never their text: citation number, document name, path, source name and
      collection name. Names and paths may themselves be personal data. The
      references live in `chat_message_citations`, private to the
      conversation under forced tenant RLS, appear in its Markdown export
      under their reply, and go with their message when it is regenerated or
      deleted, removed with its organization membership, or purged with its
      member, organization or tenant. They follow the conversation's
      retention. A grant revoked in RAG fails the next reply but does not
      remove the references already kept. A reply that quotes a passage is
      part of the reply and follows its rules.
- [ ] A member message addressed to a RAG collection keeps the collection's
      ID and its name when it was chosen, in `chat_messages`, and its
      conversation those of its latest member message, in
      `chat_conversations`, under the same forced tenant RLS; they go with the
      message and the conversation. A collection name may itself be personal
      data. Listing the readable collections, as a chat page renders and again
      when a message chooses another collection, sends
      RAG only the organization ID and the member's access token, never
      conversation content, and logs carry the error class of a failed list,
      never the token.
- [ ] Unsent drafts stay in the member's browser (`localStorage`, key
      `chat-drafts`), never on the server, keyed by account so another account of
      the browser never sees them; they are removed once the server accepts
      the message and at any sign-out from this browser. A member exports a conversation as Markdown
      and deletes it, with its messages, at once; the undo only delays the
      request in the browser.
- [ ] Conversations are removed with their organization membership, and when
      the member, organization or tenant is purged, with their cited-passage
      references. They have no retention
      period and no export of all of a member's data: define both before
      production.

## Retention and deletion

- [ ] A retention period or criterion is defined for each category and purpose;
      no arbitrary period is copied from another product.
- [ ] Expiration, deletion, or anonymization can be automated and tested.
- [ ] Backups, caches, indexes, exports, and logs follow a consistent rule.
- [ ] Separate retention obligations are documented with restricted access.

The change journal records URI actors and validated request IDs in tenant audit.
`change_publication` contains resource identifiers (including hostnames), ETags,
event IDs/types, timestamps and request IDs, without actor identity, email or
names. Record separate audit and publication retention periods and schedule
owner-only `prune_change_history` in standalone mode. Managed webhook maintenance
defaults to 90 days of audit and 7 days of publication; validate these engineering
defaults against the deployment before first startup.
Retention deletes audit
under tenant RLS and publication only through a settled prefix. Webhook delivery
rows copy identifier-only CloudEvents and retain terminal attempts for 7 days
by default. Signing secrets are recoverable HMAC keys, distinct from identity
provider tokens: only the control plane, dedicated worker and owner can read
them in PostgreSQL, and HTTP responses never expose them. Protect backups and
document rotation, destination ownership and operational access.

## Individual rights

- [ ] Teams know how to locate an individual's data.
- [ ] Discovery covers separate accounts for the same person in multiple
      tenants without granting the data plane a global person search.
- [ ] Access, rectification, erasure, objection, restriction, and portability are
      evaluated for the relevant processing activities.
- [ ] Requester identity, deadlines, exceptions, and responses are handled
      without collecting more data than necessary.
- [ ] Deletions and corrections propagate to the relevant systems and processors.

## Logs, metrics, and support

- [ ] Logs exclude passwords, tokens, sensitive bodies, and unnecessary personal
      data.
- [ ] Technical identifiers do not enable unintended secondary tracking.
- [ ] Cardinality, access, and retention for logs and traces are bounded.
- [ ] Analytics, error reporting, support, and observability tools appear in the
      processor inventory.
- [ ] Hosting and transfers outside the EEA are identified before activation.

## Pre-release review

- [ ] Notices, the record of processing activities, processor contracts, and the
      retention schedule are updated when necessary.
- [ ] A DPIA is assessed when processing may present a high risk.
- [ ] Abuse, cross-tenant access, log leakage, and incomplete deletion scenarios
      have explicit tests or controls.
- [ ] Compatibility-tenant upgrades, tenant suspension, organization suspension,
      account suspension, and the non-reversible provisioning boundary have
      release and incident procedures.
- [ ] Open legal questions have an owner and block release when they materially
      change the risk.

## Scheduled resource lifecycle inventory

The lifecycle queue stores resource keys, deletion/deadline timestamps and an
authenticated export receipt digest. Pending records remain until acknowledged
and purged. Global terminal audit stores resource keys and that digest under the
existing audit retention policy; publication contains identifier-only facts.
Deleted accounts retain contact and declared identity data during the configured
retention interval. Purged audit actors become `urn:chat:actor:erased`; shared
principals follow existing orphan retention. Exports, logs and backups remain
separate copies with separately configured expiry. These are implementation
behaviors, not a claim of compliance. See [Resource lifecycle](../operations/resource-lifecycle.md).
