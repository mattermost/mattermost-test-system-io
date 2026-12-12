package config

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/storage"
)

const enforceMode = "enforce"

func isolateConfigEnv(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "TSIO_") {
			t.Setenv(k, "")
		}
	}
}

func TestValidate_defaults(t *testing.T) {
	c := Config{
		LogFormat:                         "json",
		AuthzMode:                         "log-only",
		StatusRule:                        "legacy",
		OpenAPIValidation:                 "log",
		MaxUploadBytes:                    1024,
		MaxArtifactBytes:                  512,
		MaxJSONBodyBytes:                  256,
		MaxOrchestrationCompleteBodyBytes: 512,
	}
	if err := c.validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestValidate_rejectsBadAuthzMode(t *testing.T) {
	c := Config{LogFormat: "json", AuthzMode: "strict", OpenAPIValidation: "log", StatusRule: "legacy", MaxUploadBytes: 1, MaxArtifactBytes: 1, MaxJSONBodyBytes: 256, MaxOrchestrationCompleteBodyBytes: 512}
	if err := c.validate(); err == nil {
		t.Fatal("expected error for bad authz mode")
	}
}

func TestValidate_statusRule(t *testing.T) {
	for _, rule := range []string{"legacy", "shared"} {
		c := Config{LogFormat: "json", AuthzMode: "log-only", OpenAPIValidation: "log", StatusRule: rule, MaxUploadBytes: 1, MaxArtifactBytes: 1, MaxJSONBodyBytes: 256, MaxOrchestrationCompleteBodyBytes: 512}
		if err := c.validate(); err != nil {
			t.Fatalf("validate(%q): %v", rule, err)
		}
	}
	for _, bad := range []string{"", "canonical", "SHARED"} {
		c := Config{LogFormat: "json", AuthzMode: "log-only", OpenAPIValidation: "log", StatusRule: bad, MaxUploadBytes: 1, MaxArtifactBytes: 1, MaxJSONBodyBytes: 256, MaxOrchestrationCompleteBodyBytes: 512}
		if err := c.validate(); err == nil {
			t.Fatalf("expected error for bad status rule %q", bad)
		}
	}
}

func TestValidate_rejectsBadLogFormat(t *testing.T) {
	c := Config{LogFormat: "xml", AuthzMode: "log-only", OpenAPIValidation: "log", StatusRule: "legacy", MaxUploadBytes: 1, MaxArtifactBytes: 1, MaxJSONBodyBytes: 256, MaxOrchestrationCompleteBodyBytes: 512}
	if err := c.validate(); err == nil {
		t.Fatal("expected error for bad log format")
	}
}

func TestValidate_openAPIValidationMode(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		wantErr bool
	}{
		{"log", false},
		{"enforce", false},
		{"", true},
		{"off", true},
		{"Enforce", true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			c := Config{
				LogFormat: "json", AuthzMode: "log-only", OpenAPIValidation: tc.mode, StatusRule: "legacy",
				MaxUploadBytes: 1, MaxArtifactBytes: 1, MaxJSONBodyBytes: 1, MaxOrchestrationCompleteBodyBytes: 1,
			}
			if err := c.validate(); (err != nil) != tc.wantErr {
				t.Fatalf("validate(%q) err = %v, wantErr %v", tc.mode, err, tc.wantErr)
			}
		})
	}
}

func validConfig() Config {
	return Config{
		LogFormat: "json", AuthzMode: "log-only", OpenAPIValidation: "log", StatusRule: "legacy",
		MaxUploadBytes: 1, MaxArtifactBytes: 1, MaxJSONBodyBytes: 1, MaxOrchestrationCompleteBodyBytes: 1,
	}
}

