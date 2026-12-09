// Package persistence is the driven adapter for PostgreSQL connectivity
// (pgxpool) and embedded, versioned SQL migrations. It implements the auth,
// tenancy, platform, and access-email stores. Every tenant-scoped operation runs in a transaction
// with a transaction-local app.tenant_id setting so PostgreSQL row security
// remains active for reads as well as writes and cannot leak through the pool.
// Query paths use withTenantReadOnly so PostgreSQL rejects an accidental write.
// Principals, identities, browser flows, sessions, platform events, and the
// operational outbox are global. The data-plane role owns the outbox delivery
// lifecycle, including retention deletion. Narrow SECURITY DEFINER functions
// resolve only the active tenant accounts of one principal and never
// organization data.
// Owner-changing mutations first take a transaction-scoped advisory lock keyed
// by tenant or organization, before reading or locking individual owners.
// Provisioning and console writes share these locks across connections and
// replicas. Read-committed write transactions re-read counts after the lock;
// bootstrap remains allowed, and inactive owners do not count. Organization
// owners count membership state independently of account or ancestor status.
// Tenancy console mutations then check the last-owner invariant, apply
// the change, and append the audit record in one transaction, so an applied
// change can never lack its record and the invariant cannot lose a race.
// Standalone platform tenant creation similarly commits the tenant, optional
// domain, first owner account, Home organization and owner membership, access
// email, and both global and tenant audit records as one unit. The owner
// account is linked immediately only when its email matches the platform
// actor's verified principal email. Managed ensure operations remain
// independent and never bootstrap implicit organization access. Rejected owner
// transitions roll back all fields and timestamps and append no audit event.
//
// Migration 000009 journals every effective provisioning PUT with an explicit
// URI actor and request ID. Each upsert takes its scope lock (tenant owners,
// domain, organization owners, team or team membership), then locks its row,
// then compares the declared fields of the version it replaces, read in a CTE,
// with those it returns, independent of timestamp collisions; PostgreSQL 17 has
// no OLD/NEW in RETURNING. Without the scope lock, two concurrent first writes
// both find no row and both report a creation. A key hidden by row security in another tenant gets a plain
// insert, whose unique violation is a conflict. Restricted triggers assign a
// shared sequence and publish identifier-only facts from both audit journals.
// The data plane cannot read or write global publication; the provisioner can
// read it and refresh its safe horizon, but cannot insert into it directly.
// refresh_change_horizon runs in a short read-committed transaction and uses a
// nonblocking exclusive advisory lock against shared writer locks. Readers must
// bound publication queries by that horizon.
// Operator-only prune_change_history removes expired audit and a settled
// publication prefix; its retained floor bounds event cursors, even when empty.
// Rolling back 000009 discards URI audit and all publication.
// ChangeStore refreshes the horizon in a separate committed transaction, then
// reads the floor, horizon and rows in one read-only repeatable-read snapshot.
// Migration 000010 persists the feed UUID shared by replicas; rolling it back
// and reapplying changes the source without deleting publication rows.
// Conditional Ensure writes check the existing row timestamp under FOR UPDATE
// after scope locks and before owner guards, upserts and journal writes. Missing
// or stale resources fail without mutation; nil conditions remain unconditional.
// Without an explicit identity, EnsureUser clears principal_id when email changes, in the
// same upsert and transaction as the representation and audit fact. Row locking
// serializes this detachment with sign-in attachment. Existing sessions and
// handoffs cannot authorize the detached account because account resolution
// reads its current principal_id; other accounts and global sessions survive.
// Migration 000011 adds subscriptions and one pending delivery per subscription.
// The dedicated chat_webhook role reads publication and signing secrets but
// cannot read account/session data. Enqueue copies immutable CloudEvents bytes
// and advances a subscription checkpoint atomically, locking the retention
// state against pruning. Claims use SKIP LOCKED; lease UUIDs and configuration
// generations fence acknowledgements. The restricted maintenance function runs
// journal, orphan-principal and terminal-delivery retention under its owner.
// Subscription public timestamps exclude secret rotation. Rollback drops the
// webhook queue and secrets, preserving publication and feed identity.
// Migration 000012 stores the declared identity on users, permits NULL verified
// principal emails and enforces one account per principal per tenant. Only the
// provisioner can execute provision_identity; it cannot directly write global
// identities. That function locks the principal before account row locks, as
// sign-in does. Failed conditions and conflicts roll back even newly created
// principals. Email attachment skips explicit identities and already occupied
// tenant links. Identity removal detaches; retaining it preserves the principal
// across contact email changes. Rollback refuses email-less principals and then
// drops declaration metadata while preserving existing principal links.
//
// Migrations live in internal/adapter/driven/persistence/migrations as
// numbered up/down pairs and ship inside the binary; they are the only way the
// schema changes. Migration 000008 preserves account updated_at during identity
// attachment and adds a persistent cursor key readable only by the provisioner
// (and migration owner), plus bytewise hostname pagination indexing. Replicas
// sharing a database share the key. Rolling back 000008 invalidates its cursors.
// ProvisioningReadStore uses typed, paginated queries separate from console
// authorization. Scoped lists check their parent under RLS; each result reads
// its representation and timestamp together, including suspended resources.
// Sign-ins and local no-op writes preserve representation timestamps.
// Rolling back defaults to a single step; a full rollback
// requires the explicit down-all action because it may destroy data.
//
// This adapter may implement ports owned by a core context. Core packages must
// never import persistence or its PostgreSQL types.
// Migration 000013 adds hashed logout replay keys and a principal logout time.
// Revocation locks the principal and commits the guard, session/handoff deletion
// and time together. Handoff creation rejects older authentication starts;
// completion locks that same principal before atomically consuming and rotating.
// Both workers purge expired guards through a restricted database-time function.
// Rollback removes only replay guards and logout times. Legacy pre-000006 SQL
// and direct session seeding are test helpers, absent from the production binary.
// Migration 000014 adds optional identifier key/version metadata to tenant audit
// rows. RecordResourceEvent accepts context-neutral adapter values in the caller's
// transaction; built-in console/provisioning writers use it too. Product facts
// share sequence, horizon, feed, webhooks and retention. RLS and actor-column
// grants remain enforced; explicit metadata cannot override built-in resources.
// Rollback preserves audit text and publication but removes audit key/version
// metadata. Stop product writers before restoring the built-in-only publisher.
// Migration 000015 grants the provisioner DELETE on domains and memberships
// only. Deletion locks the hostname or organization owner set, checks conditions
// and journals the old version before removal in the same transaction. Rollback
// revokes grants; it cannot restore deleted rows. Export reads seven built-in
// families in one read-only repeatable-read snapshot under tenant RLS, omitting
// principal IDs and secrets. Operator-only DetachWebhooks checks a recorded
// platform administrator and removes subscriptions/deliveries atomically;
// resources, identities, sessions, audit and publication survive.
// Migration 000016 adds irreversible scheduled deletion and an export receipt
// gate. Normal mutations acquire a shared lifecycle barrier before row locks;
// schedule/purge use its exclusive counterpart. Deleted roots freeze descendants.
// Purge uses narrowly granted owner functions under explicit RLS context and
// commits product cleanup, dependent deletion, actor sanitization, publication
// removal and a global terminal fact atomically. Failed hooks/FKs roll back.
// Parent table DELETE is never granted to a runtime role. Rollback refuses
// pending deletions and cannot restore purged data.
// Migration 000017 adds forced-RLS teams and team memberships. Team UUIDs are
// instance-unique; memberships reference the organization membership, which a
// purge or deletion removes by cascade. TeamStore publishes keyed team facts,
// deletes only empty teams, and DeleteMembership revokes the member's team
// memberships with explicit facts first. Rollback refuses while teams exist.
// Migration 000018 adds forced-RLS chat conversations and messages. A
// conversation references its organization membership, so removing the
// membership or purging its member, organization or tenant removes it with
// its messages by cascade; a pending deletion freezes it. A partial unique
// index keeps one pending reply per conversation, and ChatStore serializes the
// writes to a conversation by touching its row first. Each claim of a reply
// sets a new claim token; only its holder, or no one for an unclaimed reply,
// finishes it, so a generation whose lease expired cannot overwrite the one
// that took over. A title search escapes the LIKE wildcards of the query,
// and renaming leaves updated_at, so the list keeps its order. Message
// content stays in these tables. Rollback refuses while conversations exist.
// Migration 000019 adds chat_attachments: the text read from up to five
// documents of a member message, with their name, format and size, stored
// in the transaction of their message and read back with the conversation
// in one query. They go with their message by cascade. Rollback refuses
// while documents exist. Migration 000020 widens their formats to DOCX, ODT
// and PDF; its rollback refuses while such documents exist.
// Migration 000021 adds forced-RLS tenant_gateways, one per tenant, which the
// provisioner writes and the application role only reads. GatewayStore.Ensure
// checks the live tenant and the write condition, keeps a no-op unchanged and
// publishes gateway.updated in the write's transaction; another gateway ID is
// a conflict. The tenant purge hook removes the gateway. The same migration
// adds the raw ID token and its expiry to session handoffs and sessions, both
// or neither: HandoffStore carries it from the handoff to the session, which
// then expires no later than the token, and SessionStore returns it as
// Identity.GatewayToken. Rollback discards the tokens and refuses while
// gateways exist.
// Migration 000022 replaces tenant_gateways, refusing while any exists, with
// forced-RLS tenant_service_bindings keyed by tenant and service ID, which the
// provisioner writes and the application role only reads.
// ServiceBindingStore.Ensure checks the live tenant and the write condition,
// keeps a no-op unchanged and publishes service_binding.updated in the write's
// transaction; Binding reads one binding by tenant and service ID, so each
// service of a tenant resolves, or is missing or suspended, on its own. The
// tenant purge hook removes the bindings. The same migration
// renames the session token columns to gateway_token, which now hold the
// delegated access token, and discards the stored ID tokens; rollback
// discards the access tokens and refuses while bindings exist.
// Migration 000023 holds a member message for its pseudonymization review:
// status review, the pseudonymized text of the message (preview) and of each
// document, allowed only while it is held, and the replacements, a JSON array
// of kind, original value and pseudonym kept once it is sent. A partial unique
// index keeps one message in flight per conversation, held or awaiting its
// reply. ConfirmMessage sends a held message, dropping its previews (the
// application role may update a document's preview only), and stores its
// pending reply; WithdrawMessage deletes it with its documents and returns it
// as a draft, deleting the conversation it leaves empty; both refuse a
// message no longer held. Rollback refuses while a message is held.
// Migration 000024 adds users.locale, empty or a canonical App Covenant tag
// under a check constraint, and returns it from
// resolve_active_principal_account so sessions carry it. EnsureUser writes and
// compares it with the other declared fields. UserStore.SetLocale, run by the
// application role, locks the account, writes only the locale and records an
// account.updated fact as the person, under the application's request ID, so
// the journal publishes member.updated.v1 in the same transaction; the stored
// value records nothing. Rollback discards every stored locale.
// Migration 000025 adds the RAG collection a conversation is linked to,
// chat_conversations.collection_id and collection_name, both or neither,
// bounded, under the table's forced RLS; the conversation columns read them,
// CreateConversation writes them, and WithdrawMessage gives the collection
// back with the draft. Rollback unlinks every conversation.
// Migration 000026 adds chat_message_citations, the references of the
// passages a reply cites (number, document name and path, source and
// collection names, never the text), under forced tenant RLS and deleted in
// cascade with their message, so a regeneration, a conversation deletion or
// any purge removes them; it also admits the rag_unavailable and
// collection_unreadable failures. FinishReply stores the references in the
// transaction that finishes the reply, only when its claim still holds, and
// the conversation reads load them with the messages. Rollback discards the
// references and reads both failures as unavailable.
// Migration 000027 adds chat_messages.served_model, the model the gateway
// reported serving a reply, null for a member message and when it reported
// none; FinishReply writes it with the final state, and rollback forgets it.
// Migration 000028 adds the choice of each member message,
// chat_messages.model, collection_id and collection_name, set for member
// messages only, the collection both or neither, under check constraints. It
// backfills them from their conversation, lifting the forced RLS of both
// tables for its transaction only, as migration 000006 does. Member messages
// are stored with their choice; SubmitMessage makes it the conversation's in
// the same transaction, and WithdrawMessage gives it back with the draft and
// restores the conversation's from its latest member message, so the
// conversation columns always hold the choice of its latest member message.
// Rollback drops them: every reply then reads as generated with its
// conversation's latest choice.
// Migration 000029 adds plugin_configs and plugin_secrets under forced RLS,
// granted to the application role only, cascading from tenants and frozen
// while the tenant is pending deletion; its rollback refuses while rows
// remain. PluginSettingsStore seals secrets with AES-256-GCM, the nonce
// prefixed, and the additional data tenant|plugin|key; it records no audit
// fact, since plugin settings are not tenancy facts.
// Migration 000030 lets the owner read and update users with no tenant in
// scope, which list_active_principal_tenants, resolve_active_principal_account,
// attach_principal_accounts and delete_orphan_principals need under an owner
// that is neither a superuser nor BYPASSRLS. No other function needs it: each
// filters by tenant and sets its own scope. A superuser hides this class of
// defect, so the TestRestrictedOwner tests run against postgres-test-restricted.
// Migration 000031 adds image_origins under forced RLS, granted to the
// application role only, its origin checked to the https://hostname shape,
// cascading from tenants, frozen while the tenant is pending deletion, and
// its adding account set to null when that member is purged. ImageOriginStore
// serializes the additions of a tenant with an advisory lock to hold the
// bound and records no audit fact: every tenancy fact is published to the
// control plane, which declares no image origin resource. Rollback drops the
// table: replies then show no image.
package persistence
