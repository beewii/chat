package components

import (
	"context"

	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

var statusLabels = map[tenantdomain.Status]string{
	tenantdomain.StatusActive:    "status.active",
	tenantdomain.StatusSuspended: "status.suspended",
	tenantdomain.StatusDeleted:   "status.deleted",
}

// StatusLabel names a lifecycle status in the request language; an unknown
// status keeps its code.
func StatusLabel(ctx context.Context, status tenantdomain.Status) string {
	if key, ok := statusLabels[status]; ok {
		return t(ctx, key)
	}
	return string(status)
}
