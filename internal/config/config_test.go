package config

import (
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

var authEnvironmentKeys = []string{
	"AUTH_GITHUB_CLIENT_ID",
	"AUTH_GITHUB_CLIENT_SECRET",
	"AUTH_GOOGLE_CLIENT_ID",
	"AUTH_GOOGLE_CLIENT_SECRET",
	"AUTH_OIDC_ISSUER_URL",
	"AUTH_OIDC_CLIENT_ID",
	"AUTH_OIDC_CLIENT_SECRET",
	"AUTH_OIDC_SCOPES",
	"AUTH_OIDC_PROVIDER_NAME",
	"AUTH_REQUEST_TTL",
	"AUTH_HANDOFF_TTL",
	"AUTH_DISCOVERY_TIMEOUT",
	"AUTH_PROVIDER_TIMEOUT",
	"AUTH_RATE_LIMIT_PER_CLIENT",
	"AUTH_RATE_LIMIT_GLOBAL",
	"TRUSTED_PROXIES",
	"PROVISIONING_RATE_LIMIT_PER_URI",
	"PROVISIONING_RATE_LIMIT_WINDOW",
}

func TestWebhookConfigurationBounds(t *testing.T) {
	for name, value := range map[string]string{
		"WEBHOOK_POLL_INTERVAL": "0s", "WEBHOOK_TIMEOUT": "61s", "WEBHOOK_LEASE": "10s",
		"WEBHOOK_MAX_ATTEMPTS": "101", "WEBHOOK_DELIVERY_LIFETIME": "30s", "WEBHOOK_DELIVERY_RETENTION": "0s",
		"CHANGE_AUDIT_RETENTION": "0s", "CHANGE_PUBLICATION_RETENTION": "0s", "WEBHOOK_CA_FILE": " bad.pem ",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(Prefix+name, value)
			if _, err := Load(); err == nil {
				t.Fatal("invalid webhook setting accepted")
			}
		})
	}
}

func clearAuthEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range authEnvironmentKeys {
		t.Setenv(Prefix+key, "")
	}
}

func TestLoadDefaultsAllowNoProvider(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"ENVIRONMENT", "")
	t.Setenv(Prefix+"HTTP_ADDRESS", "")
	t.Setenv(Prefix+"DATABASE_URL", "")
	t.Setenv(Prefix+"DATABASE_MIGRATION_URL", "")
	t.Setenv(Prefix+"PROVISIONING_DATABASE_URL", "")
	t.Setenv(Prefix+"DATABASE_MAX_CONNS", "")
	t.Setenv(Prefix+"DATABASE_AUTO_MIGRATE", "")
	t.Setenv(Prefix+"LOG_LEVEL", "")
	t.Setenv(Prefix+"SHUTDOWN_TIMEOUT", "")
	t.Setenv(Prefix+"BASE_URL", "")
	t.Setenv(Prefix+"SESSION_TTL", "")
	t.Setenv(Prefix+"DEFAULT_LOCALE", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Environment != Development || cfg.DeploymentMode != DeploymentStandalone || cfg.HTTPAddress != ":8080" {
		t.Errorf("unexpected runtime defaults: %+v", cfg)
	}
	if cfg.LogLevel != slog.LevelInfo || cfg.ShutdownTimeout != 10*time.Second {
		t.Errorf("unexpected logging defaults: %+v", cfg)
	}
	if cfg.DatabaseMaxConns != 0 || !cfg.Automigrate {
		t.Errorf("unexpected database defaults: %+v", cfg)
	}
	if cfg.BaseURL != "http://localhost:8080" || cfg.SessionTTL != 336*time.Hour || cfg.DefaultLocale != "fr" {
		t.Errorf("unexpected HTTP/session defaults: %+v", cfg)
	}
	if cfg.GitHubEnabled() || cfg.GoogleEnabled() || cfg.OIDCEnabled() {
		t.Errorf("no provider should be enabled by default: %+v", cfg)
	}
	if cfg.AuthRequestTTL != 10*time.Minute || cfg.AuthHandoffTTL != time.Minute || cfg.AuthDiscoveryTimeout != 10*time.Second || cfg.AuthProviderTimeout != 15*time.Second {
		t.Errorf("unexpected auth defaults: %+v", cfg)
	}
	if cfg.ProvisioningRateLimitPerURI != 600 || cfg.ProvisioningRateLimitWindow != time.Minute {
		t.Error("unexpected provisioning rate-limit defaults")
	}
	if cfg.AuthRateLimitPerClient != 30 || cfg.AuthRateLimitGlobal != 6000 {
		t.Errorf("unexpected auth rate-limit defaults: %+v", cfg)
	}
	if !slices.Equal(cfg.AuthOIDCScopes, []string{"openid", "profile", "email"}) || cfg.AuthOIDCProviderName != "OpenID Connect" {
		t.Errorf("unexpected generic OIDC defaults: %+v", cfg)
	}
}

