package cli

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/spf13/cobra"

	"github.com/beewii/chat/internal/adapter/driven/documents"
	githubadapter "github.com/beewii/chat/internal/adapter/driven/github"
	"github.com/beewii/chat/internal/adapter/driven/oidc"
	"github.com/beewii/chat/internal/adapter/driven/persistence"
	"github.com/beewii/chat/internal/adapter/driven/pluginhost"
	"github.com/beewii/chat/internal/adapter/driven/pseudonymizer"
	"github.com/beewii/chat/internal/adapter/driven/rag"
	"github.com/beewii/chat/internal/adapter/driven/xolo"
	"github.com/beewii/chat/internal/adapter/driven/xoloprovisioning"
	httpadapter "github.com/beewii/chat/internal/adapter/driving/http"
	"github.com/beewii/chat/internal/adapter/driving/http/brand"
	provisioningadapter "github.com/beewii/chat/internal/adapter/driving/provisioning"
	"github.com/beewii/chat/internal/config"
	"github.com/beewii/chat/internal/core/auth/port/driven"
	authservice "github.com/beewii/chat/internal/core/auth/service"
	chatservice "github.com/beewii/chat/internal/core/chat/service"
	platformservice "github.com/beewii/chat/internal/core/platform/service"
	tenantservice "github.com/beewii/chat/internal/core/tenancy/service"
	webhookcore "github.com/beewii/chat/internal/core/webhook"
	"github.com/beewii/chat/internal/i18n"
)

func newServeCommand(options Options) *cobra.Command {
	return &cobra.Command{Use: "serve", Short: "Start the HTTP server", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := options.LoadConfig()
		if err != nil {
			return err
		}
		return options.Serve(cmd.Context(), cfg, newLogger(cfg, options.Err))
	}}
}

func newLogger(cfg config.Config, output io.Writer) *slog.Logger {
	options := &slog.HandlerOptions{Level: cfg.LogLevel}
	if cfg.Environment == config.Production {
		return slog.New(slog.NewJSONHandler(output, options))
	}
	return slog.New(slog.NewTextHandler(output, options))
}

func wrapWithAutoMigrate(migrate func(context.Context, string, persistence.MigrationAction) (string, error), next func(context.Context, config.Config, *slog.Logger) error) func(context.Context, config.Config, *slog.Logger) error {
	return func(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
		if cfg.Automigrate {
			result, err := migrate(ctx, cfg.DatabaseMigrationURL, persistence.MigrationUp)
			if err != nil {
				return fmt.Errorf("auto-migrate: %w", err)
			}
			logger.Info("database migrations applied", "result", result)
		}
		return next(ctx, cfg, logger)
	}
}

type runningServer struct {
	name     string
	server   *http.Server
	listener net.Listener
}

