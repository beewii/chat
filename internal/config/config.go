package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/caarlos0/env/v11"

	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
	"github.com/beewii/chat/internal/i18n"
)

const Prefix = "CHAT_"

var pluginsMemLimitPattern = regexp.MustCompile(`^[1-9][0-9]*(B|KiB|MiB|GiB|TiB)?$`)

type Environment string

const (
	Development Environment = "development"
	Production  Environment = "production"
)

type DeploymentMode string

const (
	DeploymentStandalone DeploymentMode = "standalone"
	DeploymentManaged    DeploymentMode = "managed"
)

type Config struct {
	DeletionRetention time.Duration     `env:"DELETION_RETENTION" envDefault:"720h"`
	PurgePollInterval time.Duration     `env:"PURGE_POLL_INTERVAL" envDefault:"1m"`
	ResourceOwnership map[string]string `env:"RESOURCE_OWNERSHIP" envDefault:""`

	WebhookDatabaseURL         string        `env:"WEBHOOK_DATABASE_URL" envDefault:"postgres://chat_webhook:chat_webhook@localhost:5432/chat?sslmode=disable"`
	WebhookCAFile              string        `env:"WEBHOOK_CA_FILE" envDefault:""`
	WebhookPollInterval        time.Duration `env:"WEBHOOK_POLL_INTERVAL" envDefault:"1s"`
	WebhookTimeout             time.Duration `env:"WEBHOOK_TIMEOUT" envDefault:"10s"`
	WebhookLease               time.Duration `env:"WEBHOOK_LEASE" envDefault:"30s"`
	WebhookMaxAttempts         int           `env:"WEBHOOK_MAX_ATTEMPTS" envDefault:"24"`
	WebhookDeliveryLifetime    time.Duration `env:"WEBHOOK_DELIVERY_LIFETIME" envDefault:"24h"`
	WebhookDeliveryRetention   time.Duration `env:"WEBHOOK_DELIVERY_RETENTION" envDefault:"168h"`
	ChangeAuditRetention       time.Duration `env:"CHANGE_AUDIT_RETENTION" envDefault:"2160h"`
	ChangePublicationRetention time.Duration `env:"CHANGE_PUBLICATION_RETENTION" envDefault:"168h"`

	Environment             Environment    `env:"ENVIRONMENT" envDefault:"development"`
	DeploymentMode          DeploymentMode `env:"DEPLOYMENT_MODE" envDefault:"standalone"`
	HTTPAddress             string         `env:"HTTP_ADDRESS" envDefault:":8080"`
	DatabaseURL             string         `env:"DATABASE_URL" envDefault:"postgres://chat_app:chat_app@localhost:5432/chat?sslmode=disable"`
	DatabaseMigrationURL    string         `env:"DATABASE_MIGRATION_URL" envDefault:"postgres://chat:chat@localhost:5432/chat?sslmode=disable"`
	ProvisioningDatabaseURL string         `env:"PROVISIONING_DATABASE_URL" envDefault:"postgres://chat_provisioner:chat_provisioner@localhost:5432/chat?sslmode=disable"`
	DatabaseMaxConns        int32          `env:"DATABASE_MAX_CONNS" envDefault:"0"`
	Automigrate             bool           `env:"DATABASE_AUTO_MIGRATE" envDefault:"true"`
	LogLevel                slog.Level     `env:"LOG_LEVEL" envDefault:"info"`
	ShutdownTimeout         time.Duration  `env:"SHUTDOWN_TIMEOUT" envDefault:"10s"`

	BaseURL        string        `env:"BASE_URL" envDefault:"http://localhost:8080"`
	SessionTTL     time.Duration `env:"SESSION_TTL" envDefault:"336h"`
	TenantCacheTTL time.Duration `env:"TENANT_CACHE_TTL" envDefault:"5s"`
	DefaultLocale  string        `env:"DEFAULT_LOCALE" envDefault:"fr"`

	PluginsDir             string        `env:"PLUGINS_DIR" envDefault:""`
	PluginsStartTimeout    time.Duration `env:"PLUGINS_START_TIMEOUT" envDefault:"10s"`
	PluginsRestartCooldown time.Duration `env:"PLUGINS_RESTART_COOLDOWN" envDefault:"30s"`
	PluginsMemLimit        string        `env:"PLUGINS_MEM_LIMIT" envDefault:""`
	PluginsSecretKey       string        `env:"PLUGINS_SECRET_KEY" envDefault:""`

	AuthGitHubClientID               string        `env:"AUTH_GITHUB_CLIENT_ID"`
	AuthGitHubClientSecret           string        `env:"AUTH_GITHUB_CLIENT_SECRET"`
	AuthGoogleClientID               string        `env:"AUTH_GOOGLE_CLIENT_ID"`
	AuthGoogleClientSecret           string        `env:"AUTH_GOOGLE_CLIENT_SECRET"`
	AuthOIDCIssuerURL                string        `env:"AUTH_OIDC_ISSUER_URL"`
	AuthOIDCClientID                 string        `env:"AUTH_OIDC_CLIENT_ID"`
	AuthOIDCClientSecret             string        `env:"AUTH_OIDC_CLIENT_SECRET"`
	AuthOIDCScopes                   []string      `env:"AUTH_OIDC_SCOPES" envDefault:"openid,profile,email"`
	AuthOIDCProviderName             string        `env:"AUTH_OIDC_PROVIDER_NAME" envDefault:"OpenID Connect"`
	AuthOIDCPlatformPermissionsClaim string        `env:"AUTH_OIDC_PLATFORM_PERMISSIONS_CLAIM" envDefault:"permissions"`
	DevPlatformAdminEmail            string        `env:"DEV_PLATFORM_ADMIN_EMAIL"`
	AuthRequestTTL                   time.Duration `env:"AUTH_REQUEST_TTL" envDefault:"10m"`
	AuthHandoffTTL                   time.Duration `env:"AUTH_HANDOFF_TTL" envDefault:"1m"`
	AuthDiscoveryTimeout             time.Duration `env:"AUTH_DISCOVERY_TIMEOUT" envDefault:"10s"`
	AuthProviderTimeout              time.Duration `env:"AUTH_PROVIDER_TIMEOUT" envDefault:"15s"`
	AuthRateLimitPerClient           int           `env:"AUTH_RATE_LIMIT_PER_CLIENT" envDefault:"30"`
	AuthRateLimitGlobal              int           `env:"AUTH_RATE_LIMIT_GLOBAL" envDefault:"6000"`
	TrustedProxies                   []string      `env:"TRUSTED_PROXIES" envDefault:""`

	ProvisioningHTTPAddress       string        `env:"PROVISIONING_HTTP_ADDRESS"`
	ProvisioningTLSCertFile       string        `env:"PROVISIONING_TLS_CERT_FILE"`
	ProvisioningTLSKeyFile        string        `env:"PROVISIONING_TLS_KEY_FILE"`
	ProvisioningClientCAFile      string        `env:"PROVISIONING_CLIENT_CA_FILE"`
	ProvisioningAllowedClientURIs []string      `env:"PROVISIONING_ALLOWED_CLIENT_URI_SANS"`
	ProvisioningRateLimitPerURI   int           `env:"PROVISIONING_RATE_LIMIT_PER_URI" envDefault:"600"`
	ProvisioningRateLimitWindow   time.Duration `env:"PROVISIONING_RATE_LIMIT_WINDOW" envDefault:"1m"`

	SMTPAddress              string        `env:"SMTP_ADDRESS" envDefault:"localhost:1025"`
	SMTPFrom                 string        `env:"SMTP_FROM" envDefault:"no-reply@localhost"`
	SMTPUsername             string        `env:"SMTP_USERNAME"`
	SMTPPassword             string        `env:"SMTP_PASSWORD"`
	SMTPStartTLS             bool          `env:"SMTP_STARTTLS" envDefault:"false"`
	WorkerPollInterval       time.Duration `env:"WORKER_POLL_INTERVAL" envDefault:"1s"`
	WorkerLease              time.Duration `env:"WORKER_LEASE" envDefault:"30s"`
	WorkerMaxAttempts        int           `env:"WORKER_MAX_ATTEMPTS" envDefault:"5"`
	AccessEmailRetention     time.Duration `env:"ACCESS_EMAIL_RETENTION" envDefault:"720h"`
	OrphanPrincipalRetention time.Duration `env:"ORPHAN_PRINCIPAL_RETENTION" envDefault:"720h"`

	BrandName           string `env:"BRAND_NAME" envDefault:"Chat"`
	BrandTagline        string `env:"BRAND_TAGLINE" envDefault:""`
	BrandLogoFile       string `env:"BRAND_LOGO_FILE" envDefault:""`
	BrandFaviconFile    string `env:"BRAND_FAVICON_FILE" envDefault:""`
	BrandStylesheetFile string `env:"BRAND_STYLESHEET_FILE" envDefault:""`
	BrandAssetsDir      string `env:"BRAND_ASSETS_DIR" envDefault:""`
	SourceURL           string `env:"SOURCE_URL" envDefault:"https://github.com/beewii/chat"`

	// ConsoleURL, when set, turns the sidebar head into an application
	// switcher that links to the management console, named ConsoleName.
	ConsoleURL  string `env:"CONSOLE_URL" envDefault:""`
	ConsoleName string `env:"CONSOLE_NAME" envDefault:"Console"`

	// XoloAuth selects the gateway credential: api_token, the static
	// XoloAPIToken, which enables the chat when set, or delegated, the
	// signed-in member's access token issued for the gateway's audience, sent
	// to the endpoint of the tenant's XoloService binding, which the control
	// plane writes.
	XoloBaseURL               string        `env:"XOLO_BASE_URL" envDefault:""`
	XoloAuth                  string        `env:"XOLO_AUTH" envDefault:"api_token"`
	XoloService               string        `env:"XOLO_SERVICE" envDefault:"xolo"`
	XoloAPIToken              string        `env:"XOLO_API_TOKEN" envDefault:""`
	XoloDefaultModel          string        `env:"XOLO_DEFAULT_MODEL" envDefault:""`
	XoloResponseHeaderTimeout time.Duration `env:"XOLO_RESPONSE_HEADER_TIMEOUT" envDefault:"30s"`
	// XoloProvisioningURL, when set, reads what the gateway applies to each
	// model from Xolo's provisioning API, over mutual TLS with the client
	// certificate, key and CA files. XoloProvisioningTenant is the slug of
	// the gateway tenant read in api_token mode; delegated mode reads the
	// tenant of the chat tenant's ID. XoloProfileTTL is how long a read is
	// used.
	XoloProvisioningURL      string        `env:"XOLO_PROVISIONING_URL" envDefault:""`
	XoloProvisioningCertFile string        `env:"XOLO_PROVISIONING_CERT_FILE" envDefault:""`
	XoloProvisioningKeyFile  string        `env:"XOLO_PROVISIONING_KEY_FILE" envDefault:""`
	XoloProvisioningCAFile   string        `env:"XOLO_PROVISIONING_CA_FILE" envDefault:""`
	XoloProvisioningTenant   string        `env:"XOLO_PROVISIONING_TENANT" envDefault:"default"`
	XoloProfileTTL           time.Duration `env:"XOLO_PROFILE_TTL" envDefault:"1m"`
	// RAGService, when set, is the application ID of the binding the chat
	// follows to RAG, so that a member may link a new conversation to one
	// collection they can read. Empty disables the feature. RAG is called
	// with the member's own token, so it needs delegated mode.
	RAGService      string `env:"RAG_SERVICE" envDefault:""`
	MaxMessageBytes int    `env:"MAX_MESSAGE_BYTES" envDefault:"16384"`
	// MaxAttachmentBytes bounds the files attached to one message, all
	// together; MaxDocumentTextBytes bounds the text read from one of them.
	MaxAttachmentBytes   int64 `env:"MAX_ATTACHMENT_BYTES" envDefault:"10485760"`
	MaxDocumentTextBytes int   `env:"MAX_DOCUMENT_TEXT_BYTES" envDefault:"131072"`
	// PseudonymizationEnabled previews what the gateway's pseudonymizer
	// replaces in a message before it is sent, with the models of
	// PseudonymizationEngines kept in PseudonymizationModelsDir: the go-anon
	// CRF models of PseudonymizationLanguages, and the indecis model. It
	// needs the model profiles, which carry the pseudonymizer's
	// configuration.
	PseudonymizationEnabled   bool     `env:"PSEUDONYMIZATION_ENABLED" envDefault:"true"`
	PseudonymizationModelsDir string   `env:"PSEUDONYMIZATION_MODELS_DIR" envDefault:".models"`
	PseudonymizationLanguages []string `env:"PSEUDONYMIZATION_LANGUAGES" envDefault:"fr"`
	PseudonymizationEngines   []string `env:"PSEUDONYMIZATION_ENGINES" envDefault:"crf,indecis"`
}

