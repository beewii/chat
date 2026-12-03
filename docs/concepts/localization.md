# Localization

The interface and the access email are available in English, French, and
Spanish; French stays the default. Each request resolves its language once,
in this order: the signed-in member's account locale, the locale cookie set by
the language switch (the account menu, or under the card of the sign-in and
notice pages; `POST /locale`), the `Accept-Language` header, then
`CHAT_DEFAULT_LOCALE`. An account locale Chat does not offer (`pt-BR`) is kept
and served in the closest supported language, or in `CHAT_DEFAULT_LOCALE`
without a close one. Responses carry `Content-Language` and
`Vary: Accept-Language, Cookie`.

Signed out, `POST /locale` sets the cookie
only. Signed in, it also writes the account locale (`users.locale`), whoever
owns the `member` family: it is the one member field a person changes in Chat,
and every other account write stays refused under control-plane ownership.
The write, its `account.updated` audit fact, and the `member.updated.v1`
publication, which carries the browser request's own Chat-generated request
ID, commit together; choosing the stored value again changes nothing. A
control-plane PUT later replaces the value like any member field.

The access email uses `CHAT_DEFAULT_LOCALE`. Logs, the CLI, and the
provisioning API stay in English.

## Adding a language

Templates and handlers reference stable message keys, never literal
copy; the scripts read theirs from the `client-messages` JSON block of each
page. English (`internal/i18n/locales/en.json`) is the source catalog. To add
a language, copy it to `internal/i18n/locales/<tag>.json`, named after the
canonical BCP 47 tag, and translate every value in the formal register. Tests fail on a missing or
unused key or a changed formatting verb.
