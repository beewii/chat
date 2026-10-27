package components

import (
	"context"
	"maps"
)

// clientMessages are the translated strings the scripts show, keyed by
// message key: shell.js and chat.js read them from the client-messages JSON
// block instead of holding copy of their own.
func clientMessages(ctx context.Context) map[string]string {
	messages := map[string]string{}
	maps.Copy(messages, shellClientMessages(ctx))
	maps.Copy(messages, chatClientMessages(ctx))
	return messages
}
