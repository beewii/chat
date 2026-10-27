package components

import "context"

// chatClientMessages are the strings chat.js shows. A message that names a
// value carries a placeholder in braces, such as {name}, that chat.js
// replaces; a count picks its message by count === 1.
func chatClientMessages(ctx context.Context) map[string]string {
	return map[string]string{
		"client.chat.remove_document":   t(ctx, "client.chat.remove_document", "{name}"),
		"client.chat.document_removed":  t(ctx, "client.chat.document_removed", "{name}"),
		"client.chat.attached_one":      t(ctx, "client.chat.attached_one"),
		"client.chat.attached_other":    t(ctx, "client.chat.attached_other", "{count}"),
		"client.chat.size_bytes":        t(ctx, "client.chat.size_bytes", "{size}"),
		"client.chat.size_kb":           t(ctx, "client.chat.size_kb", "{size}"),
		"client.chat.size_mb":           t(ctx, "client.chat.size_mb", "{size}"),
		"client.chat.decimal_separator": t(ctx, "client.chat.decimal_separator"),
		"client.chat.copied":            t(ctx, "client.chat.copied"),
		"client.chat.copy_failed":       t(ctx, "client.chat.copy_failed"),
		"client.chat.rename_failed":     t(ctx, "client.chat.rename_failed"),
		"client.chat.delete_failed":     t(ctx, "client.chat.delete_failed"),
		"client.chat.deleted":           t(ctx, "client.chat.deleted"),
		"client.chat.undo":              t(ctx, "client.chat.undo"),
		"conversation.delete_named":     t(ctx, "conversation.delete_named", "{title}"),
		"conversation.title_label":      t(ctx, "conversation.title_label"),
		"composer.model_trigger":        t(ctx, "composer.model_trigger", "{label}"),
		"composer.message_label":        t(ctx, "composer.message_label", "{label}"),
	}
}