func TestValidate_rejectsNonPositiveSizes(t *testing.T) {
	for _, tc := range []struct {
		setting string
		mutate  func(*Config)
	}{
		{"TSIO_MAX_UPLOAD_BYTES", func(c *Config) { c.MaxUploadBytes = 0 }},
		{"TSIO_MAX_ARTIFACT_BYTES", func(c *Config) { c.MaxArtifactBytes = -1 }},
		{"TSIO_MAX_JSON_BODY_BYTES", func(c *Config) { c.MaxJSONBodyBytes = 0 }},
		{"TSIO_MAX_ORCHESTRATION_COMPLETE_BODY_BYTES", func(c *Config) { c.MaxOrchestrationCompleteBodyBytes = 0 }},
	} {
		t.Run(tc.setting, func(t *testing.T) {
			c := validConfig()
			tc.mutate(&c)
			err := c.validate()
			if err == nil || !strings.Contains(err.Error(), tc.setting) {
				t.Fatalf("validate err = %v, want error naming %s", err, tc.setting)
			}
		})
	}
}

func TestLoad_readsEnv(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("TSIO_DATABASE_URL", "postgres://user:pass@localhost/db?sslmode=disable")
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_S3_ACCESS_KEY", "minioadmin")
	t.Setenv("TSIO_S3_SECRET_KEY", "minioadmin")
	t.Setenv("TSIO_SESSION_SECRET", "test-secret")
	t.Setenv("TSIO_LOG_LEVEL", "debug")
	t.Setenv("TSIO_LOG_FORMAT", "text")
	t.Setenv("TSIO_SESSION_TTL", "48h")
	t.Setenv("TSIO_KPI_E2E_LANES", "")
	if err := os.Unsetenv("TSIO_KPI_E2E_LANES"); err != nil {
		t.Fatalf("Unsetenv TSIO_KPI_E2E_LANES: %v", err)
	}
	t.Setenv("TSIO_OPENAPI_VALIDATION", enforceMode)
	t.Chdir(t.TempDir())

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DatabaseURL == "" {
		t.Error("DatabaseURL empty")
	}
	if cfg.S3Bucket != "reports" {
		t.Errorf("S3Bucket = %q", cfg.S3Bucket)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q", cfg.LogLevel)
	}
	if cfg.LogFormat != "text" {
		t.Errorf("LogFormat = %q", cfg.LogFormat)
	}
	if cfg.SessionTTL != 48*time.Hour {
		t.Errorf("SessionTTL = %v", cfg.SessionTTL)
	}
	if cfg.OpenAPIValidation != enforceMode {
		t.Errorf("OpenAPIValidation = %q", cfg.OpenAPIValidation)
	}
	if cfg.S3Region != "us-east-1" {
		t.Errorf("S3Region default = %q", cfg.S3Region)
	}
	if !cfg.DBAutoMigrate {
		t.Error("DBAutoMigrate should default to true")
	}
	if cfg.StatusRule != "legacy" {
		t.Errorf("StatusRule default = %q, want legacy", cfg.StatusRule)
	}
	if len(cfg.KPIE2ELanes) != 0 {
		t.Errorf("KPIE2ELanes default = %v, want empty", cfg.KPIE2ELanes)
	}
	if cfg.KPICacheTTL != 60*time.Second {
		t.Errorf("KPICacheTTL default = %v, want 60s", cfg.KPICacheTTL)
	}
	if !cfg.KPINightlyRebuildEnabled || cfg.KPINightlyRebuildHourUTC != 3 || cfg.KPINightlyRebuildWindow != 2160*time.Hour {
		t.Errorf("nightly rebuild defaults = (enabled=%v, hour=%d, win=%v), want (true, 3, 2160h)",
			cfg.KPINightlyRebuildEnabled, cfg.KPINightlyRebuildHourUTC, cfg.KPINightlyRebuildWindow)
	}
}