func TestPluginsConfigurationDefaults(t *testing.T) {
	clearAuthEnvironment(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PluginsDir != "" || cfg.PluginsStartTimeout != 10*time.Second || cfg.PluginsRestartCooldown != 30*time.Second || cfg.PluginsMemLimit != "" {
		t.Fatalf("plugins defaults = %q %s %s %q", cfg.PluginsDir, cfg.PluginsStartTimeout, cfg.PluginsRestartCooldown, cfg.PluginsMemLimit)
	}
}

// The environment cannot carry NUL, but Validate also guards a Config built
// in code.
func TestPluginsDirectoryRejectsNUL(t *testing.T) {
	clearAuthEnvironment(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.PluginsDir = "/opt/\x00plugins"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "plugins directory") {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestPluginsSecretKeyBytes(t *testing.T) {
	if key := (Config{}).PluginsSecretKeyBytes(); key != nil {
		t.Fatalf("empty key = %v", key)
	}
	if key := (Config{PluginsSecretKey: "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="}).PluginsSecretKeyBytes(); len(key) != 32 || key[0] != 1 {
		t.Fatalf("decoded key = %v", key)
	}
}

func TestPluginsConfigurationBounds(t *testing.T) {
	for _, tt := range []struct {
		key, value string
		valid      bool
	}{
		{"PLUGINS_DIR", "/opt/plugins", true},
		{"PLUGINS_DIR", " /opt/plugins", false},
		{"PLUGINS_START_TIMEOUT", "1s", true},
		{"PLUGINS_START_TIMEOUT", "2m", true},
		{"PLUGINS_START_TIMEOUT", "999ms", false},
		{"PLUGINS_START_TIMEOUT", "2m1s", false},
		{"PLUGINS_RESTART_COOLDOWN", "1s", true},
		{"PLUGINS_RESTART_COOLDOWN", "1h", true},
		{"PLUGINS_RESTART_COOLDOWN", "0s", false},
		{"PLUGINS_RESTART_COOLDOWN", "1h1s", false},
		{"PLUGINS_MEM_LIMIT", "512MiB", true},
		{"PLUGINS_MEM_LIMIT", "1GiB", true},
		{"PLUGINS_MEM_LIMIT", "1024", true},
		{"PLUGINS_MEM_LIMIT", "10B", true},
		{"PLUGINS_MEM_LIMIT", "0", false},
		{"PLUGINS_MEM_LIMIT", "01MiB", false},
		{"PLUGINS_MEM_LIMIT", "512MB", false},
		{"PLUGINS_MEM_LIMIT", "1.5GiB", false},
		{"PLUGINS_MEM_LIMIT", "512 MiB", false},
		{"PLUGINS_SECRET_KEY", "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=", true},
		{"PLUGINS_SECRET_KEY", "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQ==", false},
		{"PLUGINS_SECRET_KEY", "-_v7-_v7-_v7-_v7-_v7-_v7-_v7-_v7-_v7-_v7-_s=", false},
		{"PLUGINS_SECRET_KEY", "not base64", false},
		{"PLUGINS_MEM_LIMIT", "8388607TiB", true},
		{"PLUGINS_MEM_LIMIT", "8388608TiB", false},
		{"PLUGINS_MEM_LIMIT", "9223372036854775808", false},
	} {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			clearAuthEnvironment(t)
			t.Setenv(Prefix+tt.key, tt.value)
			_, err := Load()
			if tt.valid && err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if !tt.valid && (err == nil || !strings.Contains(err.Error(), "plugins")) {
				t.Fatalf("Load() error = %v, want a plugins validation error", err)
			}
		})
	}
}

func TestLoadProviderCombinations(t *testing.T) {
	tests := []struct {
		name       string
		values     map[string]string
		wantGitHub bool
		wantGoogle bool
		wantOIDC   bool
	}{
		{name: "none"},
		{name: "GitHub only", values: map[string]string{
			"AUTH_GITHUB_CLIENT_ID": "github-id", "AUTH_GITHUB_CLIENT_SECRET": "github-secret",
		}, wantGitHub: true},
		{name: "Google only", values: map[string]string{
			"AUTH_GOOGLE_CLIENT_ID": "google-id", "AUTH_GOOGLE_CLIENT_SECRET": "google-secret",
		}, wantGoogle: true},
		{name: "OIDC only", values: map[string]string{
			"AUTH_OIDC_ISSUER_URL": "https://idp.example.com", "AUTH_OIDC_CLIENT_ID": "oidc-id", "AUTH_OIDC_CLIENT_SECRET": "oidc-secret",
		}, wantOIDC: true},
		{name: "all", values: map[string]string{
			"AUTH_GITHUB_CLIENT_ID": "github-id", "AUTH_GITHUB_CLIENT_SECRET": "github-secret",
			"AUTH_GOOGLE_CLIENT_ID": "google-id", "AUTH_GOOGLE_CLIENT_SECRET": "google-secret",
			"AUTH_OIDC_ISSUER_URL": "https://idp.example.com", "AUTH_OIDC_CLIENT_ID": "oidc-id", "AUTH_OIDC_CLIENT_SECRET": "oidc-secret",
		}, wantGitHub: true, wantGoogle: true, wantOIDC: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearAuthEnvironment(t)
			for key, value := range tt.values {
				t.Setenv(Prefix+key, value)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.GitHubEnabled() != tt.wantGitHub || cfg.GoogleEnabled() != tt.wantGoogle || cfg.OIDCEnabled() != tt.wantOIDC {
				t.Errorf("enabled providers = GitHub %v, Google %v, OIDC %v", cfg.GitHubEnabled(), cfg.GoogleEnabled(), cfg.OIDCEnabled())
			}
		})
	}
}

func TestLoadRejectsPartialProviderConfiguration(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{name: "GitHub ID only", key: "AUTH_GITHUB_CLIENT_ID", value: "github-id"},
		{name: "GitHub secret only", key: "AUTH_GITHUB_CLIENT_SECRET", value: "github-secret"},
		{name: "Google ID only", key: "AUTH_GOOGLE_CLIENT_ID", value: "google-id"},
		{name: "Google secret only", key: "AUTH_GOOGLE_CLIENT_SECRET", value: "google-secret"},
		{name: "OIDC issuer only", key: "AUTH_OIDC_ISSUER_URL", value: "https://idp.example.com"},
		{name: "OIDC ID only", key: "AUTH_OIDC_CLIENT_ID", value: "oidc-id"},
		{name: "OIDC secret only", key: "AUTH_OIDC_CLIENT_SECRET", value: "oidc-secret"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearAuthEnvironment(t)
			t.Setenv(Prefix+tt.key, tt.value)
			if _, err := Load(); err == nil {
				t.Fatal("Load() error = nil, want partial-pair validation error")
			}
		})
	}
}