const (
	// XoloAuthAPIToken authenticates the chat to Xolo with one static token.
	XoloAuthAPIToken = "api_token"
	// XoloAuthDelegated sends each member's access token to the gateway
	// their tenant's service binding names.
	XoloAuthDelegated = "delegated"
)

// ChatEnabled reports whether a Xolo gateway is configured: a static API
// token, or delegated mode, where each tenant's binding is provisioned.
func (c Config) ChatEnabled() bool { return c.XoloAPIToken != "" || c.GatewayDelegated() }

// GatewayDelegated reports whether the chat sends the member's access token
// to the endpoint of the tenant's service binding.
func (c Config) GatewayDelegated() bool { return c.XoloAuth == XoloAuthDelegated }

// RAGEnabled reports whether a member may link a new conversation to a RAG
// collection.
func (c Config) RAGEnabled() bool { return c.RAGService != "" }

// ModelProfilesEnabled reports whether the chat reads what the gateway
// applies to each model from Xolo's provisioning API.
func (c Config) ModelProfilesEnabled() bool { return c.XoloProvisioningURL != "" }

// PseudonymizationPreview reports whether messages are previewed before they
// are sent: enabled, and with the model profiles that carry the gateway's
// configuration.
func (c Config) PseudonymizationPreview() bool {
	return c.PseudonymizationEnabled && c.ModelProfilesEnabled()
}