func TestValidate_kpiCacheTTLAndNightlyRebuild(t *testing.T) {
	base := func() Config {
		return Config{
			LogFormat:                         "json",
			AuthzMode:                         "log-only",
			OpenAPIValidation:                 "log",
			StatusRule:                        "legacy",
			MaxUploadBytes:                    1024,
			MaxArtifactBytes:                  512,
			MaxJSONBodyBytes:                  256,
			MaxOrchestrationCompleteBodyBytes: 512,
		}
	}

	for _, validTTL := range []time.Duration{0, -1 * time.Second, 60 * time.Second, 90 * time.Second, 120 * time.Second} {
		c := base()
		c.KPICacheTTL = validTTL
		if err := c.validate(); err != nil {
			t.Fatalf("KPICacheTTL=%v unexpected error: %v", validTTL, err)
		}
	}
	for _, badTTL := range []time.Duration{30 * time.Second, 121 * time.Second} {
		c := base()
		c.KPICacheTTL = badTTL
		if err := c.validate(); err == nil {
			t.Fatalf("KPICacheTTL=%v expected validation error", badTTL)
		}
	}

	for _, badHour := range []int{-1, 24} {
		c := base()
		c.KPINightlyRebuildHourUTC = badHour
		if err := c.validate(); err == nil {
			t.Fatalf("KPINightlyRebuildHourUTC=%d expected validation error", badHour)
		}
	}
	c := base()
	c.KPINightlyRebuildWindow = -time.Hour
	if err := c.validate(); err == nil {
		t.Fatal("negative KPINightlyRebuildWindow expected validation error")
	}
}

func TestLoad_kpiE2ELanes(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("TSIO_DATABASE_URL", "postgres://user:pass@localhost/db?sslmode=disable")
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_SESSION_SECRET", "test-secret")
	t.Setenv("TSIO_KPI_E2E_LANES", "mattermost/mattermost:playwright-full,desktop-pr")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.KPIE2ELanes) != 2 || cfg.KPIE2ELanes[0] != "mattermost/mattermost:playwright-full" || cfg.KPIE2ELanes[1] != "desktop-pr" {
		t.Fatalf("KPIE2ELanes = %v", cfg.KPIE2ELanes)
	}
}

func TestLoad_statusRule(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("TSIO_DATABASE_URL", "postgres://user:pass@localhost/db?sslmode=disable")
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_SESSION_SECRET", "test-secret")
	t.Setenv("TSIO_STATUS_RULE", "shared")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load(shared): %v", err)
	}
	if cfg.StatusRule != "shared" {
		t.Fatalf("StatusRule = %q, want shared", cfg.StatusRule)
	}

	t.Setenv("TSIO_SESSION_SECRET", "test-secret")
	t.Setenv("TSIO_STATUS_RULE", "invalid")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "TSIO_STATUS_RULE") {
		t.Fatalf("expected Load() to fail fast on invalid TSIO_STATUS_RULE, got %v", err)
	}
}

func TestLoad_openAPIValidationDefaultsToLog(t *testing.T) {
	t.Setenv("TSIO_DATABASE_URL", "postgres://user:pass@localhost/db?sslmode=disable")
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_SESSION_SECRET", "test-secret")
	t.Setenv("TSIO_OPENAPI_VALIDATION", "")
	t.Chdir(t.TempDir())

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.OpenAPIValidation != "log" {
		t.Errorf("OpenAPIValidation default = %q", cfg.OpenAPIValidation)
	}
}

func TestLoad_assemblesDatabaseURLFromParts(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("TSIO_DB_HOST", "db.internal")
	t.Setenv("TSIO_DB_PORT", "5433")
	t.Setenv("TSIO_DB_USER", "tsio")
	t.Setenv("TSIO_DB_PASSWORD", "p@ss/w:ord")
	t.Setenv("TSIO_DB_NAME", "tsio")
	t.Setenv("TSIO_DB_SSLMODE", "disable")
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_SESSION_SECRET", "test-secret")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := "postgres://tsio:p%40ss%2Fw%3Aord@db.internal:5433/tsio?sslmode=disable"
	if cfg.DatabaseURL != want {
		t.Errorf("DatabaseURL = %q, want %q", cfg.DatabaseURL, want)
	}
	if cfg.DBPassword != "" {
		t.Error("split DBPassword should be cleared after assembly")
	}
}

