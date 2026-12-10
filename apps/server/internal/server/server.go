// Package server assembles the HTTP handler tree. Both cmd/tsio/main.go and
// the tests/e2e harness call Build to produce an http.Handler from the wiring
// they've supplied, so the router, middleware stack, and route table live in
// exactly one place.
package server

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	apiroot "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api"
	artifactapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/artifacts"
	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/clientcfg"
	filesapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/files"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/health"
	kpiapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/kpi"
	apimw "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/middleware"
	orchapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/orchestration"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/reports"
	verdictsapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/verdicts"
	wsapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/ws"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/apikey"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/oauth"
	authoidc "github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/oidc"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/policy"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/events"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/htmlpage"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/orchestration"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/storage"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/webui"
)

// Deps carries the injected dependencies. All pointer-type fields are required
// unless explicitly marked optional.
type Deps struct {
	Logger   *slog.Logger
	Pool     *pgxpool.Pool
	Store    storage.ObjectStore
	APIKeys  *apikey.Repo
	Sessions *session.Manager
	Refresh  *session.RefreshManager
	Policy   *policy.Engine
	OIDC     *authoidc.Verifier // optional — disables bearer auth when nil
	OAuth    *oauth.Flow        // optional — disables /auth/github/* when nil

	Hub       *events.Hub
	Publisher *events.Publisher

	// Test shard orchestration domain wiring. The concrete implementations
	// live in internal/orchestration. May be nil during early-phase scaffolding
	// — the handler stubs return 501 regardless.
	OrchestrationStore     *orchestration.Store
	OrchestrationPublisher *orchestration.Publisher
	// ProjectionRefresher refreshes report-group summaries off the request
	// path. Optional; nil refreshes inline.
	ProjectionRefresher *orchapi.ProjectionRefresher

	Version   string
	CommitSHA string
	BuildTime string
	AdminKey  string
	// AuthzMode for route-role and token-repository checks ("" means log-only).
	AuthzMode authapi.AuthzMode
	// StatusRule for read-time test status and pass-rate semantics ("" means legacy).
	StatusRule teststatus.Rule

	// Client-facing config surfaced via GET /api/v1/config.
	UploadTimeoutMs int
	HTMLViewEnabled bool
	SearchMinLength int
	Environment     string
	RepoURL         string

	// HTTP wiring
	CORSAllowedOrigins []string
	KPIE2ELanes        []string
	KPICacheTTL        time.Duration
	KPICacheDisabled   bool
	KPIMaxConcurrent   int
	KPIRateLimitPerMin int
	KPIStore           *kpi.Store // optional — constructed from above KPI settings when nil
	OpenAPISpecPath    string     // path to openapi.yaml (absolute or relative to cwd); mounts the spec + swagger UI
	// OpenAPIValidator validates /api/v1 requests when set (nil disables validation).
	OpenAPIValidator                  *apimw.OpenAPIValidator
	MaxJSONBodyBytes                  int64
	MaxOrchestrationCompleteBodyBytes int64
	PostLoginRedirect                 string

	// Upload
	MaxUploadBytes   int64
	MaxArtifactBytes int64
	PresignTTL       time.Duration
	// FinalizeTimeout bounds one finalization of a shard's results (0: the reports default).
	FinalizeTimeout time.Duration
}

// publicMaxBodyBytes caps public JSON bodies and the admin bootstrap request.
const publicMaxBodyBytes = 256 << 10

