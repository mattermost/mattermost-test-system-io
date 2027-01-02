// Command tsio is the HTTP server for Test System IO.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
	apimw "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/middleware"
	orchapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/orchestration"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/reports"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/apikey"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/entra"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/oauth"
	authoidc "github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/oidc"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/policy"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/config"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/db"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/events"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/orchestration"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/server"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/storage"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/telemetry"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// Build-time variables, set via -ldflags.
var (
	version   = "dev"
	commitSHA = "unknown"
	buildTime = "unknown"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logger := telemetry.NewLogger(cfg.LogFormat, cfg.LogLevel).With(
		slog.String("service", "tsio"),
		slog.String("version", version),
	)
	slog.SetDefault(logger)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if cfg.DBAutoMigrate {
		logger.Info("applying embedded migrations")
		if err := db.Migrate(cfg.DatabaseURL); err != nil {
			return fmt.Errorf("apply migrations: %w", err)
		}
	}

	pool, err := db.NewPoolWithOptions(ctx, cfg.DatabaseURL, db.PoolOptions{
		MaxConns:         cfg.DBMaxConns,
		StatementTimeout: time.Duration(cfg.DBStatementTimeoutMs) * time.Millisecond,
	})
	if err != nil {
		return err
	}
	defer pool.Close()

	// Idempotent OIDC policy bootstrap. Used by ephemeral staging deploys to
	// re-seed the org-wide CI grant after the database is recreated. Empty
	// TSIO_BOOTSTRAP_OIDC_POLICIES is a no-op (production path).
	if err := authapi.BootstrapPolicies(ctx, pool, cfg.BootstrapOIDCPolicies, logger); err != nil {
		return fmt.Errorf("bootstrap oidc policies: %w", err)
	}

	store, err := storage.New(ctx, storage.Config{
		Endpoint:       cfg.S3Endpoint,
		Region:         cfg.S3Region,
		Bucket:         cfg.S3Bucket,
		AccessKey:      cfg.S3AccessKey,
		SecretKey:      cfg.S3SecretKey,
		ForcePathStyle: cfg.S3ForcePathStyle,
	})
	if err != nil {
		return fmt.Errorf("init storage: %w", err)
	}

	var oidcVerifier *authoidc.Verifier
	if ov, err := authoidc.New(ctx, cfg.GitHubActionsOIDCIssuer, cfg.GitHubActionsOIDCAudience); err != nil {
		logger.Warn("oidc verifier unavailable", slog.String("error", err.Error()))
	} else {
		oidcVerifier = ov
	}

	var oauthFlow *oauth.Flow
	if cfg.GitHubOAuthClientID != "" {
		oauthFlow = oauth.NewFlow(oauth.Config{
			ClientID:     cfg.GitHubOAuthClientID,
			ClientSecret: cfg.GitHubOAuthClientSecret,
			RedirectURL:  cfg.GitHubOAuthRedirectURL,
		})
	}

	var entraFlow *entra.Flow
	if cfg.EntraTenantID != "" {
		cred, err := entra.ParseCredential([]byte(cfg.EntraClientCertPEM))
		switch {
		case errors.Is(err, entra.ErrCertificateExpired):
			logger.Error("entra sign-in disabled: TSIO_ENTRA_CLIENT_CERT_PEM is expired", slog.String("error", err.Error()))
		case err != nil:
			return fmt.Errorf("entra credential: %w", err)
		default:
			if left := time.Until(cred.NotAfter()); left < 30*24*time.Hour {
				logger.Warn("TSIO_ENTRA_CLIENT_CERT_PEM expires soon", slog.Time("not_after", cred.NotAfter()))
			}
			if entraFlow, err = entra.New(entra.Config{
				TenantID:    cfg.EntraTenantID,
				ClientID:    cfg.EntraClientID,
				RedirectURL: cfg.EntraRedirectURL,
				Credential:  cred,
			}); err != nil {
				return fmt.Errorf("entra flow: %w", err)
			}
		}
	}

	statusRule := teststatus.NormalizeRule(teststatus.Rule(cfg.StatusRule))

	hub := events.NewHub()
	publisher := &events.Publisher{Hub: hub}

	kpiStore := &kpi.Store{
		Pool:                 pool,
		E2ELanes:             cfg.KPIE2ELanes,
		CacheTTL:             cfg.KPICacheTTL,
		MaxConcurrentQueries: cfg.KPIMaxConcurrent,
	}

	orchestrationStore := &orchestration.Store{Pool: pool, Logger: logger}
	orchestrationPublisher := &orchestration.Publisher{Hub: hub, Logger: logger}
	projectionRefresher := &orchapi.ProjectionRefresher{
		Pool:           pool,
		Logger:         logger,
		StatusRule:     statusRule,
		KPIInvalidator: kpiStore,
	}
	// Deferred before reaper.Stop so it runs after it, and before pool.Close.
	defer projectionRefresher.Close()
	reaper := &orchestration.Reaper{
		Store:     orchestrationStore,
		Publisher: orchestrationPublisher,
		Logger:    logger,
		OnActivity: func(_ context.Context, identity orchestration.CompositeIdentity) {
			projectionRefresher.Request(identity)
		},
		OnTimedOut: projectionRefresher.RefreshNow,
	}
	if err := reaper.Start(ctx); err != nil {
		// Log and continue: the reaper is a backstop for lease expiration;
		// every checkout also lazily expires overdue leases inline.
		logger.Error("orchestration reaper start", slog.String("error", err.Error()))
	}
	defer reaper.Stop()

	reportsReaper := &reports.Reaper{
		Pool:           pool,
		Publisher:      publisher,
		Logger:         logger,
		KPIInvalidator: kpiStore,
		Results: &reports.Handlers{
			Pool:           pool,
			Store:          store,
			Publisher:      publisher,
			Logger:         logger,
			StatusRule:     statusRule,
			KPIInvalidator: kpiStore,
		},
	}
	if err := reportsReaper.Start(ctx); err != nil {
		logger.Error("reports reaper start", slog.String("error", err.Error()))
	}
	defer reportsReaper.Stop()

	if cfg.KPINightlyRebuildEnabled {
		kpiRebuilder := &kpi.RebuildScheduler{
			Pool:    pool,
			Store:   kpiStore,
			Logger:  logger,
			HourUTC: cfg.KPINightlyRebuildHourUTC,
			Window:  cfg.KPINightlyRebuildWindow,
		}
		if err := kpiRebuilder.Start(ctx); err != nil {
			logger.Error("kpi nightly rebuild scheduler start", slog.String("error", err.Error()))
		}
		defer kpiRebuilder.Stop()
	}

	// Fail closed: an unloadable spec would otherwise serve /api/v1
	// unvalidated (a relative path once did that in production). An empty
	// TSIO_OPENAPI_SPEC_PATH falls back to the default, so this always runs.
	var validator *apimw.OpenAPIValidator
	if cfg.OpenAPISpecPath != "" {
		if validator, err = apimw.NewOpenAPIValidator(cfg.OpenAPISpecPath); err != nil {
			return fmt.Errorf("openapi validator: %w", err)
		}
		validator.LogOnly = cfg.OpenAPIValidation == "log"
		validator.Logger = logger
	}

	handler := server.Build(server.Deps{
		Logger:                            logger,
		Pool:                              pool,
		Store:                             store,
		APIKeys:                           &apikey.Repo{Pool: pool},
		Sessions:                          &session.Manager{Pool: pool, TTL: cfg.SessionTTL},
		Refresh:                           &session.RefreshManager{Pool: pool, TTL: cfg.RefreshTokenTTL},
		Policy:                            &policy.Engine{Pool: pool},
		OIDC:                              oidcVerifier,
		OAuth:                             oauthFlow,
		Entra:                             entraFlow,
		EntraRedirectURL:                  cfg.EntraRedirectURL,
		Hub:                               hub,
		Publisher:                         publisher,
		OrchestrationStore:                orchestrationStore,
		OrchestrationPublisher:            orchestrationPublisher,
		ProjectionRefresher:               projectionRefresher,
		Version:                           version,
		CommitSHA:                         commitSHA,
		BuildTime:                         buildTime,
		AdminKey:                          cfg.AdminKey,
		AuthzMode:                         authapi.AuthzMode(cfg.AuthzMode),
		StatusRule:                        statusRule,
		UploadTimeoutMs:                   cfg.UploadTimeoutMs,
		HTMLViewEnabled:                   cfg.HTMLViewEnabled,
		SearchMinLength:                   cfg.SearchMinLength,
		Environment:                       cfg.Environment,
		RepoURL:                           cfg.RepoURL,
		CORSAllowedOrigins:                cfg.CORSAllowedOrigins,
		KPIE2ELanes:                       cfg.KPIE2ELanes,
		KPICacheTTL:                       cfg.KPICacheTTL,
		KPIMaxConcurrent:                  cfg.KPIMaxConcurrent,
		KPIRateLimitPerMin:                cfg.KPIRateLimitPerMin,
		KPIStore:                          kpiStore,
		OpenAPISpecPath:                   cfg.OpenAPISpecPath,
		OpenAPIValidator:                  validator,
		MaxJSONBodyBytes:                  cfg.MaxJSONBodyBytes,
		MaxOrchestrationCompleteBodyBytes: cfg.MaxOrchestrationCompleteBodyBytes,
		PostLoginRedirect:                 "/",
		MaxUploadBytes:                    cfg.MaxUploadBytes,
		MaxArtifactBytes:                  cfg.MaxArtifactBytes,
		PresignTTL:                        5 * time.Minute,
	})

	srv := &http.Server{
		Addr:              cfg.HTTPListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	go func() {
		logger.Info("listening",
			slog.String("addr", cfg.HTTPListenAddr),
			slog.String("commit", commitSHA),
			slog.String("build_time", buildTime),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server", slog.String("error", err.Error()))
			cancel()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()
	return srv.Shutdown(shutdownCtx)
}