func TestLoadOverrides(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"ENVIRONMENT", "production")
	t.Setenv(Prefix+"HTTP_ADDRESS", "127.0.0.1:9000")
	t.Setenv(Prefix+"DATABASE_URL", "postgresql://user:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"DATABASE_MIGRATION_URL", "postgresql://owner:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"PROVISIONING_DATABASE_URL", "postgresql://provisioner:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"WEBHOOK_DATABASE_URL", "postgres://webhook:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"DATABASE_MAX_CONNS", "16")
	t.Setenv(Prefix+"DATABASE_AUTO_MIGRATE", "false")
	t.Setenv(Prefix+"LOG_LEVEL", "debug")
	t.Setenv(Prefix+"SHUTDOWN_TIMEOUT", "25s")
	t.Setenv(Prefix+"BASE_URL", "https://app.example.com/")
	t.Setenv(Prefix+"SESSION_TTL", "24h")
	t.Setenv(Prefix+"DEFAULT_LOCALE", "es")
	t.Setenv(Prefix+"AUTH_OIDC_ISSUER_URL", "https://accounts.example.com")
	t.Setenv(Prefix+"AUTH_OIDC_CLIENT_ID", "client-id")
	t.Setenv(Prefix+"AUTH_OIDC_CLIENT_SECRET", "client-secret")
	t.Setenv(Prefix+"AUTH_OIDC_SCOPES", "openid,email")
	t.Setenv(Prefix+"AUTH_OIDC_PROVIDER_NAME", "Example SSO")
	t.Setenv(Prefix+"AUTH_REQUEST_TTL", "2m")
	t.Setenv(Prefix+"AUTH_HANDOFF_TTL", "30s")
	t.Setenv(Prefix+"AUTH_DISCOVERY_TIMEOUT", "3s")
	t.Setenv(Prefix+"AUTH_PROVIDER_TIMEOUT", "4s")
	t.Setenv(Prefix+"AUTH_RATE_LIMIT_PER_CLIENT", "12")
	t.Setenv(Prefix+"AUTH_RATE_LIMIT_GLOBAL", "1200")
	t.Setenv(Prefix+"PROVISIONING_RATE_LIMIT_PER_URI", "10")
	t.Setenv(Prefix+"PROVISIONING_RATE_LIMIT_WINDOW", "2s")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ProvisioningRateLimitPerURI != 10 || cfg.ProvisioningRateLimitWindow != 2*time.Second {
		t.Error("provisioning rate-limit overrides were not loaded")
	}
	if cfg.DefaultLocale != "es" {
		t.Errorf("default locale=%q", cfg.DefaultLocale)
	}
	if cfg.Environment != Production || cfg.HTTPAddress != "127.0.0.1:9000" || cfg.Automigrate {
		t.Fatalf("unexpected runtime config: %+v", cfg)
	}
	if cfg.LogLevel != slog.LevelDebug || cfg.ShutdownTimeout != 25*time.Second || cfg.DatabaseMaxConns != 16 {
		t.Fatalf("unexpected operational config: %+v", cfg)
	}
	if cfg.AuthOIDCIssuerURL != "https://accounts.example.com" || cfg.AuthOIDCProviderName != "Example SSO" {
		t.Fatalf("unexpected provider config: %+v", cfg)
	}
	if !slices.Equal(cfg.AuthOIDCScopes, []string{"openid", "email"}) || cfg.AuthRequestTTL != 2*time.Minute || cfg.AuthHandoffTTL != 30*time.Second || cfg.AuthDiscoveryTimeout != 3*time.Second || cfg.AuthProviderTimeout != 4*time.Second || cfg.AuthRateLimitPerClient != 12 || cfg.AuthRateLimitGlobal != 1200 {
		t.Fatalf("unexpected auth config: %+v", cfg)
	}
}

func TestAuthRedirectURL(t *testing.T) {
	want := map[string]string{"oidc": "/oidc/callback", "google": "/oidc/google/callback", "github": "/oauth/github/callback"}
	for provider, path := range want {
		for _, baseURL := range []string{"https://app.example.com", "https://app.example.com/"} {
			if got := (Config{BaseURL: baseURL}).AuthRedirectURL(provider); got != "https://app.example.com"+path {
				t.Errorf("AuthRedirectURL(%q) = %q", provider, got)
			}
		}
	}
}

