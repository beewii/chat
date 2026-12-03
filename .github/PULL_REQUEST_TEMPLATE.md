Closes #

## Summary

<!-- What changes and why, in a few lines. -->

## Checklist

- [ ] `make verify` passes locally (and `make docker-build` for Docker, dependency or asset changes).
- [ ] Tests cover the changed behavior, including error paths; web changes cover the full document and the HTMX fragment.
- [ ] Database changes come as a numbered up/down migration pair.
- [ ] New UI copy is a key in `internal/i18n/locales/en.json`, translated in every catalog.
- [ ] No brand name, logo or color is hard-coded in templates or styles.
- [ ] No prompt, reply, document content, retrieval query or passage reaches the logs or leaves the chat-to-Xolo path.
- [ ] Generated files were regenerated, not edited by hand.
- [ ] The affected `docs/` pages and `doc.go` files are updated.
