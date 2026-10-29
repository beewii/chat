// Package domain holds global principals, tenant accounts, and authentication
// flow invariants.
package domain

import (
	"errors"
	"log/slog"
	"strings"
	"time"
)

var (
	ErrNotFound          = errors.New("record not found")
	ErrAlreadyExists     = errors.New("record already exists")
	ErrIdentityConflict  = errors.New("account is bound to another principal")
	ErrPrincipalConflict = errors.New("principal already has an account in this tenant")
	ErrInvalidLogout     = errors.New("invalid or replayed logout token")
	ErrLogoutUnsupported = errors.New("provider does not support back-channel logout")
)

type AccountStatus string

const (
	AccountDeleted   AccountStatus = "deleted"
	AccountActive    AccountStatus = "active"
	AccountSuspended AccountStatus = "suspended"
)

// TenantRole is carried verbatim and never interpreted here. The account is the
// tenant membership, so the role lives on the account, but the tenancy context
// owns its vocabulary and the permissions it grants. Auth must not import
// tenancy, and a database check constraint guards the stored value.
type User struct {
	ProvisionedIdentity *ExternalIdentity
	UpdatedAt           time.Time
	ID                  string
	TenantID            string
	Email               string
	DisplayName         string
	Locale              string
	TenantRole          string
	Disabled            bool
}

// Principal is one provider-backed person across every tenant account. The
// platform role is deliberately opaque to auth callers other than the single
// admin:platform value synchronized during sign-in.
type Principal struct {
	ID           string
	Email        string
	PlatformRole string
}

type TenantAccess struct {
	TenantID   string
	TenantSlug string
	TenantName string
	UserID     string
	TenantRole string
}

type Identity struct {
	PrincipalID  string
	ID           string
	TenantID     string
	Email        string
	DisplayName  string
	Locale       string
	TenantRole   string
	PlatformRole string
	// GatewayToken is the access token the session keeps in delegated mode,
	// empty otherwise. It is a credential: never render or log it.
	GatewayToken string
}

// LogValue keeps the gateway token out of structured logs.
func (i Identity) LogValue() slog.Value {
	return slog.GroupValue(slog.String("principal_id", i.PrincipalID), slog.String("id", i.ID), slog.String("tenant_id", i.TenantID))
}

// GatewayToken is the access token a provider issued for the chat gateway's
// audience, and its expiry. It is a credential.
type GatewayToken struct {
	Raw       string
	ExpiresAt time.Time
}

func (GatewayToken) LogValue() slog.Value { return slog.StringValue("[redacted]") }

type Provider struct {
	ID   string
	Name string
}

type Claims struct {
	Issuer              string
	Subject             string
	Email               string
	EmailVerified       bool
	DisplayName         string
	PlatformPermissions []string
	// GatewayToken is the access token OIDC providers return with the ID
	// token; OAuth providers leave it empty.
	GatewayToken GatewayToken
}

type AuthRequest struct {
	CreatedAt         time.Time
	TenantID          string
	TenantHostname    string
	ProviderID        string
	Nonce             string
	CodeVerifier      string
	TenantBindingHash []byte
}

// LogoutClaims contains only verified identity and replay metadata.
type LogoutClaims struct {
	Issuer    string
	Subject   string
	ID        string
	ExpiresAt time.Time
}

// HandoffCompletion consumes a handoff and rotates its host session atomically.
type HandoffCompletion struct {
	TenantID                                            string
	Hostname                                            string
	CodeHash, BindingHash, TokenHash, PreviousTokenHash []byte
	Now, ExpiresAt                                      time.Time
}

type ProviderRedirect struct {
	URL            string
	BrowserBinding string
}

type SessionHandoff struct {
	TenantID string
	Hostname string
	Code     string
}

// ProviderCallback carries what the shared application origin receives from an identity
// provider. The values are interchangeable opaque strings, so they are named
// rather than positional.
type ProviderCallback struct {
	ProviderID     string
	State          string
	BrowserBinding string
	Code           string
}

// SessionHandoffRequest carries what a tenant host needs to turn a handoff code
// into a local session.
type SessionHandoffRequest struct {
	TenantID        string
	Hostname        string
	Code            string
	TenantBinding   string
	PreviousSession string
}

// AccountProvisioning is the control-plane representation of a tenant account.
type AccountProvisioning struct {
	Identity    *ExternalIdentity
	TenantID    string
	UserID      string
	Email       string
	DisplayName string
	Locale      string
	TenantRole  string
	Status      AccountStatus
}

// LocaleChange is a person choosing their own interface language. It is the
// one account field the application writes itself, whoever owns the member;
// RequestID is generated by this application, never received from the
// control plane.
type LocaleChange struct {
	TenantID  string
	UserID    string
	RequestID string
	Locale    string
}

// ExternalIdentity is an exact provider key asserted by the control plane.
type ExternalIdentity struct {
	Issuer  string
	Subject string
}

func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
