package domain

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"time"
	"unicode/utf8"
)

var (
	// ErrGatewayNotConfigured means the control plane gave the tenant no
	// active binding to the gateway.
	ErrGatewayNotConfigured = errors.New("chat gateway not configured for this tenant")
	// ErrServiceSuspended means the tenant's binding to a service is
	// suspended, which revokes the link. It matches ErrGatewayNotConfigured,
	// so callers that only tell whether a service is usable need no change.
	ErrServiceSuspended = fmt.Errorf("service binding suspended: %w", ErrGatewayNotConfigured)
	// ErrQuotaUnavailable means the gateway cannot report the member's own
	// budget: it is reached with the application's token, or it does not
	// know the organization.
	ErrQuotaUnavailable = errors.New("chat gateway does not report the member's quota")
)

// InvalidServiceBindingError reports a service binding the control plane
// must correct; Field names the offending field.
type InvalidServiceBindingError struct{ Field string }

func (e *InvalidServiceBindingError) Error() string { return "invalid service binding " + e.Field }

const (
	ServiceBindingActive    = "active"
	ServiceBindingSuspended = "suspended"
)

var (
	serviceIDPattern = regexp.MustCompile(`^[a-z][a-z0-9]{0,15}$`)
	// controlRune matches U+0000-U+001F and U+007F, refused in an audience.
	controlRune = regexp.MustCompile(`[\x00-\x1f\x7f]`)
)

// ServiceBinding is how a tenant reaches the provider application ServiceID,
// as written by the control plane: the provider's tenant endpoint and the
// audience its tokens must carry. It never holds a credential.
type ServiceBinding struct {
	TenantID, ServiceID string
	Endpoint, Audience  string
	Status              string
	UpdatedAt           time.Time
}

// IsValidServiceID reports whether id is an application ID.
func IsValidServiceID(id string) bool { return serviceIDPattern.MatchString(id) }

// NormalizeServiceBinding validates a binding without changing it: an
// application ID, an absolute endpoint without credentials, query or
// fragment, over https when httpsOnly, an audience of 1 to 255 bytes without
// control characters, and an active or suspended status.
func NormalizeServiceBinding(b ServiceBinding, httpsOnly bool) (ServiceBinding, error) {
	if !IsValidServiceID(b.ServiceID) {
		return b, &InvalidServiceBindingError{Field: "service_id"}
	}
	endpoint, err := url.Parse(b.Endpoint)
	if err != nil || len(b.Endpoint) > 2048 || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" ||
		(endpoint.Scheme != "https" && (httpsOnly || endpoint.Scheme != "http")) {
		return b, &InvalidServiceBindingError{Field: "endpoint"}
	}
	if b.Audience == "" || len(b.Audience) > 255 || !utf8.ValidString(b.Audience) || controlRune.MatchString(b.Audience) {
		return b, &InvalidServiceBindingError{Field: "audience"}
	}
	if b.Status != ServiceBindingActive && b.Status != ServiceBindingSuspended {
		return b, &InvalidServiceBindingError{Field: "status"}
	}
	return b, nil
}

// TenantGateway is the binding the public server follows to reach one
// service for a tenant, such as the gateway; Active is false when the binding
// is suspended.
type TenantGateway struct {
	Endpoint, Audience string
	Active             bool
}

// GatewayAccess is how one call reaches the gateway. The zero value means
// the gateway configured for the whole application; otherwise BaseURL is the
// tenant's binding endpoint and Token the member's delegated token.
type GatewayAccess struct {
	BaseURL, Token string
}

// LogValue keeps the token out of structured logs.
func (a GatewayAccess) LogValue() slog.Value {
	return slog.GroupValue(slog.String("base_url", a.BaseURL))
}

// QuotaSource tells where the member's budget comes from.
type QuotaSource string

const (
	// QuotaPersonal is a budget set on the member.
	QuotaPersonal QuotaSource = "personal"
	// QuotaShared is the member's equal share of the organization budget.
	QuotaShared QuotaSource = "shared"
	// QuotaNone means no budget applies to the member alone.
	QuotaNone QuotaSource = "none"
)

// Quota is the member's own budget inside one organization, not the
// organization's. Amounts are in millionths of Currency.
type Quota struct {
	Source                 QuotaSource
	Currency               string
	Daily, Monthly, Yearly QuotaPeriod
}

// QuotaPeriod is one budget window, which ends at ResetsAt.
type QuotaPeriod struct {
	// Budget is nil when the period is unlimited.
	Budget   *int64
	Spent    int64
	ResetsAt time.Time
}

// Remaining is what is left of the budget, never below zero; ok is false
// when the period is unlimited.
func (p QuotaPeriod) Remaining() (remaining int64, ok bool) {
	if p.Budget == nil {
		return 0, false
	}
	return max(*p.Budget-p.Spent, 0), true
}
