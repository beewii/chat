package components

import "context"

// shellClientMessages are the strings shell.js shows. A %s in a message is
// the place of the value the script substitutes.
func shellClientMessages(ctx context.Context) map[string]string {
	return map[string]string{
		"client.shell.organization_switched": t(ctx, "client.shell.organization_switched"),
	}
}
