# Documentation

Read the [Vision](concepts/vision.md) before any feature work, and
[Security maintenance](operations/security-maintenance.md), the
[security and GDPR checklist](development/security-privacy-checklist.md) and
[Add a vertical slice](development/adding-a-vertical-slice.md) before extending
the chat.

## Concepts

- [Vision](concepts/vision.md): the data path, what the chat does, its
  invariants and non-goals.
- [Architecture](concepts/architecture.md): source layout, tenants,
  organizations, identities, row-level security and deployment ownership.
- [Public host routing](concepts/host-routing.md): how a hostname selects the
  shared origin or a tenant, and the tenant routes.
- [Interface](concepts/interface.md): the application shell, its sidebar and
  the fallbacks without JavaScript.
- [Chat](concepts/chat.md): conversations, replies, delegated gateway access,
  RAG collections and citations, the member budget and documents.
- [Pseudonymization](concepts/pseudonymization.md): model profiles read from
  Xolo and the preview before sending.
- [Localization](concepts/localization.md): language resolution, the account
  locale and adding a language.

## Operations

For people who deploy and run the chat.

- [Deployment](operations/deployment.md): container image, published image,
  database roles, gateway and pseudonymization needs, certificates and personal
  data.
- [Configuration](operations/configuration.md): the `CHAT_*` variables and
  production rules.
- [Upgrading](operations/upgrading.md): upgrade procedure, rollback and the
  source URL.
- [Branding](operations/branding.md): the brand variables, files, stylesheet
  and the BeeWii brand pack.
- [Security maintenance](operations/security-maintenance.md): release gates,
  incident response, journal and webhook maintenance.
- [Resource lifecycle](operations/resource-lifecycle.md): scheduled deletion,
  export receipts and purge.
- [Adopting and detaching an instance](operations/provisioning-adoption.md):
  moving between standalone and managed ownership.

## Reference

- [Command line](reference/cli.md)
- [Provisioning API](reference/provisioning-api.md): the mTLS control plane,
  resources, lists, ETags and change feed.
- [Managed webhooks](reference/webhooks.md): subscriptions, signed delivery and
  status.
- [Authentication](reference/authentication.md): providers, sessions,
  provisioned identities, back-channel logout and delegated gateway access.

## Development

- [Getting started](development/getting-started.md): local stack, Make targets,
  plugin builds and interface components.
- [Testing and continuous integration](development/testing.md)
- [Releasing](development/releasing.md)
- [Add a vertical slice](development/adding-a-vertical-slice.md)
- [Provisioning discovery and resource extensions](development/provisioning-resources.md)
- [Compose background jobs](development/background-jobs.md)
- [Plugins](development/plugins.md) and the
  [plugin SDK](../pkg/pluginsdk/README.md)
- [Extension recipes](development/recipes.md)
- [Security and GDPR checklist](development/security-privacy-checklist.md)