func TestLegacyOIDCVariablesAreIgnored(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"OIDC_ISSUER_URL", "https://legacy.example.com")
	t.Setenv(Prefix+"OIDC_CLIENT_ID", "legacy-id")
	t.Setenv(Prefix+"OIDC_CLIENT_SECRET", "legacy-secret")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.OIDCEnabled() {
		t.Fatal("legacy CHAT_OIDC_* variables must not enable a provider")
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name   string
		values map[string]string
	}{
		{name: "environment", values: map[string]string{"ENVIRONMENT": "staging"}},
		{name: "database scheme", values: map[string]string{"DATABASE_URL": "mysql://localhost/app"}},
		{name: "shutdown timeout", values: map[string]string{"SHUTDOWN_TIMEOUT": "0s"}},
		{name: "database max conns", values: map[string]string{"DATABASE_MAX_CONNS": "-1"}},
		{name: "base URL relative", values: map[string]string{"BASE_URL": "/app"}},
		{name: "base URL path", values: map[string]string{"BASE_URL": "https://app.example.com/app"}},
		{name: "base URL IP address", values: map[string]string{"BASE_URL": "http://127.0.0.1:8080"}},
		{name: "base URL non-ASCII hostname", values: map[string]string{"BASE_URL": "https://auth.exämple.com"}},
		{name: "session TTL", values: map[string]string{"SESSION_TTL": "0s"}},
		{name: "unsupported default locale", values: map[string]string{"DEFAULT_LOCALE": "de"}},
		{name: "non-canonical default locale", values: map[string]string{"DEFAULT_LOCALE": "FR"}},
		{name: "OIDC issuer relative", values: map[string]string{
			"AUTH_OIDC_ISSUER_URL": "/issuer", "AUTH_OIDC_CLIENT_ID": "id", "AUTH_OIDC_CLIENT_SECRET": "secret",
		}},
		{name: "OIDC scopes", values: map[string]string{
			"AUTH_OIDC_ISSUER_URL": "https://idp.example.com", "AUTH_OIDC_CLIENT_ID": "id", "AUTH_OIDC_CLIENT_SECRET": "secret", "AUTH_OIDC_SCOPES": "profile,email",
		}},
		{name: "OIDC provider name", values: map[string]string{
			"AUTH_OIDC_ISSUER_URL": "https://idp.example.com", "AUTH_OIDC_CLIENT_ID": "id", "AUTH_OIDC_CLIENT_SECRET": "secret", "AUTH_OIDC_PROVIDER_NAME": " ",
		}},
		{name: "request TTL", values: map[string]string{"AUTH_REQUEST_TTL": "0s"}},
		{name: "handoff TTL", values: map[string]string{"AUTH_HANDOFF_TTL": "0s"}},
		{name: "excessive handoff TTL", values: map[string]string{"AUTH_HANDOFF_TTL": "61s"}},
		{name: "discovery timeout", values: map[string]string{"AUTH_DISCOVERY_TIMEOUT": "-1s"}},
		{name: "excessive discovery timeout", values: map[string]string{"AUTH_DISCOVERY_TIMEOUT": "61s"}},
		{name: "provider timeout", values: map[string]string{"AUTH_PROVIDER_TIMEOUT": "0s"}},
		{name: "excessive provider timeout", values: map[string]string{"AUTH_PROVIDER_TIMEOUT": "61s"}},
		{name: "per-client rate limit", values: map[string]string{"AUTH_RATE_LIMIT_PER_CLIENT": "0"}},
		{name: "global below per-client rate limit", values: map[string]string{"AUTH_RATE_LIMIT_PER_CLIENT": "10", "AUTH_RATE_LIMIT_GLOBAL": "9"}},
		{name: "provisioning rate zero budget", values: map[string]string{"PROVISIONING_RATE_LIMIT_PER_URI": "0"}},
		{name: "provisioning rate negative budget", values: map[string]string{"PROVISIONING_RATE_LIMIT_PER_URI": "-1"}},
		{name: "provisioning rate invalid budget", values: map[string]string{"PROVISIONING_RATE_LIMIT_PER_URI": "oops"}},
		{name: "provisioning rate zero window", values: map[string]string{"PROVISIONING_RATE_LIMIT_WINDOW": "0s"}},
		{name: "provisioning rate negative window", values: map[string]string{"PROVISIONING_RATE_LIMIT_WINDOW": "-1s"}},
		{name: "provisioning rate short window", values: map[string]string{"PROVISIONING_RATE_LIMIT_WINDOW": "999ms"}},
		{name: "provisioning rate long window", values: map[string]string{"PROVISIONING_RATE_LIMIT_WINDOW": "61s"}},
		{name: "provisioning rate invalid window", values: map[string]string{"PROVISIONING_RATE_LIMIT_WINDOW": "oops"}},
		{name: "trusted proxy hostname", values: map[string]string{"TRUSTED_PROXIES": "proxy.internal"}},
		{name: "trusted proxy prefix", values: map[string]string{"TRUSTED_PROXIES": "10.0.0.0/33"}},
		{name: "SMTP from without domain", values: map[string]string{"SMTP_FROM": "no-reply"}},
		{name: "SMTP from with display name", values: map[string]string{"SMTP_FROM": "Chat <no-reply@example.com>"}},
		{name: "SMTP from with two addresses", values: map[string]string{"SMTP_FROM": "a@example.com, b@example.com"}},
		{name: "SMTP from with surrounding spaces", values: map[string]string{"SMTP_FROM": " no-reply@example.com"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearAuthEnvironment(t)
			for key, value := range tt.values {
				t.Setenv(Prefix+key, value)
			}
			if _, err := Load(); err == nil {
				t.Fatal("Load() error = nil, want validation error")
			} else if strings.TrimSpace(err.Error()) == "" {
				t.Fatal("validation error is empty")
			}
		})
	}
}

func TestLoadRejectsInsecureProductionTransport(t *testing.T) {
	tests := []struct {
		name   string
		values map[string]string
	}{
		{name: "HTTP base URL", values: map[string]string{"BASE_URL": "http://app.example.com"}},
		{name: "disabled database TLS", values: map[string]string{"DATABASE_URL": "postgres://user:pass@db.example/app?sslmode=disable"}},
		{name: "unencrypted OIDC issuer", values: map[string]string{
			"AUTH_OIDC_ISSUER_URL": "http://idp.example.com", "AUTH_OIDC_CLIENT_ID": "id", "AUTH_OIDC_CLIENT_SECRET": "secret",
		}},
		{name: "SMTP authentication without STARTTLS", values: map[string]string{
			"SMTP_USERNAME": "mailer", "SMTP_PASSWORD": "secret", "SMTP_STARTTLS": "false",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearAuthEnvironment(t)
			t.Setenv(Prefix+"ENVIRONMENT", "production")
			t.Setenv(Prefix+"BASE_URL", "https://app.example.com")
			t.Setenv(Prefix+"DATABASE_URL", "postgres://user:pass@db.example/app?sslmode=verify-full")
			t.Setenv(Prefix+"DATABASE_MIGRATION_URL", "postgres://owner:pass@db.example/app?sslmode=verify-full")
			t.Setenv(Prefix+"PROVISIONING_DATABASE_URL", "postgres://provisioner:pass@db.example/app?sslmode=verify-full")
			t.Setenv(Prefix+"WEBHOOK_DATABASE_URL", "postgres://webhook:pass@db.example/app?sslmode=verify-full")
			for key, value := range tt.values {
				t.Setenv(Prefix+key, value)
			}
			if _, err := Load(); err == nil {
				t.Fatal("Load() error = nil, want production transport validation error")
			}
		})
	}
}