// AuthRedirectURL is derived from BaseURL rather than configured, so the
// redirect URI registered at the provider can never drift from the public URL
// the application actually serves.
func (c Config) AuthRedirectURL(providerID string) string {
	path := "/oidc/callback"
	switch providerID {
	case "google":
		path = "/oidc/google/callback"
	case "github":
		path = "/oauth/github/callback"
	}
	return strings.TrimSuffix(c.BaseURL, "/") + path
}

func (c Config) GitHubEnabled() bool {
	return strings.TrimSpace(c.AuthGitHubClientID) != "" && strings.TrimSpace(c.AuthGitHubClientSecret) != ""
}

func (c Config) GoogleEnabled() bool {
	return strings.TrimSpace(c.AuthGoogleClientID) != "" && strings.TrimSpace(c.AuthGoogleClientSecret) != ""
}

// PluginsSecretKeyBytes decodes PluginsSecretKey; nil disables plugin secrets.
func (c Config) PluginsSecretKeyBytes() []byte {
	if c.PluginsSecretKey == "" {
		return nil
	}
	key, _ := base64.StdEncoding.DecodeString(c.PluginsSecretKey)
	return key
}

func (c Config) Standalone() bool { return c.DeploymentMode == DeploymentStandalone }

func (c Config) OIDCEnabled() bool {
	return strings.TrimSpace(c.AuthOIDCIssuerURL) != "" && strings.TrimSpace(c.AuthOIDCClientID) != "" && strings.TrimSpace(c.AuthOIDCClientSecret) != ""
}