func TestLoad_directURLWinsOverParts(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("TSIO_DATABASE_URL", "postgres://direct@host/db")
	t.Setenv("TSIO_DB_HOST", "should-be-ignored")
	t.Setenv("TSIO_DB_USER", "ignored")
	t.Setenv("TSIO_DB_PASSWORD", "ignored")
	t.Setenv("TSIO_DB_NAME", "ignored")
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_SESSION_SECRET", "test-secret")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DatabaseURL != "postgres://direct@host/db" {
		t.Errorf("DatabaseURL = %q (should match TSIO_DATABASE_URL verbatim)", cfg.DatabaseURL)
	}
}

func TestLoad_missingDatabaseConfigErrors(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_SESSION_SECRET", "test-secret")

	if _, err := Load(); err == nil {
		t.Fatal("expected error when neither TSIO_DATABASE_URL nor split fields are set")
	}
}

func TestLoad_partialDatabasePartsErrors(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("TSIO_DB_HOST", "db.internal")
	t.Setenv("TSIO_DB_USER", "tsio")
	// Missing TSIO_DB_PASSWORD and TSIO_DB_NAME.
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_SESSION_SECRET", "test-secret")

	if _, err := Load(); err == nil {
		t.Fatal("expected error when some but not all split DB fields are set")
	}
}

func TestLoad_s3KeysOptional(t *testing.T) {
	isolateConfigEnv(t)
	// S3 keys are optional so the AWS SDK can fall back to ECS task-role
	// credentials. Load() must succeed without them.
	t.Setenv("TSIO_DATABASE_URL", "postgres://user:pass@localhost/db?sslmode=disable")
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_SESSION_SECRET", "test-secret")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.S3AccessKey != "" || cfg.S3SecretKey != "" {
		t.Errorf("expected empty S3 keys, got access=%q secret=%q", cfg.S3AccessKey, cfg.S3SecretKey)
	}
}

func TestLoadDatabaseURL_splitFieldsWithoutServerSecrets(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("TSIO_DB_HOST", "db.internal")
	t.Setenv("TSIO_DB_PORT", "5433")
	t.Setenv("TSIO_DB_USER", "tsio")
	t.Setenv("TSIO_DB_PASSWORD", "p@ss/w:ord")
	t.Setenv("TSIO_DB_NAME", "tsio")
	t.Setenv("TSIO_DB_SSLMODE", "disable")

	dsn, err := LoadDatabaseURL()
	if err != nil {
		t.Fatalf("LoadDatabaseURL: %v", err)
	}
	want := "postgres://tsio:p%40ss%2Fw%3Aord@db.internal:5433/tsio?sslmode=disable"
	if dsn != want {
		t.Errorf("LoadDatabaseURL = %q, want %q", dsn, want)
	}
}

func TestLoadStorageConfig_withoutServerSecrets(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("TSIO_S3_ENDPOINT", "http://minio:9000")
	t.Setenv("TSIO_S3_REGION", "")
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_S3_ACCESS_KEY", "ak")
	t.Setenv("TSIO_S3_SECRET_KEY", "sk")
	t.Setenv("TSIO_S3_FORCE_PATH_STYLE", "true")

	cfg, err := LoadStorageConfig()
	if err != nil {
		t.Fatalf("LoadStorageConfig: %v", err)
	}
	want := storage.Config{
		Endpoint: "http://minio:9000", Region: "us-east-1", Bucket: "reports",
		AccessKey: "ak", SecretKey: "sk", ForcePathStyle: true,
	}
	if cfg != want {
		t.Errorf("LoadStorageConfig = %+v, want %+v", cfg, want)
	}
}

func TestLoadStorageConfig_requiresBucket(t *testing.T) {
	isolateConfigEnv(t)
	if _, err := LoadStorageConfig(); err == nil || !strings.Contains(err.Error(), "TSIO_S3_BUCKET") {
		t.Fatalf("expected TSIO_S3_BUCKET error, got %v", err)
	}
}

func TestLoadStorageConfig_rejectsBadForcePathStyle(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("TSIO_S3_BUCKET", "reports")
	t.Setenv("TSIO_S3_FORCE_PATH_STYLE", "maybe")
	if _, err := LoadStorageConfig(); err == nil {
		t.Fatal("expected parse error for invalid TSIO_S3_FORCE_PATH_STYLE")
	}
}
