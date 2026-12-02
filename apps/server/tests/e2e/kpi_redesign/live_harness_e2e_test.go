//go:build e2e
// +build e2e

package kpiredesign

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

// TestKpiRedesignLiveServer boots a real Postgres 18.3 + Go HTTP server seeded
// with TSIO_LIVE_PROFILE (empty-db | single-run | seeded-90d) for live Playwright runs.
// Skipped automatically unless TSIO_KPI_LIVE_SERVER=1 is set.
func TestKpiRedesignLiveServer(t *testing.T) {
	if os.Getenv("TSIO_KPI_LIVE_SERVER") != "1" {
		t.Skip("set TSIO_KPI_LIVE_SERVER=1 to run the live Playwright server harness")
	}

	ctx := context.Background()
	refNow := time.Now().UTC()
	opts := []testenv.Option{
		testenv.WithReaperDisabled(),
		testenv.WithHTMLView(),
		testenv.WithKPICacheTTL(60 * time.Second),
	}
	if rawNow := strings.TrimSpace(os.Getenv("TSIO_LIVE_REF_NOW")); rawNow != "" {
		parsed, parseErr := time.Parse(time.RFC3339, rawNow)
		if parseErr != nil {
			t.Fatalf("parse TSIO_LIVE_REF_NOW %q: %v", rawNow, parseErr)
		}
		refNow = parsed.UTC()
		opts = append(opts, testenv.WithKPINow(func() time.Time { return refNow }))
	}
	env := testenv.Start(t, opts...)

	profile := os.Getenv("TSIO_LIVE_PROFILE")
	if profile == "" {
		profile = "seeded-90d"
	}

	var (
		manifest SeedManifest
		err      error
	)
	switch profile {
	case "empty-db":
		manifest, err = SeedEmpty(ctx, env.Pool)
	case "single-run":
		manifest, err = SeedSingleRun(ctx, env.Pool, refNow)
	case "seeded-90d":
		manifest, err = Seed90DayMultiRepo(ctx, env.Pool, refNow)
	default:
		t.Fatalf("unsupported TSIO_LIVE_PROFILE %q", profile)
	}
	if err != nil {
		t.Fatalf("seed profile %s: %v", profile, err)
	}

	payload, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	fmt.Printf("TSIO_BASE_URL=%s\n", env.ServerURL)
	fmt.Printf("TSIO_MANIFEST=%s\n", string(payload))

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
}