// TrustedProxyPrefixes parses TrustedProxies. A bare address is a single-host
// prefix. An empty list means the application is exposed directly and
// forwarding headers are never read.
func (c Config) TrustedProxyPrefixes() ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(c.TrustedProxies))
	for _, value := range c.TrustedProxies {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if !strings.Contains(value, "/") {
			addr, err := netip.ParseAddr(value)
			if err != nil {
				return nil, fmt.Errorf("trusted proxy %q must be an IP address or CIDR prefix", value)
			}
			addr = addr.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q must be an IP address or CIDR prefix", value)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

func Load() (Config, error) {
	var cfg Config
	if err := env.ParseWithOptions(&cfg, env.Options{Prefix: Prefix}); err != nil {
		return Config{}, fmt.Errorf("parse environment: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	var errs []error
	if c.DeletionRetention < time.Second || c.DeletionRetention > 3650*24*time.Hour {
		errs = append(errs, errors.New("deletion retention must be between one second and ten years"))
	}
	if c.PurgePollInterval < time.Second || c.PurgePollInterval > time.Hour {
		errs = append(errs, errors.New("purge poll interval must be between one second and one hour"))
	}

	switch c.Environment {
	case Development, Production:
	default:
		errs = append(errs, fmt.Errorf("environment must be %q or %q", Development, Production))
	}
	switch c.DeploymentMode {
	case DeploymentStandalone, DeploymentManaged:
	default:
		errs = append(errs, fmt.Errorf("deployment mode must be %q or %q", DeploymentStandalone, DeploymentManaged))
	}
	if strings.TrimSpace(c.HTTPAddress) == "" {
		errs = append(errs, errors.New("HTTP address must not be empty"))
	}
	if c.ShutdownTimeout <= 0 {
		errs = append(errs, errors.New("shutdown timeout must be positive"))
	}

	databaseURLs := []struct{ name, value string }{
		{"database URL", c.DatabaseURL},
		{"database migration URL", c.DatabaseMigrationURL},
		{"provisioning database URL", c.ProvisioningDatabaseURL},
		{"webhook database URL", c.WebhookDatabaseURL},
	}
	usernames := make(map[string]string, len(databaseURLs))
	for _, item := range databaseURLs {
		parsed, parseErr := validateDatabaseURL(item.name, item.value, c.Environment)
		if parseErr != nil {
			errs = append(errs, parseErr)
			continue
		}
		username := ""
		if parsed.User != nil {
			username = parsed.User.Username()
		}
		if c.Environment == Production {
			if username == "" {
				errs = append(errs, fmt.Errorf("production %s must contain a PostgreSQL username", item.name))
			} else if previous, exists := usernames[username]; exists {
				errs = append(errs, fmt.Errorf("production %s and %s must use distinct PostgreSQL usernames", previous, item.name))
			} else {
				usernames[username] = item.name
			}
		}
	}
	if c.DatabaseMaxConns < 0 {
		errs = append(errs, errors.New("database max connections must be zero (pgx default) or positive"))
	}

	baseURL, err := url.Parse(c.BaseURL)
	if err != nil || !baseURL.IsAbs() || baseURL.Host == "" {
		errs = append(errs, errors.New("base URL must be an absolute http or https URL"))
	} else if baseURL.Scheme != "http" && baseURL.Scheme != "https" {
		errs = append(errs, errors.New("base URL scheme must be http or https"))
	} else {
		if baseURL.User != nil || baseURL.RawQuery != "" || baseURL.Fragment != "" || (baseURL.Path != "" && baseURL.Path != "/") {
			errs = append(errs, errors.New("base URL must not contain credentials, a path, query, or fragment"))
		}
		if _, hostnameErr := tenantdomain.NormalizeHostname(strings.TrimSuffix(baseURL.Hostname(), ".")); hostnameErr != nil {
			errs = append(errs, errors.New("base URL hostname must be a valid ASCII DNS hostname"))
		}
		if c.Environment == Production && baseURL.Scheme != "https" {
			errs = append(errs, errors.New("production base URL must use https"))
		}
	}
	if strings.ContainsRune(c.PluginsDir, 0) || strings.TrimSpace(c.PluginsDir) != c.PluginsDir {
		errs = append(errs, errors.New("plugins directory must not contain NUL or surrounding whitespace"))
	}
	if c.PluginsStartTimeout < time.Second || c.PluginsStartTimeout > 2*time.Minute {
		errs = append(errs, errors.New("plugins start timeout must be between one second and two minutes"))
	}
	if c.PluginsRestartCooldown < time.Second || c.PluginsRestartCooldown > time.Hour {
		errs = append(errs, errors.New("plugins restart cooldown must be between one second and one hour"))
	}
	if c.PluginsSecretKey != "" {
		if key, err := base64.StdEncoding.DecodeString(c.PluginsSecretKey); err != nil || len(key) != 32 {
			errs = append(errs, errors.New("plugins secret key must be standard base64 of exactly 32 bytes"))
		}
	}
	if c.PluginsMemLimit != "" && !validMemLimit(c.PluginsMemLimit) {
		errs = append(errs, errors.New("plugins memory limit must be empty or a GOMEMLIMIT size such as 512MiB, at most 8 EiB"))
	}
	if c.SessionTTL <= 0 {
		errs = append(errs, errors.New("session TTL must be positive"))
	}
	if locales, err := i18n.Load(); err != nil {
		errs = append(errs, err)
	} else if _, ok := locales.Lookup(c.DefaultLocale); !ok {
		errs = append(errs, fmt.Errorf("default locale must be one of %v", locales.Supported()))
	}
	// Zero disables the cache. The upper bound keeps a suspended tenant or a
	// removed hostname from staying reachable for long after provisioning.
	if c.TenantCacheTTL < 0 || c.TenantCacheTTL > time.Minute {
		errs = append(errs, errors.New("tenant cache TTL must not be negative and must be at most one minute"))
	}
	errs = append(errs, validateCredentialPair("GitHub", c.AuthGitHubClientID, c.AuthGitHubClientSecret)...)
	errs = append(errs, validateCredentialPair("Google", c.AuthGoogleClientID, c.AuthGoogleClientSecret)...)

	oidcConfigured := c.AuthOIDCIssuerURL != "" || c.AuthOIDCClientID != "" || c.AuthOIDCClientSecret != ""
	if oidcConfigured {
		if strings.TrimSpace(c.AuthOIDCIssuerURL) == "" || strings.TrimSpace(c.AuthOIDCClientID) == "" || strings.TrimSpace(c.AuthOIDCClientSecret) == "" {
			errs = append(errs, errors.New("OIDC issuer URL, client ID, and client secret must be configured together"))
		} else {
			issuerURL, err := url.Parse(c.AuthOIDCIssuerURL)
			if err != nil || !issuerURL.IsAbs() || issuerURL.Host == "" {
				errs = append(errs, errors.New("OIDC issuer URL must be an absolute http or https URL"))
			} else if issuerURL.Scheme != "http" && issuerURL.Scheme != "https" {
				errs = append(errs, errors.New("OIDC issuer URL scheme must be http or https"))
			} else {
				if issuerURL.User != nil || issuerURL.RawQuery != "" || issuerURL.Fragment != "" {
					errs = append(errs, errors.New("OIDC issuer URL must not contain credentials, a query, or fragment"))
				}
				if c.Environment == Production && issuerURL.Scheme != "https" {
					errs = append(errs, errors.New("production OIDC issuer URL must use https"))
				}
			}
		}
		if !slices.Contains(c.AuthOIDCScopes, "openid") {
			errs = append(errs, errors.New("OIDC scopes must contain openid"))
		}
		if strings.TrimSpace(c.AuthOIDCProviderName) == "" {
			errs = append(errs, errors.New("OIDC provider name must not be empty"))
		}
	}
	if strings.TrimSpace(c.AuthOIDCPlatformPermissionsClaim) == "" || strings.ContainsAny(c.AuthOIDCPlatformPermissionsClaim, " \t\r\n") {
		errs = append(errs, errors.New("OIDC platform permissions claim must be a non-empty claim name without whitespace"))
	}
	if c.DevPlatformAdminEmail != "" {
		email := strings.TrimSpace(c.DevPlatformAdminEmail)
		if c.Environment != Development {
			errs = append(errs, errors.New("development platform admin email is allowed only in development"))
		}
		if email != strings.ToLower(email) || !strings.Contains(email, "@") || len(email) > 320 {
			errs = append(errs, errors.New("development platform admin email must be a normalized email address"))
		}
	}
	if c.Environment == Production && (c.GitHubEnabled() || c.GoogleEnabled()) {
		errs = append(errs, errors.New("production allows only the generic OpenID Connect provider"))
	}
	if c.AuthRequestTTL <= 0 {
		errs = append(errs, errors.New("authorization request TTL must be positive"))
	}
	if c.AuthHandoffTTL <= 0 || c.AuthHandoffTTL > time.Minute {
		errs = append(errs, errors.New("authentication handoff TTL must be positive and at most one minute"))
	}
	if c.AuthDiscoveryTimeout <= 0 || c.AuthDiscoveryTimeout > time.Minute {
		errs = append(errs, errors.New("authentication discovery timeout must be positive and at most one minute"))
	}
	if c.AuthProviderTimeout <= 0 || c.AuthProviderTimeout > time.Minute {
		errs = append(errs, errors.New("authentication provider timeout must be positive and at most one minute"))
	}
	if c.AuthRateLimitPerClient <= 0 {
		errs = append(errs, errors.New("authentication per-client rate limit must be positive"))
	}
	if c.AuthRateLimitGlobal <= 0 || c.AuthRateLimitGlobal < c.AuthRateLimitPerClient {
		errs = append(errs, errors.New("authentication global rate limit must be positive and at least the per-client limit"))
	}
	if _, err := c.TrustedProxyPrefixes(); err != nil {
		errs = append(errs, err)
	}

	if c.ProvisioningRateLimitPerURI <= 0 {
		errs = append(errs, errors.New("provisioning per-URI rate limit must be positive"))
	}
	if c.ProvisioningRateLimitWindow < time.Second || c.ProvisioningRateLimitWindow > time.Minute {
		errs = append(errs, errors.New("provisioning rate-limit window must be between one second and one minute"))
	}
	provisioningEnabled := strings.TrimSpace(c.ProvisioningHTTPAddress) != ""
	for resource, owner := range c.ResourceOwnership {
		if !slices.Contains(resourceTypes, resource) || (owner != "local" && owner != "control_plane") {
			errs = append(errs, errors.New("resource ownership must map a known resource type to local or control_plane"))
		}
		if owner == "control_plane" && !provisioningEnabled {
			errs = append(errs, errors.New("control-plane resource ownership requires the provisioning listener"))
		}
	}
	if c.DeploymentMode == DeploymentManaged && !provisioningEnabled {
		errs = append(errs, errors.New("managed deployment mode requires the external provisioning listener"))
	}
	if provisioningEnabled {
		for name, value := range map[string]string{
			"provisioning TLS certificate file": c.ProvisioningTLSCertFile,
			"provisioning TLS key file":         c.ProvisioningTLSKeyFile,
			"provisioning client CA file":       c.ProvisioningClientCAFile,
		} {
			if strings.TrimSpace(value) == "" {
				errs = append(errs, fmt.Errorf("%s must not be empty when provisioning is enabled", name))
			}
		}
		if len(c.ProvisioningAllowedClientURIs) == 0 {
			errs = append(errs, errors.New("provisioning allowed client URI SANs must not be empty when provisioning is enabled"))
		}
		seen := make(map[string]struct{}, len(c.ProvisioningAllowedClientURIs))
		for _, value := range c.ProvisioningAllowedClientURIs {
			value = strings.TrimSpace(value)
			parsed, err := url.Parse(value)
			if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
				errs = append(errs, fmt.Errorf("provisioning allowed client URI SAN %q must be an absolute URI", value))
				continue
			}
			if _, exists := seen[value]; exists {
				errs = append(errs, fmt.Errorf("provisioning allowed client URI SAN %q is duplicated", value))
			}
			seen[value] = struct{}{}
		}
	}
	if strings.TrimSpace(c.SMTPAddress) == "" {
		errs = append(errs, errors.New("SMTP address must not be empty"))
	}
	// The value is both the SMTP envelope sender and the From address the
	// brand name is attached to, so it must be a bare address.
	if from, err := mail.ParseAddress(c.SMTPFrom); err != nil || from.Name != "" || from.Address != c.SMTPFrom {
		errs = append(errs, errors.New("SMTP from must be a bare email address, such as no-reply@example.com"))
	}
	errs = append(errs, validateCredentialPair("SMTP", c.SMTPUsername, c.SMTPPassword)...)
	// net/smtp refuses PLAIN authentication over an unencrypted connection to
	// a remote host, so without STARTTLS every access email would fail at send
	// time instead of at startup.
	if c.Environment == Production && strings.TrimSpace(c.SMTPUsername) != "" && !c.SMTPStartTLS {
		errs = append(errs, errors.New("production SMTP authentication requires STARTTLS"))
	}
	if c.WorkerPollInterval <= 0 || c.WorkerPollInterval > time.Minute {
		errs = append(errs, errors.New("worker poll interval must be positive and at most one minute"))
	}
	if c.WorkerLease <= 0 || c.WorkerLease > 10*time.Minute {
		errs = append(errs, errors.New("worker lease must be positive and at most ten minutes"))
	}
	if c.WorkerMaxAttempts <= 0 || c.WorkerMaxAttempts > 100 {
		errs = append(errs, errors.New("worker max attempts must be between 1 and 100"))
	}
	if c.AccessEmailRetention <= 0 {
		errs = append(errs, errors.New("access email retention must be positive"))
	}
	if c.OrphanPrincipalRetention <= 0 {
		errs = append(errs, errors.New("orphan principal retention must be positive"))
	}

	if c.WebhookPollInterval <= 0 || c.WebhookPollInterval > time.Minute {
		errs = append(errs, errors.New("webhook poll interval must be positive and at most one minute"))
	}
	if c.WebhookTimeout <= 0 || c.WebhookTimeout > time.Minute {
		errs = append(errs, errors.New("webhook timeout must be positive and at most one minute"))
	}
	if c.WebhookLease <= c.WebhookTimeout || c.WebhookLease > 10*time.Minute {
		errs = append(errs, errors.New("webhook lease must exceed the timeout and be at most ten minutes"))
	}
	if c.WebhookMaxAttempts < 1 || c.WebhookMaxAttempts > 100 {
		errs = append(errs, errors.New("webhook max attempts must be between 1 and 100"))
	}
	if c.WebhookDeliveryLifetime <= c.WebhookLease || c.WebhookDeliveryRetention <= 0 || c.ChangeAuditRetention <= 0 || c.ChangePublicationRetention <= 0 {
		errs = append(errs, errors.New("webhook lifetime must exceed its lease and retention durations must be positive"))
	}
	if strings.TrimSpace(c.WebhookCAFile) != c.WebhookCAFile || strings.ContainsAny(c.WebhookCAFile, "\r\n\x00") {
		errs = append(errs, errors.New("webhook CA file must be empty or a valid path"))
	}
	errs = append(errs, c.validateBrand()...)
	errs = append(errs, c.validateChat()...)
	return errors.Join(errs...)
}

// validateChat checks the gateway settings. The base URL is required once a
// token enables the chat, and production reaches the gateway over HTTPS only.
// delegated mode takes every gateway endpoint from provisioning and every
// token from the generic OIDC provider, the only one that issues the token
// the gateway trusts.
func (c Config) validateChat() []error {
	var errs []error
	switch c.XoloAuth {
	case XoloAuthAPIToken:
	case XoloAuthDelegated:
		if c.XoloAPIToken != "" || c.XoloBaseURL != "" {
			errs = append(errs, errors.New("chat gateway delegated authentication requires an empty API token and base URL: each tenant's binding is provisioned"))
		}
		if !c.OIDCEnabled() || c.GitHubEnabled() || c.GoogleEnabled() {
			errs = append(errs, errors.New("chat gateway delegated authentication requires the generic OIDC provider as the only identity provider"))
		}
		if c.Standalone() {
			errs = append(errs, errors.New("chat gateway delegated authentication requires the managed deployment mode, where the control plane provisions each tenant's binding"))
		}
	default:
		errs = append(errs, fmt.Errorf("chat gateway authentication must be %q or %q", XoloAuthAPIToken, XoloAuthDelegated))
	}
	if !applicationIDPattern.MatchString(c.XoloService) {
		errs = append(errs, errors.New("chat gateway service must be an application ID: a lowercase letter followed by at most 15 lowercase letters or digits"))
	}
	if c.RAGService != "" {
		switch {
		case !applicationIDPattern.MatchString(c.RAGService):
			errs = append(errs, errors.New("chat RAG service must be empty or an application ID: a lowercase letter followed by at most 15 lowercase letters or digits"))
		case c.RAGService == c.XoloService:
			errs = append(errs, errors.New("chat RAG service must differ from the gateway service"))
		}
		if !c.GatewayDelegated() {
			errs = append(errs, errors.New("chat RAG service requires the delegated gateway authentication, which keeps the member's access token"))
		}
	}
	if strings.ContainsFunc(c.XoloAPIToken, invalidTokenRune) {
		errs = append(errs, errors.New("chat gateway API token must be empty or contain no whitespace or control characters"))
	}
	if c.XoloBaseURL != "" || c.XoloAPIToken != "" {
		gateway, err := url.Parse(c.XoloBaseURL)
		switch {
		case err != nil || !gateway.IsAbs() || gateway.Host == "" || (gateway.Scheme != "http" && gateway.Scheme != "https"):
			errs = append(errs, errors.New("chat gateway base URL must be an absolute http or https URL when the chat is enabled"))
		case gateway.User != nil || gateway.RawQuery != "" || gateway.Fragment != "":
			errs = append(errs, errors.New("chat gateway base URL must not contain credentials, a query, or a fragment"))
		case c.Environment == Production && gateway.Scheme != "https":
			errs = append(errs, errors.New("production chat gateway base URL must use https"))
		}
	}
	if len(c.XoloDefaultModel) > 200 || strings.ContainsFunc(c.XoloDefaultModel, invalidTokenRune) {
		errs = append(errs, errors.New("chat gateway default model must be empty or an identifier of at most 200 bytes without whitespace"))
	}
	if c.XoloResponseHeaderTimeout < time.Second || c.XoloResponseHeaderTimeout > 5*time.Minute {
		errs = append(errs, errors.New("chat gateway response header timeout must be between one second and five minutes"))
	}
	errs = append(errs, c.validateModelProfiles()...)
	errs = append(errs, c.validatePseudonymization()...)
	if c.MaxMessageBytes < 1024 || c.MaxMessageBytes > 65536 {
		errs = append(errs, errors.New("max message bytes must be between 1024 and 65536"))
	}
	if c.MaxAttachmentBytes < 65536 || c.MaxAttachmentBytes > 52428800 {
		errs = append(errs, errors.New("max attachment bytes must be between 65536 and 52428800"))
	}
	if c.MaxDocumentTextBytes < 4096 || c.MaxDocumentTextBytes > 1048576 {
		errs = append(errs, errors.New("max document text bytes must be between 4096 and 1048576"))
	}
	return errs
}

// validateModelProfiles checks the provisioning API settings: an https URL
// and the three PEM files, all set together and only for an enabled chat.
// The files themselves are read when the server starts.
func (c Config) validateModelProfiles() []error {
	var errs []error
	files := []string{c.XoloProvisioningCertFile, c.XoloProvisioningKeyFile, c.XoloProvisioningCAFile}
	if !c.ModelProfilesEnabled() {
		if slices.ContainsFunc(files, func(file string) bool { return file != "" }) {
			errs = append(errs, errors.New("chat gateway provisioning files require the provisioning URL"))
		}
	} else {
		provisioning, err := url.Parse(c.XoloProvisioningURL)
		switch {
		case !c.ChatEnabled():
			errs = append(errs, errors.New("chat gateway provisioning URL requires the chat to be enabled"))
		case err != nil || provisioning.Scheme != "https" || provisioning.Host == "" || provisioning.User != nil || provisioning.RawQuery != "" || provisioning.Fragment != "":
			errs = append(errs, errors.New("chat gateway provisioning URL must be an absolute https URL without credentials, a query, or a fragment"))
		}
		for _, file := range files {
			if strings.TrimSpace(file) == "" || strings.TrimSpace(file) != file || strings.ContainsAny(file, "\r\n\x00") {
				errs = append(errs, errors.New("chat gateway provisioning certificate, key and CA files must be valid paths"))
				break
			}
		}
	}
	if !xoloTenantPattern.MatchString(c.XoloProvisioningTenant) {
		errs = append(errs, errors.New("chat gateway provisioning tenant must be a slug of 1 to 63 lowercase letters, digits or hyphens"))
	}
	if c.XoloProfileTTL < 5*time.Second || c.XoloProfileTTL > time.Hour {
		errs = append(errs, errors.New("chat gateway profile time to live must be between five seconds and one hour"))
	}
	return errs
}

var xoloTenantPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// pseudonymizationLanguages are the languages go-anon publishes models for.
var pseudonymizationLanguages = []string{"fr", "en", "es"}

// pseudonymizationEngines are the detection engines of Xolo's pseudonymizer.
var pseudonymizationEngines = []string{"crf", "indecis"}

// validatePseudonymization checks the models directory, a path, the
// languages, one to three distinct ones among those go-anon publishes, and
// the engines, one or two distinct ones among the pseudonymizer's.
func (c Config) validatePseudonymization() []error {
	var errs []error
	dir := c.PseudonymizationModelsDir
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(dir) != dir || strings.ContainsAny(dir, "\r\n\x00") {
		errs = append(errs, errors.New("pseudonymization models directory must be a valid path"))
	}
	seen := map[string]bool{}
	for _, language := range c.PseudonymizationLanguages {
		if !slices.Contains(pseudonymizationLanguages, language) || seen[language] {
			errs = append(errs, errors.New("pseudonymization languages must be distinct among fr, en and es"))
			break
		}
		seen[language] = true
	}
	if len(c.PseudonymizationLanguages) == 0 {
		errs = append(errs, errors.New("pseudonymization languages must name at least one of fr, en and es"))
	}
	seen = map[string]bool{}
	for _, engine := range c.PseudonymizationEngines {
		if !slices.Contains(pseudonymizationEngines, engine) || seen[engine] {
			errs = append(errs, errors.New("pseudonymization engines must be distinct among crf and indecis"))
			break
		}
		seen[engine] = true
	}
	if len(c.PseudonymizationEngines) == 0 {
		errs = append(errs, errors.New("pseudonymization engines must name at least one of crf and indecis"))
	}
	return errs
}

// applicationIDPattern matches an App Covenant application ID.
var applicationIDPattern = regexp.MustCompile(`^[a-z][a-z0-9]{0,15}$`)

func invalidTokenRune(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

// validateBrand checks the brand values and paths. The brand files themselves
// are read and validated by the HTTP adapter when the server starts.
func (c Config) validateBrand() []error {
	var errs []error
	if !validBrandText(c.BrandName, 1, 40) {
		errs = append(errs, errors.New("brand name must be 1 to 40 characters without surrounding spaces or control characters"))
	}
	if !validBrandText(c.BrandTagline, 0, 60) {
		errs = append(errs, errors.New("brand tagline must be at most 60 characters without surrounding spaces or control characters"))
	}
	for _, path := range []struct{ name, value string }{
		{"brand logo file", c.BrandLogoFile},
		{"brand favicon file", c.BrandFaviconFile},
		{"brand stylesheet file", c.BrandStylesheetFile},
		{"brand assets directory", c.BrandAssetsDir},
	} {
		if strings.TrimSpace(path.value) != path.value || strings.ContainsAny(path.value, "\r\n\x00") {
			errs = append(errs, fmt.Errorf("%s must be empty or a valid path", path.name))
		}
	}
	source, err := url.Parse(c.SourceURL)
	if err != nil || source.Scheme != "https" || source.Host == "" || source.User != nil || source.Fragment != "" {
		errs = append(errs, errors.New("source URL must be an absolute https URL without credentials or fragment"))
	}
	if c.ConsoleURL != "" {
		console, err := url.Parse(c.ConsoleURL)
		switch {
		case len(c.ConsoleURL) > maxConsoleURLLength:
			errs = append(errs, fmt.Errorf("console URL must be at most %d characters", maxConsoleURLLength))
		case err != nil || !console.IsAbs() || console.Host == "" || (console.Scheme != "http" && console.Scheme != "https"):
			errs = append(errs, errors.New("console URL must be an absolute http or https URL"))
		case console.User != nil || console.RawQuery != "" || console.ForceQuery || console.Fragment != "" || strings.Contains(c.ConsoleURL, "#"):
			errs = append(errs, errors.New("console URL must not contain credentials, a query or a fragment"))
		case c.Environment == Production && console.Scheme != "https":
			errs = append(errs, errors.New("production console URL must use https"))
		}
	}
	if !validBrandText(c.ConsoleName, 1, 40) {
		errs = append(errs, errors.New("console name must be 1 to 40 characters without surrounding spaces or control characters"))
	}
	return errs
}

// maxConsoleURLLength bounds the console link the sidebar renders.
const maxConsoleURLLength = 2048

func validBrandText(value string, minimum, maximum int) bool {
	length := utf8.RuneCountInString(value)
	if length < minimum || length > maximum || strings.TrimSpace(value) != value {
		return false
	}
	return !strings.ContainsFunc(value, unicode.IsControl)
}

func validateDatabaseURL(name, value string, environment Environment) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("%s must be an absolute PostgreSQL URL", name)
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return nil, fmt.Errorf("%s scheme must be postgres or postgresql", name)
	}
	if environment == Production && parsed.Query().Get("sslmode") != "verify-full" {
		return nil, fmt.Errorf("production %s must set sslmode=verify-full", name)
	}
	return parsed, nil
}

func validateCredentialPair(name, clientID, clientSecret string) []error {
	if clientID == "" && clientSecret == "" {
		return nil
	}
	idSet := strings.TrimSpace(clientID) != ""
	secretSet := strings.TrimSpace(clientSecret) != ""
	if idSet && secretSet {
		return nil
	}
	return []error{fmt.Errorf("%s client ID and client secret must be configured together", name)}
}

// validMemLimit accepts a GOMEMLIMIT size that the Go runtime of a plugin can
// parse: a byte count with an optional binary unit, within an int64.
func validMemLimit(value string) bool {
	match := pluginsMemLimitPattern.FindStringSubmatch(value)
	if match == nil {
		return false
	}
	number, err := strconv.ParseInt(strings.TrimSuffix(value, match[1]), 10, 64)
	if err != nil {
		return false
	}
	shift := map[string]uint{"": 0, "B": 0, "KiB": 10, "MiB": 20, "GiB": 30, "TiB": 40}[match[1]]
	return number <= math.MaxInt64>>shift
}