func TestTrustedProxyPrefixes(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"TRUSTED_PROXIES", "10.0.0.7, 192.168.1.9/16,fd00::/8,::ffff:10.0.0.8")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	prefixes, err := cfg.TrustedProxyPrefixes()
	if err != nil {
		t.Fatalf("TrustedProxyPrefixes() error = %v", err)
	}
	got := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		got = append(got, prefix.String())
	}
	want := []string{"10.0.0.7/32", "192.168.0.0/16", "fd00::/8", "10.0.0.8/32"}
	if !slices.Equal(got, want) {
		t.Fatalf("TrustedProxyPrefixes() = %v, want %v", got, want)
	}
}

func TestProvisioningConfigurationIsAllOrNothing(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"DEPLOYMENT_MODE", "managed")
	t.Setenv(Prefix+"PROVISIONING_HTTP_ADDRESS", ":8443")
	if _, err := Load(); err == nil {
		t.Fatal("partial provisioning configuration accepted")
	}
	t.Setenv(Prefix+"PROVISIONING_TLS_CERT_FILE", "/secrets/server.crt")
	t.Setenv(Prefix+"PROVISIONING_TLS_KEY_FILE", "/secrets/server.key")
	t.Setenv(Prefix+"PROVISIONING_CLIENT_CA_FILE", "/secrets/ca.crt")
	t.Setenv(Prefix+"PROVISIONING_ALLOWED_CLIENT_URI_SANS", "spiffe://control.example/provisioner,spiffe://backup.example/provisioner")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProvisioningHTTPAddress != ":8443" || len(cfg.ProvisioningAllowedClientURIs) != 2 {
		t.Fatalf("config=%+v", cfg)
	}
}

func TestProductionRequiresDistinctDatabaseUsers(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"ENVIRONMENT", "production")
	t.Setenv(Prefix+"BASE_URL", "https://auth.example.com")
	t.Setenv(Prefix+"DATABASE_URL", "postgres://same:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"DATABASE_MIGRATION_URL", "postgres://same:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"PROVISIONING_DATABASE_URL", "postgres://provisioner:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"WEBHOOK_DATABASE_URL", "postgres://webhook:pass@db.example/app?sslmode=verify-full")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "distinct PostgreSQL usernames") {
		t.Fatalf("error=%v", err)
	}
}

func TestDeploymentModeIsValidated(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"DEPLOYMENT_MODE", "hybrid")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "deployment mode") {
		t.Fatalf("error=%v", err)
	}
}

func TestDeploymentModeControlsProvisioningListener(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"PROVISIONING_HTTP_ADDRESS", ":8443")
	t.Setenv(Prefix+"PROVISIONING_TLS_CERT_FILE", "/secrets/server.crt")
	t.Setenv(Prefix+"PROVISIONING_TLS_KEY_FILE", "/secrets/server.key")
	t.Setenv(Prefix+"PROVISIONING_CLIENT_CA_FILE", "/secrets/ca.crt")
	t.Setenv(Prefix+"PROVISIONING_ALLOWED_CLIENT_URI_SANS", "spiffe://control.example/provisioner")
	if _, err := Load(); err != nil {
		t.Fatalf("standalone error=%v", err)
	}
	t.Setenv(Prefix+"DEPLOYMENT_MODE", "managed")
	if _, err := Load(); err != nil {
		t.Fatalf("managed config error=%v", err)
	}
}

func TestSMTPStartTLSRequirement(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"SMTP_USERNAME", "mailer")
	t.Setenv(Prefix+"SMTP_PASSWORD", "secret")
	t.Setenv(Prefix+"SMTP_STARTTLS", "false")
	if _, err := Load(); err != nil {
		t.Fatalf("development SMTP credentials without STARTTLS error=%v", err)
	}
	t.Setenv(Prefix+"ENVIRONMENT", "production")
	t.Setenv(Prefix+"BASE_URL", "https://app.example.com")
	t.Setenv(Prefix+"DATABASE_URL", "postgres://app:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"DATABASE_MIGRATION_URL", "postgres://owner:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"PROVISIONING_DATABASE_URL", "postgres://provisioner:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"WEBHOOK_DATABASE_URL", "postgres://webhook:pass@db.example/app?sslmode=verify-full")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "requires STARTTLS") {
		t.Fatalf("production SMTP credentials without STARTTLS error=%v", err)
	}
	t.Setenv(Prefix+"SMTP_STARTTLS", "true")
	if _, err := Load(); err != nil {
		t.Fatalf("production SMTP credentials with STARTTLS error=%v", err)
	}
}

func TestDevelopmentPlatformAdminEmailIsDevelopmentOnly(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"DEV_PLATFORM_ADMIN_EMAIL", "admin@example.com")
	if _, err := Load(); err != nil {
		t.Fatalf("development config error=%v", err)
	}
	t.Setenv(Prefix+"ENVIRONMENT", "production")
	t.Setenv(Prefix+"BASE_URL", "https://app.example.com")
	t.Setenv(Prefix+"DATABASE_URL", "postgres://app:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"DATABASE_MIGRATION_URL", "postgres://owner:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"PROVISIONING_DATABASE_URL", "postgres://provisioner:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"WEBHOOK_DATABASE_URL", "postgres://webhook:pass@db.example/app?sslmode=verify-full")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "allowed only in development") {
		t.Fatalf("production error=%v", err)
	}
}