func serve(ctx context.Context, cfg config.Config, logger *slog.Logger, build BuildInfo) error {
	// The brand files are read before anything else opens, so a bad file
	// stops the server without side effects.
	brandPack, err := brand.Load(brand.Config{Name: cfg.BrandName, Tagline: cfg.BrandTagline, SourceURL: cfg.SourceURL, LogoFile: cfg.BrandLogoFile, FaviconFile: cfg.BrandFaviconFile, StylesheetFile: cfg.BrandStylesheetFile, AssetsDir: cfg.BrandAssetsDir})
	if err != nil {
		return err
	}
	publicPool, err := persistence.Open(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns)
	if err != nil {
		return err
	}
	defer publicPool.Close()
	baseURL, _ := url.Parse(cfg.BaseURL)
	providers, err := configureProviders(ctx, cfg)
	if err != nil {
		return err
	}
	auth, err := authservice.New(authservice.Dependencies{Users: persistence.NewUserStore(publicPool), Sessions: persistence.NewSessionStore(publicPool), AuthRequests: persistence.NewAuthRequestStore(publicPool), Handoffs: persistence.NewHandoffStore(publicPool), Providers: providers, Logger: logger, Standalone: cfg.LocalAdministration(), Development: cfg.Environment == config.Development, DevPlatformAdminEmail: cfg.DevPlatformAdminEmail, KeepGatewayTokens: cfg.GatewayDelegated()}, cfg.SessionTTL, cfg.AuthRequestTTL, cfg.AuthHandoffTTL)
	if err != nil {
		return fmt.Errorf("configure authentication service: %w", err)
	}
	tenancy := tenantservice.New(persistence.NewTenancyStore(publicPool))
	var platform *platformservice.Service
	if cfg.LocalAdministration() {
		platform = platformservice.New(persistence.NewPlatformStore(publicPool), baseURL.Hostname())
	}
	trustedProxies, err := cfg.TrustedProxyPrefixes()
	if err != nil {
		return err
	}
	logger.InfoContext(ctx, "deployment mode configured", "mode", cfg.DeploymentMode, "ownership", cfg.Ownership())
	// Shutdown waits for open requests, so it ends reply streams first.
	streams, endStreams := context.WithCancel(context.Background())
	defer endStreams()
	var closeChat func(context.Context) error
	locales, err := i18n.Load()
	if err != nil {
		return err
	}
	handlerOptions := httpadapter.Options{Locales: locales, DefaultLocale: cfg.DefaultLocale, Replies: streams, Ownership: cfg.Ownership(), Logger: logger, Readiness: publicPool, Auth: auth, Tenancy: tenancy, Teams: tenantservice.NewTeams(persistence.NewTeamStore(publicPool)), Platform: platform, ImageOrigins: tenantservice.NewImageOrigins(persistence.NewImageOriginStore(publicPool)), BaseURL: cfg.BaseURL, FormActionOrigins: auth.FormActionOrigins(), SessionTTL: cfg.SessionTTL, AuthRequestTTL: cfg.AuthRequestTTL, AuthHandoffTTL: cfg.AuthHandoffTTL, AuthRateLimitPerClient: cfg.AuthRateLimitPerClient, AuthRateLimitGlobal: cfg.AuthRateLimitGlobal, TrustedProxies: trustedProxies, TenantCacheTTL: cfg.TenantCacheTTL, Standalone: cfg.LocalAdministration(), Development: cfg.Environment == config.Development, Brand: brandPack, GatewayDelegated: cfg.GatewayDelegated(), ConsoleURL: cfg.ConsoleURL, ConsoleName: cfg.ConsoleName}
	if cfg.ChatEnabled() {
		gateway := xolo.New(cfg.XoloBaseURL, cfg.XoloAPIToken, newGatewayHTTPClient(cfg.XoloResponseHeaderTimeout), min(cfg.XoloResponseHeaderTimeout, maxModelListTimeout))
		chatOptions := chatservice.Options{DefaultModel: cfg.XoloDefaultModel, MaxMessageBytes: cfg.MaxMessageBytes, TextExtractor: documents.Extractor{}, MaxDocumentTextBytes: cfg.MaxDocumentTextBytes, Logger: logger}
		if cfg.GatewayDelegated() {
			chatOptions.Gateways, chatOptions.GatewayService, chatOptions.Credentials, chatOptions.Quotas = persistence.NewServiceBindingStore(publicPool), cfg.XoloService, oidc.AudienceCredentials{}, gateway
			if cfg.RAGEnabled() {
				chatOptions.RAG, chatOptions.RAGService = rag.New(newGatewayHTTPClient(cfg.XoloResponseHeaderTimeout), min(cfg.XoloResponseHeaderTimeout, maxModelListTimeout)), cfg.RAGService
			}
		}
		if cfg.ModelProfilesEnabled() {
			client, err := newXoloProvisioningHTTPClient(cfg.XoloProvisioningCertFile, cfg.XoloProvisioningKeyFile, cfg.XoloProvisioningCAFile)
			if err != nil {
				return err
			}
			// Delegated mode reads the gateway tenant of the chat tenant's ID.
			tenantSlug := cfg.XoloProvisioningTenant
			if cfg.GatewayDelegated() {
				tenantSlug = ""
			}
			chatOptions.Profiles = xoloprovisioning.New(cfg.XoloProvisioningURL, client, cfg.XoloProfileTTL, tenantSlug)
		}
		if cfg.PseudonymizationPreview() {
			engine, err := pseudonymizer.Open(ctx, cfg.PseudonymizationModelsDir, cfg.PseudonymizationLanguages, cfg.PseudonymizationEngines)
			if err != nil {
				return err
			}
			chatOptions.Pseudonymizer = engine
		}
		chat := chatservice.New(gateway, gateway, persistence.NewChatStore(publicPool), chatOptions)
		// Replies generate in the background; once the servers stopped, the
		// running ones end as stopped before the pool closes.
		closeChat = chat.Close
		handlerOptions.Chat = chat
		handlerOptions.MaxAttachmentBytes = cfg.MaxAttachmentBytes
	} else {
		logger.WarnContext(ctx, "chat disabled: CHAT_XOLO_API_TOKEN is empty and CHAT_XOLO_AUTH is not delegated")
	}
	if cfg.PluginsDir != "" {
		secretKey := cfg.PluginsSecretKeyBytes()
		settings, err := persistence.NewPluginSettingsStore(publicPool, secretKey)
		if err != nil {
			return err
		}
		plugins := pluginhost.New(pluginhost.Options{Dir: cfg.PluginsDir, StartTimeout: cfg.PluginsStartTimeout, RestartCooldown: cfg.PluginsRestartCooldown, MemLimit: cfg.PluginsMemLimit, LogLevel: cfg.LogLevel, Logger: logger, Settings: settings, SecretsEnabled: len(secretKey) > 0})
		if err := plugins.Start(ctx); err != nil {
			return err
		}
		// Registered after the public pool defer, which the settings store
		// uses: plugins stop once runServers has drained the requests, before
		// that pool closes.
		defer plugins.Shutdown()
		handlerOptions.Plugins = pluginUI{manager: plugins}.host()
	}
	publicServer := &http.Server{Addr: cfg.HTTPAddress, Handler: httpadapter.NewHandler(handlerOptions), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	publicServer.RegisterOnShutdown(endStreams)
	publicListener, err := net.Listen("tcp", publicServer.Addr)
	if err != nil {
		return fmt.Errorf("listen on public address %s: %w", publicServer.Addr, err)
	}
	servers := []runningServer{{name: "public", server: publicServer, listener: publicListener}}

	var provisioningPool interface{ Close() }
	if cfg.ProvisioningHTTPAddress != "" {
		pool, err := persistence.Open(ctx, cfg.ProvisioningDatabaseURL, cfg.DatabaseMaxConns)
		if err != nil {
			_ = publicListener.Close()
			return err
		}
		provisioningPool = pool
		defer provisioningPool.Close()
		provisioningTenancy := tenantservice.New(persistence.NewTenancyStore(pool))
		changes := persistence.NewChangeStore(pool)
		eventSource, err := changes.Source(ctx)
		if err != nil {
			_ = publicListener.Close()
			return err
		}
		reads := persistence.NewProvisioningReadStore(pool)
		cursorKey, err := reads.CursorKey(ctx)
		if err != nil {
			_ = publicListener.Close()
			return err
		}
		provisioningMembers, err := authservice.New(authservice.Dependencies{Users: persistence.NewUserStore(pool), Sessions: persistence.NewSessionStore(pool), AuthRequests: persistence.NewAuthRequestStore(pool), Handoffs: persistence.NewHandoffStore(pool)}, cfg.SessionTTL, cfg.AuthRequestTTL, cfg.AuthHandoffTTL)
		if err != nil {
			_ = publicListener.Close()
			return err
		}
		// The chat reads the service bindings in delegated mode only; the
		// resource is served in every mode so that discovery does not depend
		// on it.
		bindingOwnership := "control_plane"
		if cfg.Standalone() {
			bindingOwnership = "local"
		}
		bindingResource, err := newServiceBindingResource(persistence.NewServiceBindingStore(pool), bindingOwnership, cfg.Environment == config.Production)
		if err != nil {
			_ = publicListener.Close()
			return err
		}
		tlsConfig, err := provisioningadapter.LoadTLSConfig(cfg.ProvisioningTLSCertFile, cfg.ProvisioningTLSKeyFile, cfg.ProvisioningClientCAFile, cfg.ProvisioningAllowedClientURIs)
		if err != nil {
			_ = publicListener.Close()
			return err
		}
		provisioningServer := &http.Server{Addr: cfg.ProvisioningHTTPAddress, Handler: provisioningadapter.NewHandler(provisioningadapter.Options{Resources: []provisioningadapter.Resource{bindingResource}, Lifecycle: tenantservice.NewLifecycle(persistence.NewLifecycleStore(pool), cfg.DeletionRetention), Deletions: tenantservice.NewResourceDeleter(persistence.NewTenancyStore(pool)), Ownership: cfg.Ownership(), Webhooks: webhookcore.NewService(persistence.NewWebhookStore(pool)), Changes: tenantservice.NewChangeReader(changes), EventSource: eventSource, Reads: tenantservice.NewProvisioningReader(reads), CursorKey: cursorKey, Logger: logger, Readiness: pool, Tenancy: provisioningTenancy, Teams: tenantservice.NewTeams(persistence.NewTeamStore(pool)), Members: provisioningMembers, BaseHostname: baseURL.Hostname(), AllowedClientURIs: cfg.ProvisioningAllowedClientURIs, ApplicationVersion: valueOrUnknown(build.Version), ApplicationCommit: valueOrUnknown(build.Commit), RateLimitPerURI: cfg.ProvisioningRateLimitPerURI, RateLimitWindow: cfg.ProvisioningRateLimitWindow}), TLSConfig: tlsConfig, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
		listener, err := net.Listen("tcp", provisioningServer.Addr)
		if err != nil {
			_ = publicListener.Close()
			return fmt.Errorf("listen on provisioning address %s: %w", provisioningServer.Addr, err)
		}
		servers = append(servers, runningServer{name: "provisioning", server: provisioningServer, listener: tls.NewListener(listener, tlsConfig)})
	}
	return runServers(ctx, logger, cfg.ShutdownTimeout, servers, closeChat)
}

// runServers serves until ctx ends or a server fails, then shuts the servers
// down and runs drain, when set, within one shutdown timeout.
func runServers(ctx context.Context, logger *slog.Logger, shutdownTimeout time.Duration, servers []runningServer, drain func(context.Context) error) error {
	type result struct {
		name string
		err  error
	}
	results := make(chan result, len(servers))
	for _, item := range servers {
		item := item
		go func() {
			logger.Info("HTTP server started", "listener", item.name, "address", item.listener.Addr().String())
			results <- result{name: item.name, err: item.server.Serve(item.listener)}
		}()
	}
	var runtimeErr error
	select {
	case <-ctx.Done():
	case result := <-results:
		if !errors.Is(result.err, http.ErrServerClosed) {
			runtimeErr = fmt.Errorf("serve %s HTTP: %w", result.name, result.err)
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	for _, item := range servers {
		if err := item.server.Shutdown(shutdownCtx); err != nil {
			_ = item.server.Close()
			if runtimeErr == nil {
				runtimeErr = fmt.Errorf("graceful %s HTTP shutdown: %w", item.name, err)
			}
		}
		_ = item.listener.Close()
	}
	if drain != nil {
		if err := drain(shutdownCtx); err != nil && runtimeErr == nil {
			runtimeErr = fmt.Errorf("graceful shutdown: %w", err)
		}
	}
	return runtimeErr
}

func configureProviders(ctx context.Context, cfg config.Config) ([]driven.IdentityProvider, error) {
	providers := make([]driven.IdentityProvider, 0, 3)
	client := newProviderHTTPClient(cfg.AuthProviderTimeout)
	if cfg.GitHubEnabled() {
		providers = append(providers, githubadapter.NewWithHTTPClient(cfg.AuthGitHubClientID, cfg.AuthGitHubClientSecret, cfg.AuthRedirectURL("github"), client))
	}
	newOIDC := func(id, issuer, clientID, secret, name string, scopes []string, platformClaim string) error {
		discoveryCtx, cancel := context.WithTimeout(ctx, cfg.AuthDiscoveryTimeout)
		defer cancel()
		provider, err := oidc.New(discoveryCtx, oidc.Config{ID: id, IssuerURL: issuer, ClientID: clientID, ClientSecret: secret, RedirectURL: cfg.AuthRedirectURL(id), Scopes: scopes, DisplayName: name, HTTPClient: client, PlatformPermissionsClaim: platformClaim})
		if err != nil {
			return fmt.Errorf("configure %s identity provider: %w", id, err)
		}
		providers = append(providers, provider)
		return nil
	}
	if cfg.GoogleEnabled() {
		if err := newOIDC("google", "https://accounts.google.com", cfg.AuthGoogleClientID, cfg.AuthGoogleClientSecret, "Google", []string{"openid", "profile", "email"}, ""); err != nil {
			return nil, err
		}
	}
	if cfg.OIDCEnabled() {
		if err := newOIDC("oidc", cfg.AuthOIDCIssuerURL, cfg.AuthOIDCClientID, cfg.AuthOIDCClientSecret, cfg.AuthOIDCProviderName, cfg.AuthOIDCScopes, cfg.AuthOIDCPlatformPermissionsClaim); err != nil {
			return nil, err
		}
	}
	return providers, nil
}
