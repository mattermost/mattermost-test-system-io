package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/config"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/db"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

type kpiRebuildFlags struct {
	window      string
	since       string
	until       string
	repo        string
	batchSize   int
	maxBatches  int
	sleep       time.Duration
	staleOnly   bool
	dryRun      bool
	format      string
	databaseURL string
}

func newKPICmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "kpi",
		Short: "KPI rollup maintenance commands",
	}
	cmd.AddCommand(kpiRebuildCmd())
	return cmd
}

func kpiRebuildCmd() *cobra.Command {
	var flags kpiRebuildFlags
	c := &cobra.Command{
		Use:   "rebuild",
		Short: "Rebuild pre-aggregated KPI rollups over a lookback window or date range",
		Long: `Rebuild incrementally recomputes kpi_group_rollups, kpi_daily_lane_metrics,
kpi_daily_signature_metrics, kpi_test_commit_outcomes, and kpi_daily_test_executions
in batches without truncating rollup tables, preserving pruned orchestration metadata.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts, err := buildKPIRebuildOptions(flags, time.Now().UTC())
			if err != nil {
				return err
			}
			dsn, err := resolveShadowDatabaseURL(flags.databaseURL, os.Getenv, config.LoadDatabaseURL)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			pool, err := db.NewPool(ctx, dsn)
			if err != nil {
				return err
			}
			defer pool.Close()

			opts.Logger = slog.Default()
			summary, err := kpi.RebuildGroupRollups(ctx, pool, opts)
			if err != nil {
				return err
			}
			if err := renderKPIRebuildSummary(cmd.OutOrStdout(), summary, flags.format); err != nil {
				return err
			}
			if summary.GroupsFailed > 0 {
				return fmt.Errorf("kpi rebuild: %d group(s) failed to refresh", summary.GroupsFailed)
			}
			return nil
		},
	}

	c.Flags().StringVar(&flags.window, "window", "90d", "Lookback window when --since is unset (e.g. 7d, 30d, 90d, 6m, 2160h, or 'all')")
	c.Flags().StringVar(&flags.since, "since", "", "Include report_groups created at or after this RFC3339 or YYYY-MM-DD timestamp (UTC)")
	c.Flags().StringVar(&flags.until, "until", "", "Include report_groups created before this RFC3339 or YYYY-MM-DD timestamp (UTC)")
	c.Flags().StringVar(&flags.repo, "repo", "", "Optional repository filter (e.g. mattermost/mattermost)")
	c.Flags().IntVar(&flags.batchSize, "batch-size", 100, "Groups per keyset batch (1..1000)")
	c.Flags().IntVar(&flags.maxBatches, "max-batches", 0, "Maximum number of batches to run (0 = unlimited)")
	c.Flags().DurationVar(&flags.sleep, "sleep", 50*time.Millisecond, "Pause between batches to avoid saturating Postgres")
	c.Flags().BoolVar(&flags.staleOnly, "stale-only", false, "Only rebuild report_groups marked stale or unrefreshed")
	c.Flags().BoolVar(&flags.dryRun, "dry-run", false, "Scan and count matching groups without modifying rollups")
	c.Flags().StringVar(&flags.format, "format", "text", "Output format: text | json")
	c.Flags().StringVar(&flags.databaseURL, "database-url", "", "PostgreSQL connection URL override")
	return c
}

func buildKPIRebuildOptions(flags kpiRebuildFlags, now time.Time) (kpi.RebuildOptions, error) {
	if flags.batchSize < 1 || flags.batchSize > 1000 {
		return kpi.RebuildOptions{}, fmt.Errorf("--batch-size must be in [1, 1000], got %d", flags.batchSize)
	}
	if flags.maxBatches < 0 {
		return kpi.RebuildOptions{}, fmt.Errorf("--max-batches must be >= 0, got %d", flags.maxBatches)
	}
	if flags.sleep < 0 {
		return kpi.RebuildOptions{}, fmt.Errorf("--sleep must be >= 0, got %v", flags.sleep)
	}
	switch flags.format {
	case "text", formatJSON:
	default:
		return kpi.RebuildOptions{}, fmt.Errorf("--format must be text or json, got %q", flags.format)
	}

	since, err := parseTimeFlag("--since", flags.since)
	if err != nil {
		return kpi.RebuildOptions{}, err
	}
	until, err := parseTimeFlag("--until", flags.until)
	if err != nil {
		return kpi.RebuildOptions{}, err
	}
	if since == nil && strings.TrimSpace(flags.window) != "" && !strings.EqualFold(strings.TrimSpace(flags.window), "all") {
		win := strings.TrimSpace(flags.window)
		var d time.Duration
		if strings.EqualFold(win, kpi.Window6m) {
			d = 180 * 24 * time.Hour
		} else {
			var parseErr error
			d, parseErr = parseRetention(win)
			if parseErr != nil {
				return kpi.RebuildOptions{}, fmt.Errorf("--window: %w", parseErr)
			}
		}
		t := now.UTC().Add(-d)
		since = &t
	}
	if since != nil && until != nil && !since.Before(*until) {
		return kpi.RebuildOptions{}, fmt.Errorf("--since (%s) must be before --until (%s)", since.Format(time.RFC3339), until.Format(time.RFC3339))
	}

	return kpi.RebuildOptions{
		Since:      since,
		Until:      until,
		Repository: strings.TrimSpace(flags.repo),
		BatchSize:  flags.batchSize,
		MaxBatches: flags.maxBatches,
		Sleep:      flags.sleep,
		StaleOnly:  flags.staleOnly,
		DryRun:     flags.dryRun,
	}, nil
}

func renderKPIRebuildSummary(w io.Writer, s kpi.RebuildSummary, format string) error {
	if format == formatJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(s)
	}
	_, err := fmt.Fprintf(
		w,
		"KPI rebuild complete: dry_run=%v skipped_locked=%v scanned=%d rebuilt=%d failed=%d batches=%d duration_ms=%d\n",
		s.DryRun, s.SkippedLocked, s.GroupsScanned, s.GroupsRebuilt, s.GroupsFailed, s.BatchesRun, s.DurationMs,
	)
	return err
}