func TestProductionRejectsDirectProviders(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"ENVIRONMENT", "production")
	t.Setenv(Prefix+"BASE_URL", "https://app.example.com")
	t.Setenv(Prefix+"DATABASE_URL", "postgres://app:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"DATABASE_MIGRATION_URL", "postgres://owner:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"PROVISIONING_DATABASE_URL", "postgres://provisioner:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"WEBHOOK_DATABASE_URL", "postgres://webhook:pass@db.example/app?sslmode=verify-full")
	t.Setenv(Prefix+"AUTH_GITHUB_CLIENT_ID", "id")
	t.Setenv(Prefix+"AUTH_GITHUB_CLIENT_SECRET", "secret")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "only the generic OpenID Connect provider") {
		t.Fatalf("error=%v", err)
	}
}

func TestBrandDefaultsAndBounds(t *testing.T) {
	clearAuthEnvironment(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BrandName != "Chat" || cfg.BrandTagline != "" || cfg.SourceURL != "https://github.com/beewii/chat" {
		t.Fatalf("brand defaults = %q %q %q", cfg.BrandName, cfg.BrandTagline, cfg.SourceURL)
	}

	t.Setenv(Prefix+"BRAND_NAME", strings.Repeat("é", 40))
	t.Setenv(Prefix+"BRAND_TAGLINE", strings.Repeat("a", 60))
	t.Setenv(Prefix+"BRAND_STYLESHEET_FILE", "/etc/brand/theme.css")
	t.Setenv(Prefix+"SOURCE_URL", "https://git.example.org/chat")
	if _, err := Load(); err != nil {
		t.Fatalf("boundary brand rejected: %v", err)
	}

	for name, value := range map[string]string{
		"BRAND_NAME":       strings.Repeat("a", 41),
		"BRAND_TAGLINE":    strings.Repeat("a", 61),
		"BRAND_LOGO_FILE":  " logo.svg",
		"BRAND_ASSETS_DIR": "/brand\n",
		"SOURCE_URL":       "http://git.example.org/chat",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(Prefix+name, value)
			if _, err := Load(); err == nil {
				t.Fatal("invalid brand setting accepted")
			}
		})
	}
	// Environment variables cannot carry NUL, so the rule is checked on the
	// value itself: these names would also reach the email From header.
	for _, name := range []string{" Chat", "Ch\tat", "Ch\x00at", "Chat\r\nBcc: x@example.com", "Chat\u0085"} {
		invalid := cfg
		invalid.BrandName = name
		if err := invalid.Validate(); err == nil {
			t.Fatalf("brand name %q accepted", name)
		}
	}
}

func TestConsoleLinkDefaultsAndBounds(t *testing.T) {
	clearAuthEnvironment(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConsoleURL != "" || cfg.ConsoleName != "Console" {
		t.Fatalf("console defaults = %q %q", cfg.ConsoleURL, cfg.ConsoleName)
	}

	t.Setenv(Prefix+"CONSOLE_URL", "http://console.localhost:8081/"+strings.Repeat("a", 2048-len("http://console.localhost:8081/")))
	t.Setenv(Prefix+"CONSOLE_NAME", strings.Repeat("é", 40))
	if _, err := Load(); err != nil {
		t.Fatalf("boundary console link rejected: %v", err)
	}

	for name, value := range map[string]string{
		"too long":    "https://console.example.org/" + strings.Repeat("a", 2048),
		"relative":    "/console",
		"no host":     "https:///console",
		"scheme":      "ftp://console.example.org",
		"credentials": "https://admin:secret@console.example.org",
		"query":       "https://console.example.org/?organization=main",
		"empty query": "https://console.example.org/?",
		"fragment":    "https://console.example.org/#members",
		"empty hash":  "https://console.example.org/#",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(Prefix+"CONSOLE_URL", value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "console URL") {
				t.Fatalf("console URL %q: error=%v", value, err)
			}
		})
	}
	for _, name := range []string{"", " Console", strings.Repeat("a", 41), "Con	sole"} {
		invalid := cfg
		invalid.ConsoleName = name
		if err := invalid.Validate(); err == nil {
			t.Fatalf("console name %q accepted", name)
		}
	}

	production := cfg
	production.ConsoleURL = "http://console.example.org"
	if err := production.Validate(); err != nil {
		t.Fatalf("development http console rejected: %v", err)
	}
	production.Environment = Production
	if err := production.Validate(); err == nil || !strings.Contains(err.Error(), "production console URL must use https") {
		t.Fatalf("production http console: error=%v", err)
	}
}

