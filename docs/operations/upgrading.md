# Upgrading

Every release embeds its migrations. To upgrade:

1. Read the release notes of every version between the deployed one and the
   target, and apply what they ask before starting.
2. Back up the database.
3. Apply migrations with the owner URL, `chat migrate up`, or let `serve`
   apply them when `CHAT_DATABASE_AUTO_MIGRATE=true`. In production, run them
   separately and keep owner credentials out of runtime processes; see
   [Deployment](deployment.md).
4. Replace every `serve` and `worker` process with the new version.
5. Check anonymously that the source link of the pages serves the source of
   the deployed revision.

A server reading model profiles (`CHAT_XOLO_PROVISIONING_URL`) loads the
pseudonymization models at startup and refuses to start without them: the
image holds them; elsewhere, run `chat pseudonymization fetch` before
starting the new version, or set `CHAT_PSEUDONYMIZATION_ENABLED=false`.
`CHAT_PSEUDONYMIZATION_ENGINES` defaults to `crf,indecis`: a deployment
outside the image that only fetched the go-anon models must also fetch the
indecis model (about 310 MB on disk, 120 MiB of memory), or set
`CHAT_PSEUDONYMIZATION_ENGINES=crf` and lose the preview of the steps set to
the indecis engine.

## Rollback

Prefer a forward fix to a rollback once production writes happened.
`chat migrate down` reverts one migration at a time, and some down migrations
discard data or refuse to run: the pages that describe a feature say which.

- Rolling back `000006` discards sessions, platform audit and outbox history,
  and expands global identity links back onto tenant accounts.
- The rollback of `000018` refuses while any conversation exists: export and
  delete them first.
- The rollbacks of `000019` and `000020` refuse while any document, or any
  Word, OpenDocument or PDF document, is stored.
- The rollback of `000023` refuses while a message is held for its
  pseudonymization review: send or withdraw it first.
- Rolling back `000025` unlinks every conversation from its RAG collection.
- Rolling back `000026` discards every cited-passage reference and shows the
  RAG failures as the gateway's.

## Source URL

Every page links to `CHAT_SOURCE_URL`, as AGPLv3 section 13 requires. It
defaults to the upstream repository; a deployment that changes the code must
point it at the public https location of its own source, and a deployment of a
published image at the source of its tag, such as
`https://github.com/beewii/chat/tree/v1.4.2`.
