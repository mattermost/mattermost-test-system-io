// Package config loads the server configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/google/uuid"
	"github.com/joho/godotenv"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/entra"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/storage"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// Config is the fully-resolved runtime configuration.
type Config struct {
	HTTPListenAddr string `env:"TSIO_HTTP_LISTEN_ADDR" envDefault:":8080"`

	// Database connection. Supply either TSIO_DATABASE_URL directly, or the
	// split TSIO_DB_HOST/PORT/USER/PASSWORD/NAME fields — in ECS, the password
	// is injected from Secrets Manager as a separate env var, so a composed
	// URL cannot be written by the task definition. Load() assembles the URL
	// from the split fields when TSIO_DATABASE_URL is unset.
	DatabaseURL   string `env:"TSIO_DATABASE_URL"`
	DBHost        string `env:"TSIO_DB_HOST"`
	DBPort        string `env:"TSIO_DB_PORT" envDefault:"5432"`
	DBUser        string `env:"TSIO_DB_USER"`
	DBPassword    string `env:"TSIO_DB_PASSWORD,unset"`
	DBName        string `env:"TSIO_DB_NAME"`
	DBSSLMode     string `env:"TSIO_DB_SSLMODE" envDefault:"require"`
	DBAutoMigrate bool   `env:"TSIO_DB_AUTO_MIGRATE" envDefault:"true"`
	// Server pool size and per-statement timeout (0 disables the timeout).
	DBMaxConns           int32 `env:"TSIO_DB_MAX_CONNS" envDefault:"20"`
	DBStatementTimeoutMs int   `env:"TSIO_DB_STATEMENT_TIMEOUT_MS" envDefault:"30000"`

	// S3 credentials are optional: when running in ECS/EC2, the AWS SDK picks
	// up credentials from the task role automatically. Explicit keys are used
	// for local dev against MinIO or for S3 accounts that don't match the
	// caller's role.
	S3Endpoint       string `env:"TSIO_S3_ENDPOINT"`
	S3Region         string `env:"TSIO_S3_REGION" envDefault:"us-east-1"`
	S3Bucket         string `env:"TSIO_S3_BUCKET,required"`
	S3AccessKey      string `env:"TSIO_S3_ACCESS_KEY,unset"`
	S3SecretKey      string `env:"TSIO_S3_SECRET_KEY,unset"`
	S3ForcePathStyle bool   `env:"TSIO_S3_FORCE_PATH_STYLE" envDefault:"false"`

	GitHubOAuthClientID     string `env:"TSIO_GITHUB_OAUTH_CLIENT_ID"`
	GitHubOAuthClientSecret string `env:"TSIO_GITHUB_OAUTH_CLIENT_SECRET,unset"`
	GitHubOAuthRedirectURL  string `env:"TSIO_GITHUB_OAUTH_REDIRECT_URL"`

	// Microsoft Entra ID sign-in. Enabled when any TSIO_ENTRA_* is set; then all
	// four are required. The credential is a PEM bundle holding the client
	// certificate and its RSA private key.
	EntraTenantID      string `env:"TSIO_ENTRA_TENANT_ID"`
	EntraClientID      string `env:"TSIO_ENTRA_CLIENT_ID"`
	EntraRedirectURL   string `env:"TSIO_ENTRA_REDIRECT_URL"`
	EntraClientCertPEM string `env:"TSIO_ENTRA_CLIENT_CERT_PEM,unset"`

	GitHubActionsOIDCIssuer string `env:"TSIO_GITHUB_ACTIONS_OIDC_ISSUER" envDefault:"https://token.actions.githubusercontent.com"`
	// Empty audience disables aud-claim validation. Production MUST set this
	// to the server's expected audience to prevent cross-service token replay.
	GitHubActionsOIDCAudience string `env:"TSIO_GITHUB_ACTIONS_OIDC_AUDIENCE" envDefault:""`

	SessionSecret       string        `env:"TSIO_SESSION_SECRET,required,unset"`
	SessionTTL          time.Duration `env:"TSIO_SESSION_TTL" envDefault:"12h"`
	RefreshTokenTTL     time.Duration `env:"TSIO_REFRESH_TOKEN_TTL" envDefault:"720h"`
	APIKeyRotationGrace time.Duration `env:"TSIO_APIKEY_ROTATION_GRACE" envDefault:"24h"`

	// Admin key gates the privileged setup endpoints (e.g.
	// POST /api/v1/auth/oidc-policies). Default is a known-bad placeholder
	// that production MUST override.
	AdminKey string `env:"TSIO_ADMIN_KEY" envDefault:"dev-admin-key-do-not-use-in-production"`

	// Comma-separated `pattern=role` list applied as github_oidc_policies rows
	// at startup (ON CONFLICT DO NOTHING on name). Typically used by ephemeral
	// staging stacks that wipe the DB on each deploy; production seeds via the
	// HTTP admin endpoint instead. Example: "mattermost/*=uploader".
	BootstrapOIDCPolicies string `env:"TSIO_BOOTSTRAP_OIDC_POLICIES"`

	// Route-role and token-repository checks: off | log-only | enforce.
	AuthzMode string `env:"TSIO_AUTHZ_MODE" envDefault:"log-only"`

	// Read-time test status and pass-rate rule: legacy | shared. Applies to
	// pass-rate denominators, orchestration attempt rollups, consolidated title
	// rollups, and SSR/API views; write-time ingest always uses shared rules.
	StatusRule string `env:"TSIO_STATUS_RULE" envDefault:"legacy"`

	// Path the OpenAPI request validator loads at startup. Relative paths are
	// resolved against the process cwd. Production images set this to an
	// absolute path so the file is discoverable regardless of WORKDIR.
	OpenAPISpecPath string `env:"TSIO_OPENAPI_SPEC_PATH" envDefault:"api/openapi.yaml"`

	// Request validation rollout: log (warn on schema failures, still serve) | enforce.
	OpenAPIValidation string `env:"TSIO_OPENAPI_VALIDATION" envDefault:"log"`

	MaxUploadBytes   int64 `env:"TSIO_MAX_UPLOAD_BYTES" envDefault:"1073741824"`  // 1 GiB
	MaxArtifactBytes int64 `env:"TSIO_MAX_ARTIFACT_BYTES" envDefault:"104857600"` // 100 MiB
	// The validator reads JSON bodies whole. A lease completion has a larger
	// budget because workers can include diagnostics for every test attempt.
	MaxJSONBodyBytes                  int64 `env:"TSIO_MAX_JSON_BODY_BYTES" envDefault:"10485760"`                   // 10 MiB
	MaxOrchestrationCompleteBodyBytes int64 `env:"TSIO_MAX_ORCHESTRATION_COMPLETE_BODY_BYTES" envDefault:"67108864"` // 64 MiB

	LogLevel  string `env:"TSIO_LOG_LEVEL" envDefault:"info"`
	LogFormat string `env:"TSIO_LOG_FORMAT" envDefault:"json"` // json | text

	CORSAllowedOrigins []string `env:"TSIO_CORS_ALLOWED_ORIGINS" envSeparator:","`

	// Optional comma-separated E2E lane override for KPI 2 (PR false-red rate).
	// Entries may be "owner/repo:lane" or "lane". When unset, uses kpi_e2e_lanes.
	KPIE2ELanes []string `env:"TSIO_KPI_E2E_LANES" envSeparator:","`

	// KPI high-load protection defaults. Zero/negative disables the corresponding layer.
	KPICacheTTL              time.Duration `env:"TSIO_KPI_CACHE_TTL" envDefault:"60s"`
	KPIMaxConcurrent         int           `env:"TSIO_KPI_MAX_CONCURRENT" envDefault:"10"`
	KPIRateLimitPerMin       int           `env:"TSIO_KPI_RATE_LIMIT_PER_MIN" envDefault:"180"`
	KPINightlyRebuildEnabled bool          `env:"TSIO_KPI_NIGHTLY_REBUILD_ENABLED" envDefault:"true"`
	KPINightlyRebuildHourUTC int           `env:"TSIO_KPI_NIGHTLY_REBUILD_HOUR_UTC" envDefault:"3"`
	KPINightlyRebuildWindow  time.Duration `env:"TSIO_KPI_NIGHTLY_REBUILD_WINDOW" envDefault:"2160h"` // 90d

	// Client-facing tunables surfaced via GET /api/v1/config.
	UploadTimeoutMs int  `env:"TSIO_UPLOAD_TIMEOUT_MS" envDefault:"3600000"` // 1h
	HTMLViewEnabled bool `env:"TSIO_HTML_VIEW_ENABLED" envDefault:"true"`
	SearchMinLength int  `env:"TSIO_SEARCH_MIN_LENGTH" envDefault:"3"`

	// Build metadata surfaced via GET /api/v1/info. Typically set via ldflags
	// in apps/server/cmd/tsio/main.go; these env vars allow overrides for tests.
	Environment string `env:"TSIO_ENVIRONMENT" envDefault:"development"`
	RepoURL     string `env:"TSIO_REPO_URL" envDefault:"https://github.com/mattermost/mattermost-test-system-io"`
}