func TestChatDefaultsAndBounds(t *testing.T) {
	clearAuthEnvironment(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ChatEnabled() || cfg.XoloAuth != XoloAuthAPIToken || cfg.XoloService != "xolo" || cfg.RAGEnabled() || cfg.XoloResponseHeaderTimeout != 30*time.Second || cfg.MaxMessageBytes != 16384 ||
		cfg.MaxAttachmentBytes != 10485760 || cfg.MaxDocumentTextBytes != 131072 {
		t.Fatalf("chat defaults = %+v", cfg)
	}

	t.Setenv(Prefix+"XOLO_API_TOKEN", "token")
	t.Setenv(Prefix+"XOLO_BASE_URL", "http://localhost:3002/api/v1")
	t.Setenv(Prefix+"XOLO_DEFAULT_MODEL", "acme/"+strings.Repeat("m", 195))
	t.Setenv(Prefix+"XOLO_SERVICE", "x"+strings.Repeat("0", 15))
	t.Setenv(Prefix+"XOLO_RESPONSE_HEADER_TIMEOUT", "5m")
	t.Setenv(Prefix+"MAX_MESSAGE_BYTES", "65536")
	t.Setenv(Prefix+"MAX_ATTACHMENT_BYTES", "52428800")
	t.Setenv(Prefix+"MAX_DOCUMENT_TEXT_BYTES", "1048576")
	if cfg, err := Load(); err != nil || !cfg.ChatEnabled() {
		t.Fatalf("boundary chat settings rejected: %v", err)
	}

	for name, values := range map[string]map[string]string{
		"missing base URL":       {"XOLO_BASE_URL": ""},
		"relative base URL":      {"XOLO_BASE_URL": "/api/v1"},
		"base URL scheme":        {"XOLO_BASE_URL": "ftp://xolo.example/api/v1"},
		"base URL credentials":   {"XOLO_BASE_URL": "https://user:pass@xolo.example/api/v1"},
		"base URL query":         {"XOLO_BASE_URL": "https://xolo.example/api/v1?debug=1"},
		"token with space":       {"XOLO_API_TOKEN": "to ken"},
		"auth mode":              {"XOLO_AUTH": "oauth"},
		"former id_token mode":   {"XOLO_AUTH": "id_token"},
		"delegated with a token": {"XOLO_AUTH": "delegated"},
		"service uppercase":      {"XOLO_SERVICE": "Xolo"},
		"service too long":       {"XOLO_SERVICE": "x" + strings.Repeat("0", 16)},
		"RAG without delegation": {"RAG_SERVICE": "rag"},
		"default model too long": {"XOLO_DEFAULT_MODEL": strings.Repeat("m", 201)},
		"default model space":    {"XOLO_DEFAULT_MODEL": "acme/a b"},
		"header timeout short":   {"XOLO_RESPONSE_HEADER_TIMEOUT": "999ms"},
		"header timeout long":    {"XOLO_RESPONSE_HEADER_TIMEOUT": "301s"},
		"message bytes small":    {"MAX_MESSAGE_BYTES": "1023"},
		"message bytes large":    {"MAX_MESSAGE_BYTES": "65537"},
		"attachments small":      {"MAX_ATTACHMENT_BYTES": "65535"},
		"attachments large":      {"MAX_ATTACHMENT_BYTES": "52428801"},
		"document text small":    {"MAX_DOCUMENT_TEXT_BYTES": "4095"},
		"document text large":    {"MAX_DOCUMENT_TEXT_BYTES": "1048577"},
	} {
		t.Run(name, func(t *testing.T) {
			for key, value := range values {
				t.Setenv(Prefix+key, value)
			}
			if _, err := Load(); err == nil {
				t.Fatal("invalid chat setting accepted")
			}
		})
	}

	production := cfg
	production.Environment = Production
	production.XoloAPIToken, production.XoloBaseURL = "token", "http://xolo.example/api/v1"
	if err := production.Validate(); err == nil || !strings.Contains(err.Error(), "production chat gateway base URL must use https") {
		t.Fatalf("production http gateway error = %v", err)
	}
}

func TestModelProfilesSettings(t *testing.T) {
	clearAuthEnvironment(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ModelProfilesEnabled() || cfg.XoloProvisioningTenant != "default" || cfg.XoloProfileTTL != time.Minute {
		t.Fatalf("model profile defaults = %+v", cfg)
	}

	t.Setenv(Prefix+"XOLO_API_TOKEN", "token")
	t.Setenv(Prefix+"XOLO_BASE_URL", "http://localhost:3002/api/v1")
	t.Setenv(Prefix+"XOLO_PROVISIONING_URL", "https://localhost:3003")
	t.Setenv(Prefix+"XOLO_PROVISIONING_CERT_FILE", "/secrets/chat.crt")
	t.Setenv(Prefix+"XOLO_PROVISIONING_KEY_FILE", "/secrets/chat.key")
	t.Setenv(Prefix+"XOLO_PROVISIONING_CA_FILE", "/secrets/xolo-ca.crt")
	t.Setenv(Prefix+"XOLO_PROVISIONING_TENANT", "a"+strings.Repeat("-", 62))
	t.Setenv(Prefix+"XOLO_PROFILE_TTL", "1h")
	if cfg, err := Load(); err != nil || !cfg.ModelProfilesEnabled() {
		t.Fatalf("boundary model profile settings rejected: %v", err)
	}
	t.Setenv(Prefix+"XOLO_PROFILE_TTL", "5s")
	if _, err := Load(); err != nil {
		t.Fatalf("shortest time to live rejected: %v", err)
	}

	for name, values := range map[string]map[string]string{
		"chat disabled":       {"XOLO_API_TOKEN": "", "XOLO_BASE_URL": ""},
		"plain http":          {"XOLO_PROVISIONING_URL": "http://localhost:3003"},
		"relative URL":        {"XOLO_PROVISIONING_URL": "localhost:3003"},
		"URL credentials":     {"XOLO_PROVISIONING_URL": "https://user:pass@localhost:3003"},
		"URL query":           {"XOLO_PROVISIONING_URL": "https://localhost:3003?debug=1"},
		"missing certificate": {"XOLO_PROVISIONING_CERT_FILE": ""},
		"missing key":         {"XOLO_PROVISIONING_KEY_FILE": ""},
		"CA path with spaces": {"XOLO_PROVISIONING_CA_FILE": " /secrets/ca.crt"},
		"files without URL":   {"XOLO_PROVISIONING_URL": ""},
		"tenant uppercase":    {"XOLO_PROVISIONING_TENANT": "Default"},
		"tenant too long":     {"XOLO_PROVISIONING_TENANT": strings.Repeat("a", 64)},
		"time to live short":  {"XOLO_PROFILE_TTL": "4s"},
		"time to live long":   {"XOLO_PROFILE_TTL": "61m"},
	} {
		t.Run(name, func(t *testing.T) {
			for key, value := range values {
				t.Setenv(Prefix+key, value)
			}
			if _, err := Load(); err == nil {
				t.Fatal("invalid model profile setting accepted")
			}
		})
	}
}

func TestPseudonymizationSettings(t *testing.T) {
	clearAuthEnvironment(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.PseudonymizationEnabled || cfg.PseudonymizationModelsDir != ".models" || !slices.Equal(cfg.PseudonymizationLanguages, []string{"fr"}) || !slices.Equal(cfg.PseudonymizationEngines, []string{"crf", "indecis"}) || cfg.PseudonymizationPreview() {
		t.Fatalf("pseudonymization defaults = %+v, want enabled, without a preview while model profiles are off", cfg)
	}
	t.Setenv(Prefix+"XOLO_API_TOKEN", "token")
	t.Setenv(Prefix+"XOLO_BASE_URL", "http://localhost:3002/api/v1")
	t.Setenv(Prefix+"XOLO_PROVISIONING_URL", "https://localhost:3003")
	t.Setenv(Prefix+"XOLO_PROVISIONING_CERT_FILE", "/secrets/chat.crt")
	t.Setenv(Prefix+"XOLO_PROVISIONING_KEY_FILE", "/secrets/chat.key")
	t.Setenv(Prefix+"XOLO_PROVISIONING_CA_FILE", "/secrets/xolo-ca.crt")
	t.Setenv(Prefix+"PSEUDONYMIZATION_LANGUAGES", "fr,en,es")
	t.Setenv(Prefix+"PSEUDONYMIZATION_MODELS_DIR", "/usr/share/chat/models")
	t.Setenv(Prefix+"PSEUDONYMIZATION_ENGINES", "indecis")
	if cfg, err := Load(); err != nil || !cfg.PseudonymizationPreview() || len(cfg.PseudonymizationLanguages) != 3 || !slices.Equal(cfg.PseudonymizationEngines, []string{"indecis"}) {
		t.Fatalf("pseudonymization settings = %+v, %v", cfg, err)
	}
	t.Setenv(Prefix+"PSEUDONYMIZATION_ENABLED", "false")
	if cfg, err := Load(); err != nil || cfg.PseudonymizationPreview() {
		t.Fatalf("disabled pseudonymization = %+v, %v, want no preview", cfg, err)
	}

	for name, values := range map[string]map[string]string{
		"enabled not a boolean": {"PSEUDONYMIZATION_ENABLED": "sometimes"},
		"directory spaces":      {"PSEUDONYMIZATION_MODELS_DIR": " .models"},
		"unknown language":      {"PSEUDONYMIZATION_LANGUAGES": "fr,de"},
		"repeated language":     {"PSEUDONYMIZATION_LANGUAGES": "fr,fr"},
		"empty language":        {"PSEUDONYMIZATION_LANGUAGES": "fr,"},
		"unknown engine":        {"PSEUDONYMIZATION_ENGINES": "crf,spacy"},
		"repeated engine":       {"PSEUDONYMIZATION_ENGINES": "indecis,indecis"},
		"empty engine":          {"PSEUDONYMIZATION_ENGINES": "crf,"},
	} {
		t.Run(name, func(t *testing.T) {
			for key, value := range values {
				t.Setenv(Prefix+key, value)
			}
			if _, err := Load(); err == nil {
				t.Fatal("invalid pseudonymization setting accepted")
			}
		})
	}
}

func TestGatewayDelegatedMode(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv(Prefix+"DEPLOYMENT_MODE", "managed")
	t.Setenv(Prefix+"PROVISIONING_HTTP_ADDRESS", ":8443")
	t.Setenv(Prefix+"PROVISIONING_TLS_CERT_FILE", "/secrets/server.crt")
	t.Setenv(Prefix+"PROVISIONING_TLS_KEY_FILE", "/secrets/server.key")
	t.Setenv(Prefix+"PROVISIONING_CLIENT_CA_FILE", "/secrets/ca.crt")
	t.Setenv(Prefix+"PROVISIONING_ALLOWED_CLIENT_URI_SANS", "spiffe://control.example/provisioner")
	t.Setenv(Prefix+"AUTH_OIDC_ISSUER_URL", "https://idp.example.com")
	t.Setenv(Prefix+"AUTH_OIDC_CLIENT_ID", "oidc-id")
	t.Setenv(Prefix+"AUTH_OIDC_CLIENT_SECRET", "oidc-secret")
	t.Setenv(Prefix+"XOLO_AUTH", "delegated")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ChatEnabled() || !cfg.GatewayDelegated() || cfg.XoloService != "xolo" || cfg.RAGEnabled() {
		t.Fatalf("delegated mode does not enable the chat: %+v", cfg)
	}
	t.Run("RAG service", func(t *testing.T) {
		t.Setenv(Prefix+"RAG_SERVICE", "r"+strings.Repeat("0", 15))
		if cfg, err := Load(); err != nil || !cfg.RAGEnabled() {
			t.Fatalf("RAG service rejected: %v", err)
		}
		for name, value := range map[string]string{"uppercase": "Rag", "too long": "r" + strings.Repeat("0", 16), "the gateway's": "xolo"} {
			t.Setenv(Prefix+"RAG_SERVICE", value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "RAG service") {
				t.Fatalf("%s: Load() error = %v, want a RAG service refusal", name, err)
			}
		}
	})

	for name, values := range map[string]map[string]string{
		"API token":       {"XOLO_API_TOKEN": "token"},
		"base URL":        {"XOLO_BASE_URL": "https://xolo.example/api/v1"},
		"no generic OIDC": {"AUTH_OIDC_ISSUER_URL": "", "AUTH_OIDC_CLIENT_ID": "", "AUTH_OIDC_CLIENT_SECRET": ""},
		"GitHub too":      {"AUTH_GITHUB_CLIENT_ID": "github-id", "AUTH_GITHUB_CLIENT_SECRET": "github-secret"},
		"Google too":      {"AUTH_GOOGLE_CLIENT_ID": "google-id", "AUTH_GOOGLE_CLIENT_SECRET": "google-secret"},
		"standalone":      {"DEPLOYMENT_MODE": "standalone"},
	} {
		t.Run(name, func(t *testing.T) {
			for key, value := range values {
				t.Setenv(Prefix+key, value)
			}
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "delegated") {
				t.Fatalf("Load() error = %v, want a delegated refusal", err)
			}
		})
	}
}
