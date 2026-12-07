# Pseudonymization

Xolo pseudonymizes the messages of a model when its configuration says so. The
chat reads that configuration to tell the member, and previews what would be
replaced before a message leaves. See [Chat](chat.md) for the conversations
themselves.

## Model profiles

With `CHAT_XOLO_PROVISIONING_URL` set, the chat reads what Xolo applies to the
requests of each model it lists: the plugin steps of the middlewares wrapping
the model and of its virtual or personal model pipeline, in the order they
run, with their configuration (never their secrets). It needs a Xolo that
serves the `llm-models` and `personal-models` provisioning families; a Xolo
without them leaves every profile unavailable. The composer of a new conversation then
says whether the gateway is configured to pseudonymize the messages of the
selected model, and the model list says it for each model; an open
conversation does the same. The status is an icon next to the model
in the composer, a checked shield when a pseudonymizer step is found (a
middleware around the model or a plugin of its virtual model), a crossed grey
one otherwise, its label in a tooltip. The notice describes the configuration,
never a guarantee: when its pseudonymizer fails, Xolo passes the message
through as typed. The first consumer of these profiles is the pseudonymization preview;
another consumer reads the steps of its own plugin the same way.

The chat reads Xolo's provisioning API (its own listener, mutual TLS 1.3 only)
with a client certificate whose URI SAN Xolo lists in
`XOLO_PROVISIONNING_API_AUTHORIZED_URIS`; give the chat its own URI. That
certificate may administer the whole Xolo instance, so the chat only sends
`GET` requests; see
[Security and privacy](../development/security-privacy-checklist.md). For each
organization a model belongs to, one read takes its teams, team settings,
middlewares, LLM models and virtual models, all pages, within fifteen seconds,
and serves every model of the organization for `CHAT_XOLO_PROFILE_TTL`; the
personal models of a member are read the same way, for that member alone; a configuration
changed in Xolo shows after that delay at most. A page waits three seconds at
most for the profiles of its models; a read it stops waiting for goes on in
the background for the next pages. While a read is running, the previous
configuration serves; a failed read keeps it and is retried after ten
seconds, and a model whose configuration was never read is shown as unknown.
A configuration no read confirmed for twice `CHAT_XOLO_PROFILE_TTL` never
states that the gateway pseudonymizes: the notice then says it only may.
In `delegated` mode the gateway tenant has the chat tenant's ID, as the
control plane provisions both; in `api_token` mode it is the tenant whose slug
is `CHAT_XOLO_PROVISIONING_TENANT`. The provisioning API must belong to the
Xolo instance that serves the chat's requests: the one `CHAT_XOLO_BASE_URL`
names, or in `delegated` mode the one every `CHAT_XOLO_SERVICE` binding
reaches, each tenant through its own host. A binding to another Xolo instance
would show the configuration of the wrong gateway.

The chat resolves the chain as Xolo does: the model is the virtual model of
its name, otherwise the enabled LLM model of that proxy name; the
organization's middlewares that apply to all models or target it, then those
of the model's team, each by priority then name, then the virtual model's
pipeline and the virtual model it names; a model fallback ends the chain,
since Xolo tries real models from it. No middleware wraps a personal model
(`~/<name>`): its pipeline runs, then the personal model it names. Personal
models are read in `delegated` mode only, where the member's chat ID is their
member ID at Xolo; with the application's token they belong to the token's
owner and are shown as unknown. Models named at run time, a model a personal
pipeline names in an organization that has a virtual model of that name (Xolo
resolves it in the organization of the request's token) and cycles are not
resolved either: the notice then says the pseudonymization is only possible.

## Preview

With the model profiles read, a message whose text or documents hold values
the gateway is configured to replace for its model is held for review before
anything is sent: the conversation shows it as written beside its
pseudonymized version, document by document, with the values detected, and
the member sends it as written, or takes it back to edit, with its documents to
attach again. Sending it sends the texts as typed and read: Xolo pseudonymizes
them itself. One message at a time is in flight per conversation, held or
awaiting its reply. A model without a pseudonymizer step, or whose steps
Xolo cannot use, sends at once; an unreadable profile or a preview that fails
sends without a preview and logs the error only, never the text. Sent messages
keep the values detected: their count unfolds into the list of the review.
The review is a card in place of the message: a summary naming the model with
the values counted per kind, the two versions (side by side, or one at a
time with a segmented choice below 768 px when JavaScript runs), each document
folded with its count, the values grouped by kind, each beside the short
name of its pseudonym, and the two actions in a footer that stays in view.

The preview runs, in the chat, the detection engine each pseudonymizer step
of the model's profile names, with its configuration, decoded and refused as
Xolo's plugin does (an unknown engine or a bias out of 0 to 10 makes Xolo pass
the message through as typed). The steps apply in order, as the gateway's
nodes do. It shows pseudonyms whatever the step's strategy, which only
changes their form at the gateway.

- `crf`, the default engine, runs go-anon (GPL-3.0) with the same recognizer
  options in the same order and the same language choice: the configured
  language, or the one detected on the member's messages, oldest first, up to
  4,000 bytes. Its models are those of `CHAT_PSEUDONYMIZATION_LANGUAGES`
  (default `fr`; the French ones take about 72 MB on disk and 160 MiB of
  memory). A message Xolo would read in a language the chat did not load is
  sent without a preview. The models come from the latest go-anon-resources
  release, which may differ from the gateway's models, so the preview may
  differ from the gateway, as its notice says.
- `indecis` runs the masking model of indecis-ner (MIT) at the step's
  decoding bias, whatever the language: it also finds identifiers and
  numbers, personal traits (age, origin, profession), dates and times, and
  quantities and amounts, each counted under its own kind. The chat reads the
  release Xolo downloads by default, about 310 MB on disk and 120 MiB of
  memory, one instance for every bias; a gateway set to
  another model (`model_dir`) may detect otherwise. Its readings are heavy on
  the processor: two at most run at a time, only at the same bias, and a
  preview that waits more than fifteen seconds for one is sent without a
  preview.

`CHAT_PSEUDONYMIZATION_ENGINES` (default `crf,indecis`) names the engines the
chat loads at startup from `CHAT_PSEUDONYMIZATION_MODELS_DIR` (`make models`
fills `.models`; the image holds both engines under `/usr/share/chat/models`,
the CRF models for its `PSEUDONYMIZATION_LANGUAGES` build argument, with the
licenses under `/usr/share/doc/chat`). A message whose step names an engine
the chat did not load is sent without a preview.
`CHAT_PSEUDONYMIZATION_ENABLED=false` turns the preview off; without
`CHAT_XOLO_PROVISIONING_URL` there is no preview, since the profiles carry the
configuration.
