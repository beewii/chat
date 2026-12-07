# Command line

`chat` is one binary with Cobra subcommands. Every command reads its
configuration from `CHAT_*` variables only; see
[Configuration](../operations/configuration.md).

## Commands

```sh
go run ./cmd/chat serve
go run ./cmd/chat worker
go run ./cmd/chat migrate up
go run ./cmd/chat migrate down
go run ./cmd/chat migrate down --all
go run ./cmd/chat migrate version

go run ./cmd/chat provision ensure \
  --tenant-id 00000000-0000-0000-0000-000000000101 \
  --tenant-slug demo --tenant-name "Demo tenant" \
  --domain demo.localhost \
  --organization-id 00000000-0000-0000-0000-000000000102 \
  --organization-slug main --organization-name "Main organization"

go run ./cmd/chat pseudonymization fetch
go run ./cmd/chat pseudonymization preview --config node.json < message.txt

go run ./cmd/chat version
```

## Pseudonymization commands

`pseudonymization fetch` downloads the models of
`CHAT_PSEUDONYMIZATION_ENGINES` into `CHAT_PSEUDONYMIZATION_MODELS_DIR`: the
go-anon models of `CHAT_PSEUDONYMIZATION_LANGUAGES` for `crf`, and the indecis
model for `indecis` (`make models`, which `make setup` runs);
`pseudonymization preview` reads a
text on standard input and prints its pseudonymized version and the values it
replaces, with the configuration of a pseudonymizer node of Xolo (`--config`,
a JSON file) or its defaults, loading only the models of the engine that
configuration names. It is a local diagnostic: it prints the values it
finds and logs nothing.

## Provisioning

The optional member group of `provision ensure` requires `--member-id`, `--member-email`, and
`--member-display-name` together. `--member-tenant-role` and
`--member-organization-role` both default to `owner`: nothing else can appoint
the first tenant owner, and without one the tenant console has no reachable
route. The command uses `CHAT_PROVISIONING_DATABASE_URL`, composes the same
ensure use cases as the JSON API, and never prints email or display name.
