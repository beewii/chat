package components

import tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"

var statusLabels = map[tenantdomain.Status]string{
	tenantdomain.StatusActive:    "Actif",
	tenantdomain.StatusSuspended: "Suspendu",
	tenantdomain.StatusDeleted:   "Supprimé",
}

// StatusLabel names a lifecycle status in French; an unknown status keeps
// its code.
func StatusLabel(status tenantdomain.Status) string {
	if label, ok := statusLabels[status]; ok {
		return label
	}
	return string(status)
}