// Load reads .env (best-effort; searches upward from CWD), then parses the
// process environment into Config.
func Load() (Config, error) {
	loadDotenv()

	var cfg Config
	if err := env.Parse(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse env: %w", err)
	}
	if cfg.DatabaseURL == "" {
		assembled, err := assembleDatabaseURL(cfg)
		if err != nil {
			return Config{}, err
		}
		cfg.DatabaseURL = assembled
	}
	// Clear split fields now that DatabaseURL is set; the password in
	// particular should not linger on the struct after load.
	cfg.DBHost, cfg.DBPort, cfg.DBUser, cfg.DBPassword, cfg.DBName, cfg.DBSSLMode = "", "", "", "", "", ""
	if len(cfg.CORSAllowedOrigins) == 0 {
		// Dev fallback: Vite dev server at :3000. Production sets
		// TSIO_CORS_ALLOWED_ORIGINS explicitly.
		cfg.CORSAllowedOrigins = []string{"http://localhost:3000", "http://127.0.0.1:3000"}
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadDatabaseURL loads .env (best-effort) and resolves only the database
// connection URL from TSIO_DATABASE_URL or split TSIO_DB_* variables without
// requiring server-only settings like TSIO_S3_BUCKET or TSIO_SESSION_SECRET.
func LoadDatabaseURL() (string, error) {
	loadDotenv()

	var dbCfg struct {
		DatabaseURL string `env:"TSIO_DATABASE_URL"`
		DBHost      string `env:"TSIO_DB_HOST"`
		DBPort      string `env:"TSIO_DB_PORT" envDefault:"5432"`
		DBUser      string `env:"TSIO_DB_USER"`
		DBPassword  string `env:"TSIO_DB_PASSWORD,unset"`
		DBName      string `env:"TSIO_DB_NAME"`
		DBSSLMode   string `env:"TSIO_DB_SSLMODE" envDefault:"require"`
	}
	if err := env.Parse(&dbCfg); err != nil {
		return "", fmt.Errorf("parse db env: %w", err)
	}
	if dbCfg.DatabaseURL != "" {
		return dbCfg.DatabaseURL, nil
	}
	return assembleDatabaseURL(Config{
		DBHost:     dbCfg.DBHost,
		DBPort:     dbCfg.DBPort,
		DBUser:     dbCfg.DBUser,
		DBPassword: dbCfg.DBPassword,
		DBName:     dbCfg.DBName,
		DBSSLMode:  dbCfg.DBSSLMode,
	})
}

// LoadStorageConfig loads .env (best-effort) and resolves only the TSIO_S3_*
// object-store settings without requiring server-only settings like
// TSIO_DATABASE_URL or TSIO_SESSION_SECRET. TSIO_S3_BUCKET is required.
func LoadStorageConfig() (storage.Config, error) {
	loadDotenv()

	var s3Cfg struct {
		Endpoint       string `env:"TSIO_S3_ENDPOINT"`
		Region         string `env:"TSIO_S3_REGION" envDefault:"us-east-1"`
		Bucket         string `env:"TSIO_S3_BUCKET"`
		AccessKey      string `env:"TSIO_S3_ACCESS_KEY,unset"`
		SecretKey      string `env:"TSIO_S3_SECRET_KEY,unset"`
		ForcePathStyle bool   `env:"TSIO_S3_FORCE_PATH_STYLE" envDefault:"false"`
	}
	if err := env.Parse(&s3Cfg); err != nil {
		return storage.Config{}, fmt.Errorf("parse s3 env: %w", err)
	}
	if s3Cfg.Bucket == "" {
		return storage.Config{}, errors.New("TSIO_S3_BUCKET is not set")
	}
	return storage.Config(s3Cfg), nil
}

// assembleDatabaseURL builds a postgres:// DSN from the split TSIO_DB_* fields.
// Returns an error if any required part is missing — callers that supply
// TSIO_DATABASE_URL directly never reach this path.
func assembleDatabaseURL(cfg Config) (string, error) {
	missing := []string{}
	if cfg.DBHost == "" {
		missing = append(missing, "TSIO_DB_HOST")
	}
	if cfg.DBUser == "" {
		missing = append(missing, "TSIO_DB_USER")
	}
	if cfg.DBPassword == "" {
		missing = append(missing, "TSIO_DB_PASSWORD")
	}
	if cfg.DBName == "" {
		missing = append(missing, "TSIO_DB_NAME")
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("TSIO_DATABASE_URL is not set and the following split fields are also missing: %v", missing)
	}
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(cfg.DBUser, cfg.DBPassword),
		Host:   cfg.DBHost + ":" + cfg.DBPort,
		Path:   "/" + cfg.DBName,
	}
	q := u.Query()
	q.Set("sslmode", cfg.DBSSLMode)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// loadDotenv looks for a `.env` file in CWD and then in up to three parent
// directories (handy when running `go run ./cmd/tsio` from apps/server while
// the `.env` lives at the repo root). Silently ignored if not found.
func loadDotenv() {
	dir, err := os.Getwd()
	if err != nil {
		return
	}
	for range 4 {
		candidate := filepath.Join(dir, ".env")
		if _, err := os.Stat(candidate); err == nil {
			_ = godotenv.Load(candidate)
			return
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return
		}
		dir = parent
	}
}

func (c Config) validate() error {
	switch c.LogFormat {
	case "json", "text":
	default:
		return fmt.Errorf("invalid TSIO_LOG_FORMAT %q (want json|text)", c.LogFormat)
	}
	switch c.AuthzMode {
	case "off", "log-only", "enforce":
	default:
		return fmt.Errorf("invalid TSIO_AUTHZ_MODE %q (want off|log-only|enforce)", c.AuthzMode)
	}
	if _, err := teststatus.ParseRule(c.StatusRule); err != nil {
		return fmt.Errorf("invalid TSIO_STATUS_RULE %q (want legacy|shared)", c.StatusRule)
	}
	switch c.OpenAPIValidation {
	case "log", "enforce":
	default:
		return fmt.Errorf("invalid TSIO_OPENAPI_VALIDATION %q (want log|enforce)", c.OpenAPIValidation)
	}
	if c.MaxUploadBytes <= 0 {
		return errors.New("TSIO_MAX_UPLOAD_BYTES must be > 0")
	}
	if c.MaxArtifactBytes <= 0 {
		return errors.New("TSIO_MAX_ARTIFACT_BYTES must be > 0")
	}
	if c.MaxJSONBodyBytes <= 0 {
		return errors.New("TSIO_MAX_JSON_BODY_BYTES must be > 0")
	}
	if c.MaxOrchestrationCompleteBodyBytes <= 0 {
		return errors.New("TSIO_MAX_ORCHESTRATION_COMPLETE_BODY_BYTES must be > 0")
	}
	if c.KPICacheTTL > 0 && (c.KPICacheTTL < 60*time.Second || c.KPICacheTTL > 120*time.Second) {
		return errors.New("TSIO_KPI_CACHE_TTL must be <= 0 (disabled) or between 60s and 120s")
	}
	if c.KPINightlyRebuildHourUTC < 0 || c.KPINightlyRebuildHourUTC > 23 {
		return fmt.Errorf("TSIO_KPI_NIGHTLY_REBUILD_HOUR_UTC must be between 0 and 23, got %d", c.KPINightlyRebuildHourUTC)
	}
	if c.KPINightlyRebuildWindow < 0 {
		return errors.New("TSIO_KPI_NIGHTLY_REBUILD_WINDOW must be >= 0")
	}
	if c.Environment == "production" || c.Environment == "staging" {
		if c.GitHubActionsOIDCAudience == "" {
			return errors.New("TSIO_GITHUB_ACTIONS_OIDC_AUDIENCE must be set when TSIO_ENVIRONMENT is production or staging")
		}
		if c.GitHubActionsOIDCIssuer != githubActionsOIDCIssuer {
			return fmt.Errorf("TSIO_GITHUB_ACTIONS_OIDC_ISSUER must be %s when TSIO_ENVIRONMENT is production or staging", githubActionsOIDCIssuer)
		}
		if c.GitHubOAuthClientID != "" {
			return errors.New("TSIO_GITHUB_OAUTH_CLIENT_ID must be empty when TSIO_ENVIRONMENT is production or staging")
		}
	}
	return c.validateEntra()
}

func (c Config) validateEntra() error {
	settings := []struct{ name, value string }{
		{"TSIO_ENTRA_TENANT_ID", c.EntraTenantID},
		{"TSIO_ENTRA_CLIENT_ID", c.EntraClientID},
		{"TSIO_ENTRA_REDIRECT_URL", c.EntraRedirectURL},
		{"TSIO_ENTRA_CLIENT_CERT_PEM", c.EntraClientCertPEM},
	}
	var missing []string
	for _, s := range settings {
		if s.value == "" {
			missing = append(missing, s.name)
		}
	}
	if len(missing) == len(settings) {
		return nil
	}
	if len(missing) > 0 {
		return fmt.Errorf("TSIO_ENTRA_* must be set together; missing %v", missing)
	}
	if id, err := uuid.Parse(c.EntraTenantID); err != nil || id.String() != c.EntraTenantID {
		// Lowercase only: the pinned issuer and the tid check compare exactly, and Entra emits lowercase.
		return fmt.Errorf("TSIO_ENTRA_TENANT_ID %q must be a lowercase tenant GUID", c.EntraTenantID)
	}
	u, err := url.Parse(c.EntraRedirectURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("TSIO_ENTRA_REDIRECT_URL %q must be an absolute URL", c.EntraRedirectURL)
	}
	loopback := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback) {
		return errors.New("TSIO_ENTRA_REDIRECT_URL must be https unless the host is localhost or 127.0.0.1")
	}
	if _, err := entra.ParseCredential([]byte(c.EntraClientCertPEM)); err != nil && !errors.Is(err, entra.ErrCertificateExpired) {
		return fmt.Errorf("TSIO_ENTRA_CLIENT_CERT_PEM: %w", err)
	}
	return nil
}

const githubActionsOIDCIssuer = "https://token.actions.githubusercontent.com"
