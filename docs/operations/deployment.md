# Deployment

Check every item of the [release gates](security-maintenance.md#release-gates)
against the real environment before a production deployment.

## Container image

`make docker-build` builds the production image from the `Dockerfile`. It runs
as `nonroot` on a read-only distroless base, exposes `8080` (public HTTP) and
`8443` (provisioning listener), and starts `serve` by default. Run `worker` as a
second process from the same image, and `migrate up` with the owner URL before
starting a new version. The image holds the bundled plugins under `/plugins`,
the pseudonymization models under `/usr/share/chat/models`, the go-anon models
of its `PSEUDONYMIZATION_LANGUAGES` build argument (default `fr`) and the
indecis model, and the licenses of go-anon, indecis and indecis-ner under
`/usr/share/doc/chat`. Set `CHAT_SOURCE_URL` to the source of the deployed
build; see [Upgrading](upgrading.md#source-url).

## Published image

A release tag (see [Releasing](../development/releasing.md)) starts the
[release workflow](../../.github/workflows/release.yaml).
It checks that the tag points to a commit of `main`, builds the image with the
version, commit and date of the tag, scans it like the `image` CI job, and
only then pushes it to `ghcr.io/beewii/chat` with provenance and SBOM
attestations, and with a GitHub build attestation that anyone can check with
`gh attestation verify oci://ghcr.io/beewii/chat:1.4.2 -R beewii/chat`. The
CycloneDX SBOM is also uploaded as a workflow artifact. A release `v1.4.2` is
tagged `1.4.2`, `1.4`, `1` and `latest`; a `v0` release gets no major tag, and
a prerelease only its exact version. The image is public:
`docker pull ghcr.io/beewii/chat:1.4.2`. GHCR creates a new package as
private, so set its visibility to public once, in the package settings, after
the first release. Deploy it with `CHAT_SOURCE_URL` set to the source of the tag, such as
`https://github.com/beewii/chat/tree/v1.4.2`.

## Database

Chat requires PostgreSQL 17 or later. CI runs the integration tests on
PostgreSQL 17 and 18; local development uses 18.

## Database roles

The database role names are fixed:

- `chat` owns and runs migrations, and should be `NOSUPERUSER NOBYPASSRLS`, so
  that forced row security also binds what it runs. Migration
  `000030_principal_accounts` gives it one exception: reading and attaching
  accounts across tenants, which the functions behind sign-in and orphan
  maintenance need;
- `chat_app` runs the public data plane and is `NOBYPASSRLS`;
- `chat_provisioner` runs the control plane and CLI and is `NOBYPASSRLS`;
- `chat_webhook` runs managed delivery and is `NOBYPASSRLS`, without access
  to accounts, sessions or public application data.

Roles are a deployment prerequisite, not a migration step. Migration `000004`
aborts when any of the three roles is missing, so create them and their
credentials before running migrations, in every environment including a fresh
install. The migration grants minimum table/function privileges; it does not
create credentials. Migration `000011` additionally requires the fourth role;
create it with CONNECT on the database and USAGE on public as well.
Production configuration requires four distinct PostgreSQL usernames and
`sslmode=verify-full` on all four URLs. Principal account resolution uses hardened,
fixed-search-path functions that are not executable by `PUBLIC`.

`scripts/postgres/ensure-roles.dev.sql` covers local development only: it sets
well-known passwords published in this repository and resets them on every run.
`make dev` applies it through Compose. Production creates the roles with real
credentials by another means.

## Gateway, RAG and pseudonymization

- Allow outbound HTTPS to Xolo (`CHAT_XOLO_BASE_URL`, or the endpoint of each
  tenant's service binding in `delegated` mode) and, with `CHAT_RAG_SERVICE`, to
  the RAG endpoints of the bindings. See [Chat](../concepts/chat.md).
- Reading model profiles needs a client certificate for Xolo's provisioning
  listener, with its own URI SAN; that certificate may administer the whole
  Xolo instance, so keep it to the chat. See
  [Pseudonymization](../concepts/pseudonymization.md#model-profiles).
- A server reading model profiles loads the pseudonymization models at startup
  and refuses to start without them. The image holds them; elsewhere, run
  `chat pseudonymization fetch`, or set `CHAT_PSEUDONYMIZATION_ENABLED=false`.
  The French models take about 72 MB on disk and 160 MiB of memory; the
  indecis model about 310 MB on disk and 120 MiB of memory, and its readings
  use every core. `CHAT_PSEUDONYMIZATION_ENGINES=crf` leaves it out.
- Office documents are read through a temporary file: give the server a
  writable `TMPDIR` (`/tmp` by default), such as a `tmpfs`, with a read-only
  root file system.
- Set `TZ`, for example `TZ=Europe/Paris`: the sidebar groups conversations by
  calendar day in the server's time zone.

## Certificates

Certificates load at startup. Rotate a server certificate with a rolling
restart. Rotate a client CA by deploying an old+new bundle, rotating clients,
then deploying the new-only bundle. One replica may briefly lose provisioning
availability; retrying idempotent PUTs is safe.

## Personal data

A global principal intentionally correlates one identity across tenants. The
outbox identifiers are transient personal data. The required purpose,
transparency, rights-search, purge, and retention decisions are documented in
[the security and GDPR checklist](../development/security-privacy-checklist.md), with
current EDPB and CNIL sources. Validate the 30-day operational defaults against
the deployed product's actual legal and backup requirements before production.