// Build constructs the chi router with the full feature set and returns it as
// an http.Handler. When OpenAPIValidator is set, request validation is enabled
// for the /api/v1 subtree.
func Build(d Deps) chi.Router {
	r := apiroot.NewRouter(apiroot.Deps{
		Logger:             d.Logger,
		CORSAllowedOrigins: d.CORSAllowedOrigins,
	})

	healthHandler, readyHandler := health.Handlers(d.Pool, d.Version)
	r.Get("/health", healthHandler)
	r.Get("/ready", readyHandler)

	// Public file proxy. The web builds /files/{s3_key} URLs for screenshots
	// and other inline assets; this redirects to a presigned object-store URL.
	{
		h := &filesapi.Handlers{Store: d.Store, PresignTTL: d.PresignTTL}
		r.Get("/files/*", h.Get)
	}

	if d.OpenAPISpecPath != "" {
		uiH, rawSpecH := apiroot.SwaggerHandlers(d.OpenAPISpecPath)
		r.Get("/swagger-ui/*", uiH)
		r.Get("/api/v1/openapi.yaml", rawSpecH)
	}

	authzMode := d.AuthzMode
	if authzMode == "" {
		authzMode = authapi.AuthzLogOnly
	}
	statusRule := teststatus.NormalizeRule(d.StatusRule)

	kpiStore := d.KPIStore
	if kpiStore == nil {
		kpiStore = &kpi.Store{
			Pool:                 d.Pool,
			E2ELanes:             d.KPIE2ELanes,
			CacheTTL:             d.KPICacheTTL,
			CacheDisabled:        d.KPICacheDisabled,
			MaxConcurrentQueries: d.KPIMaxConcurrent,
		}
	}
	reportsH := &reports.Handlers{
		Pool:             d.Pool,
		Store:            d.Store,
		Publisher:        d.Publisher,
		Logger:           d.Logger,
		MaxUploadBytes:   d.MaxUploadBytes,
		MaxArtifactBytes: d.MaxArtifactBytes,
		PresignTTL:       d.PresignTTL,
		SearchMinLength:  d.SearchMinLength,
		FinalizeTimeout:  d.FinalizeTimeout,
		AuthzMode:        authzMode,
		StatusRule:       statusRule,
		KPIInvalidator:   kpiStore,
		KPIE2ELanes:      d.KPIE2ELanes,
	}
	artifactsH := &artifactapi.Handlers{Pool: d.Pool, Store: d.Store, PresignTTL: d.PresignTTL}
	verdictsH := &verdictsapi.Handlers{
		Store:          &verdicts.Store{Pool: d.Pool},
		Logger:         d.Logger,
		AuthzMode:      authzMode,
		KPIInvalidator: kpiStore,
	}
	kpiLimiter := apimw.NewIPRateLimiter(d.KPIRateLimitPerMin, 0)
	kpiH := &kpiapi.Handlers{
		Store:  kpiStore,
		Logger: d.Logger,
	}
	wsH := &wsapi.Handler{Hub: d.Hub}
	authH := &authapi.Handlers{
		Flow:              d.OAuth,
		Sessions:          d.Sessions,
		Refresher:         d.Refresh,
		Pool:              d.Pool,
		PostLoginRedirect: d.PostLoginRedirect,
		AdminKey:          d.AdminKey,
	}
	cfgH := &clientcfg.Handlers{
		UploadTimeoutMs:    d.UploadTimeoutMs,
		HTMLViewEnabled:    d.HTMLViewEnabled,
		SearchMinLength:    d.SearchMinLength,
		GitHubOAuthEnabled: d.OAuth != nil,
		ServerVersion:      d.Version,
		Environment:        d.Environment,
		RepoURL:            d.RepoURL,
		CommitSHA:          d.CommitSHA,
		BuildTime:          d.BuildTime,
	}

	validate := func(maxBodyBytes int64) func(http.Handler) http.Handler {
		if d.OpenAPIValidator == nil {
			return func(next http.Handler) http.Handler { return next }
		}
		return d.OpenAPIValidator.Middleware(maxBodyBytes)
	}
	validateUpload := func(next http.Handler) http.Handler {
		if d.OpenAPIValidator == nil {
			return next
		}
		return d.OpenAPIValidator.StreamingMiddleware(next)
	}
	completeMaxBodyBytes := d.MaxOrchestrationCompleteBodyBytes
	if completeMaxBodyBytes == 0 {
		completeMaxBodyBytes = d.MaxJSONBodyBytes
	}

	r.Route("/api/v1", func(r chi.Router) {
		r.NotFound(func(w http.ResponseWriter, r *http.Request) {
			apiroot.WriteError(w, r, apiroot.ErrNotFound)
		})

		// Bootstrap uses its own credentials before schema validation.
		r.With(authH.RequireAdminKey, validate(publicMaxBodyBytes)).Post("/auth/oidc-policies", authH.CreateOIDCPolicy)

		r.Group(func(r chi.Router) {
			r.Use(validate(publicMaxBodyBytes))

			// --- Public: client config + build info ---
			r.Get("/config", cfgH.Config)
			r.Get("/info", cfgH.Info)

			// --- Public: auth endpoints (cookies carry identity) ---
			r.Get("/auth/github", authH.StartRedirect)
			r.Post("/auth/github/start", authH.Start)
			r.Get("/auth/github/callback", authH.Callback)
			r.Get("/auth/me", authH.Me)
			r.Post("/auth/refresh", authH.Refresh)
			r.Post("/auth/logout", authH.Logout)

			// --- Public: report reads ---
			r.Get("/reports", reportsH.List)
			r.Get("/reports/repositories", reportsH.Repositories)
			r.Get("/reports/branch-filters", reportsH.BranchFilters)
			r.Get("/reports/grouped", reportsH.Grouped)
			r.Get("/reports/individual", reportsH.Individual)
			r.Get("/reports/consolidated", reportsH.Consolidated)
			r.Get("/reports/{id}", reportsH.Detail)
			r.Get("/reports/{id}/suites", reportsH.Suites)
			r.Get("/reports/{id}/suites/{suiteID}/specs", reportsH.SuiteSpecs)
			r.Get("/reports/{id}/cases", reportsH.Cases)
			r.Get("/reports/{id}/json", reportsH.JSONFile)
			r.Get("/reports/{id}/search", reportsH.Search)
			r.Post("/reports/history", reportsH.History)

			// --- Public: AI triage verdict lookup ---
			r.Get("/verdicts/by-signature/{fingerprint}", verdictsH.BySignature)

			// --- Public: KPI read endpoints (rate-limited + cached + bulkhead protected) ---
			r.Group(func(r chi.Router) {
				r.Use(kpiLimiter.Middleware)
				r.Get("/kpi/overview", kpiH.Overview)
				r.Get("/kpi/metrics/{metric}", kpiH.MetricDetail)
				r.Get("/kpi/flaky", kpiH.Flaky)
				r.Get("/kpi/tests/{id}", kpiH.TestDetail)
				r.Get("/kpi/triage", kpiH.Triage)
				r.Get("/kpi/triage/{id}", kpiH.TriageDetail)
				r.Get("/kpi/false-red", kpiH.FalseRed)
				r.Get("/kpi/prs/red", kpiH.PRsRed)
				r.Get("/kpi/failures", kpiH.Failures)
				r.Get("/kpi/failures/{id}", kpiH.FailureDetail)
				r.Get("/kpi/summary", kpiH.Summary)
				r.Get("/tests/{id}/state", kpiH.TestState)
			})

			// --- Public: WebSocket (anonymous; the dashboard never attaches creds) ---
			r.Get("/ws", wsH.Events)

			// --- Public: orchestration status snapshot ---
			// The dashboard fetches this without credentials, alongside the public
			// report-reads above. Mutations (begin/checkout/complete/screenshots)
			// stay in the protected group below.
			publicOrchH := &orchapi.Handlers{
				Pool:               d.Pool,
				Store:              d.OrchestrationStore,
				ObjectStore:        d.Store,
				Publisher:          d.OrchestrationPublisher,
				ReportsPublisher:   d.Publisher,
				Logger:             d.Logger,
				LeaseRetentionMs:   60_000,
				MaxScreenshotBytes: 10 * 1024 * 1024,
				StatusRule:         statusRule,
				KPIInvalidator:     kpiStore,
			}
			orchapi.RegisterPublic(r, publicOrchH)
		})

		// --- Protected: writes + admin-ish reads ---
		r.Group(func(r chi.Router) {
			r.Use(authapi.RequireAuth(d.APIKeys, d.Sessions, d.OIDC, d.Policy))
			r.Use(authapi.RequireAuthz(authzMode))
			jsonRoutes := r.With(validate(d.MaxJSONBodyBytes))
			uploadRoutes := r.With(validateUpload)

			// Stateless upload lifecycle: each shard authenticates and registers
			// itself independently; no controller-side coordination is required.
			jsonRoutes.Post("/reports/begin", reportsH.Begin)
			jsonRoutes.Post("/reports/register", reportsH.Register)
			uploadRoutes.Post("/reports/upload/{rid}/{uid}/json", reportsH.UploadJSON)
			uploadRoutes.Post("/reports/upload/{rid}/{uid}/screenshots", reportsH.UploadScreenshots)

			// Legacy single-shot bundle upload (returns 410).
			jsonRoutes.Post("/reports", reportsH.Upload)
			jsonRoutes.Delete("/reports/{id}", reportsH.Delete)

			jsonRoutes.Get("/artifacts/{id}", artifactsH.Get)
			r.With(validate(verdictsapi.MaxCreateBodyBytes)).Post("/verdicts", verdictsH.Create)

			// Test shard orchestration.
			orchH := &orchapi.Handlers{
				Pool:               d.Pool,
				Store:              d.OrchestrationStore,
				ObjectStore:        d.Store,
				Publisher:          d.OrchestrationPublisher,
				ReportsPublisher:   d.Publisher,
				Logger:             d.Logger,
				Refresher:          d.ProjectionRefresher,
				LeaseRetentionMs:   60_000,
				MaxScreenshotBytes: 10 * 1024 * 1024,
				AuthzMode:          authzMode,
				StatusRule:         statusRule,
				KPIInvalidator:     kpiStore,
			}
			orchapi.Register(jsonRoutes, r.With(completeGate(completeSlotCount, completeSlotWait, completeBodyReadTimeout), validate(completeMaxBodyBytes)), uploadRoutes, orchH)
		})
	})

	var webHandler http.Handler
	if webH, err := webui.Handler(); err != nil {
		if d.Logger != nil {
			d.Logger.Warn("embedded web ui disabled", slog.String("error", err.Error()))
		}
	} else {
		webHandler = webH
	}

	redirectPRs := func(w http.ResponseWriter, r *http.Request) {
		target := "/kpi/false-red"
		if r.URL != nil && r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		w.Header().Set("Cache-Control", "no-store")
		http.SetCookie(w, &http.Cookie{
			Name:     "tsio_kpi_from",
			Value:    "prs",
			Path:     "/",
			MaxAge:   60,
			SameSite: http.SameSiteLaxMode,
			Secure:   r.TLS != nil,
		})
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	}
	r.Get("/kpi/prs", redirectPRs)
	r.Get("/kpi/prs/", redirectPRs)

	if d.HTMLViewEnabled && d.Pool != nil {
		htmlH := &htmlpage.Handler{
			Pool: d.Pool,
			Orch: d.OrchestrationStore,
			KPI:  kpiStore,
			Site: htmlpage.SiteInfo{
				ServerVersion:      d.Version,
				CommitSHA:          d.CommitSHA,
				Environment:        d.Environment,
				BuildTime:          d.BuildTime,
				RepoURL:            d.RepoURL,
				GitHubOAuthEnabled: d.OAuth != nil,
			},
			Logger:      d.Logger,
			Fallback:    webHandler,
			StatusRule:  statusRule,
			KPIE2ELanes: d.KPIE2ELanes,
		}
		r.Get("/", htmlH.ServeHome)
		r.Get("/reports", htmlH.ServeHome)
		r.Group(func(r chi.Router) {
			r.Use(kpiLimiter.Middleware)
			r.Get("/kpi", htmlH.ServeKPIOverview)
			r.Get("/kpi/main-pass", htmlH.ServeKPIMetric("main-pass"))
			r.Get("/kpi/first-try", htmlH.ServeKPIMetric("first-try"))
			r.Get("/kpi/run-time", htmlH.ServeKPIMetric("run-time"))
			r.Get("/kpi/false-red", htmlH.ServeKPIFalseRed)
			r.Get("/kpi/flaky", htmlH.ServeKPIFlaky)
			r.Get("/kpi/tests/{id}", htmlH.ServeKPITestDetail)
			r.Get("/kpi/failures", htmlH.ServeKPIFailures)
			r.Get("/kpi/failures/{id}", htmlH.ServeKPIFailureDetail)
			r.Get("/kpi/triage", htmlH.ServeKPITriage)
			r.Get("/kpi/triage/{id}", htmlH.ServeKPITriageDetail)
		})
		r.Get("/reports/fragment/home-live", htmlH.ServeHomeLiveFragment)
		r.Get("/reports/fragment/run-dispatch-live", htmlH.ServeRunDispatchLiveFragment)
		r.Get("/reports/{repo}/{branch}/{sha}/{name}", htmlH.ServeRun)
		r.Get("/reports/{repo}", func(w http.ResponseWriter, r *http.Request) {
			repo := strings.TrimSpace(chi.URLParam(r, "repo"))
			if !htmlpage.IsSafeRepoSegment(repo) {
				http.NotFound(w, r)
				return
			}
			if htmlpage.IsRepoPageSegment(repo) {
				htmlH.ServeRepo(w, r)
				return
			}
			if webHandler != nil {
				webHandler.ServeHTTP(w, r)
				return
			}
			http.NotFound(w, r)
		})
	}

	if webHandler != nil {
		r.NotFound(webHandler.ServeHTTP)
	}

	return r
}
