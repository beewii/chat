package domain

import (
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	// ErrGatewayNotConfigured means the control plane gave the tenant no
	// active gateway.
	ErrGatewayNotConfigured = errors.New("chat gateway not configured for this tenant")
	// ErrGatewayConflict means the tenant already has another gateway.
	ErrGatewayConflict = errors.New("tenant already has another gateway")
	// ErrQuotaUnavailable means the gateway cannot report the member's own
	// budget: it is reached with the application's token, or it does not
	// know the organization.
	ErrQuotaUnavailable = errors.New("chat gateway does not report the member's quota")
)

// InvalidGatewayError reports a gateway configuration the control plane must
// correct; Field names the offending field.
type InvalidGatewayError struct{ Field string }

func (e *InvalidGatewayError) Error() string { return "invalid gateway " + e.Field }

const (
	// GatewayAuthIDToken is the only gateway authentication: the signed-in
	// member's ID token, never part of the configuration.
	GatewayAuthIDToken = "id_token"
	GatewayActive      = "active"
	GatewaySuspended   = "suspended"
)

var (
	gatewayIDPattern = regexp.MustCompile(`^[a-z][a-z0-9]{0,15}$`)
	hostLabel        = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// GatewayConfiguration is the gateway a tenant's chat calls, as written by
// the control plane.
type GatewayConfiguration struct {
	TenantID, GatewayID string
	BaseURL, TenantHost string
	Auth, Status        string
	UpdatedAt           time.Time
}

// NormalizeGatewayConfiguration validates a configuration: an absolute base
// URL without credentials, query or fragment, over https when httpsOnly, a
// lowercase DNS tenant host, the id_token authentication and an active or
// suspended status. A trailing dot of the tenant host is dropped.
func NormalizeGatewayConfiguration(c GatewayConfiguration, httpsOnly bool) (GatewayConfiguration, error) {
	if !gatewayIDPattern.MatchString(c.GatewayID) {
		return c, &InvalidGatewayError{Field: "gateway_id"}
	}
	base, err := url.Parse(c.BaseURL)
	if err != nil || len(c.BaseURL) > 2048 || base.Host == "" || base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" ||
		(base.Scheme != "https" && (httpsOnly || base.Scheme != "http")) {
		return c, &InvalidGatewayError{Field: "base_url"}
	}
	c.TenantHost = strings.TrimSuffix(c.TenantHost, ".")
	labels := strings.Split(c.TenantHost, ".")
	if len(c.TenantHost) > 253 || len(labels) < 2 {
		return c, &InvalidGatewayError{Field: "tenant_host"}
	}
	for _, label := range labels {
		if !hostLabel.MatchString(label) {
			return c, &InvalidGatewayError{Field: "tenant_host"}
		}
	}
	if c.Auth != GatewayAuthIDToken {
		return c, &InvalidGatewayError{Field: "auth"}
	}
	if c.Status != GatewayActive && c.Status != GatewaySuspended {
		return c, &InvalidGatewayError{Field: "status"}
	}
	return c, nil
}

// TenantGateway is the gateway the public server reaches for a tenant.
type TenantGateway struct {
	BaseURL, Host string
	Active        bool
}

// GatewayAccess is how one call reaches the gateway. The zero value means
// the gateway configured for the whole application; otherwise BaseURL, Host
// and the member's Token come from the tenant's gateway and the session.
type GatewayAccess struct {
	BaseURL, Host, Token string
}

// LogValue keeps the token out of structured logs.
func (a GatewayAccess) LogValue() slog.Value {
	return slog.GroupValue(slog.String("base_url", a.BaseURL), slog.String("host", a.Host))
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
