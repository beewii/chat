package components

import "context"

// shellClientMessages are the strings shell.js shows. A message that names a
// value carries a placeholder in braces, such as {name}, that shell.js
// replaces.
func shellClientMessages(ctx context.Context) map[string]string {
	return map[string]string{
		"client.shell.organization_switched": t(ctx, "client.shell.organization_switched", "{name}"),
		"client.shell.request_failed":        t(ctx, "client.shell.request_failed"),
	}
}
