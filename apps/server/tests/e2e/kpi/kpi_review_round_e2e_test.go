//go:build e2e
// +build e2e

package kpie2e

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

// A metric detail request for a stage the metric does not cover must come back empty in
// every panel, not empty in the hero beside populated lanes, reasons and runs.
func TestKPI_MetricDetailAppliesRequestedStageToEveryPanel(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()

	const repo = "mattermost/mattermost"
	testID := insertTest(t, ctx, env.Pool, repo, "playwright", "h:stage-main", "Stage > main only")
	sigID := insertFailureSig(t, ctx, env, "fp-stage-main")
	gid := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "playwright-main", Status: "completed",
		Repo: repo, Branch: "master", Commit: "stage-main-sha", RunID: "stage-main-1", Attempt: "1",
		Stage: "main", CreatedAt: now.Add(-2 * time.Hour),
	})
	rid := insertReport(t, ctx, env.Pool, gid, "playwright-main", "")
	sid := insertSuite(t, ctx, env.Pool, rid, "S")
	insertCaseWithSig(t, ctx, env.Pool, sid, testID, sigID, "t", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gid)

	for _, tc := range []struct {
		name      string
		query     string
		wantItems bool
	}{
		{"no stage keeps the intrinsic main scope", "", true},
		{"matching stage keeps the panels", "&stage=main", true},
		{"other stage empties every panel", "&stage=pr", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			md := getJSON[kpi.MetricDetailResponse](t, env.ServerURL+"/api/v1/kpi/metrics/main-pass?window=30d"+tc.query)
			for name, p := range map[string]int{
				"lanes":   lenOrMinus(md.Lanes.Data, func(d *kpi.MetricLanesPanel) int { return len(d.Items) }),
				"share":   lenOrMinus(md.FailureShareByRepo.Data, func(d *[]kpi.MetricRepoShareRow) int { return len(*d) }),
				"reasons": lenOrMinus(md.TopReasons.Data, func(d *[]kpi.MetricReasonRow) int { return len(*d) }),
				"failed":  lenOrMinus(md.FailedRuns.Data, func(d *[]kpi.MetricFailedRunRow) int { return len(*d) }),
			} {
				if p < 0 {
					t.Fatalf("%s panel has no data (error panel?)", name)
				}
				if tc.wantItems && p == 0 {
					t.Fatalf("%s panel is empty, want populated", name)
				}
				if !tc.wantItems && p != 0 {
					t.Fatalf("%s panel has %d rows for stage=pr, want 0", name, p)
				}
			}
		})
	}
}

func lenOrMinus[T any](d *T, n func(*T) int) int {
	if d == nil {
		return -1
	}
	return n(d)
}

// Rollups written before zero durations were excluded can hold [0, 60000]; every reader
// must see one sample with a 60s median, matching the lane panel.
func TestKPI_LegacyZeroDurationSamplesAreIgnoredByReaders(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	day := time.Now().UTC().AddDate(0, 0, -1).Truncate(24 * time.Hour)

	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO kpi_daily_lane_metrics (
			metric_date, repository, app, framework, stage, lane, is_all_platforms, platform,
			total_runs, completed_runs, orchestrated_runs,
			duration_samples_ms, duration_sum_ms, duration_count
		) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'playwright', 'pr', 'playwright-full', true, '',
			2, 2, 2, '{0,60000}'::bigint[], 60000, 2)
	`, day); err != nil {
		t.Fatalf("insert legacy lane metrics: %v", err)
	}

	md := getJSON[kpi.MetricDetailResponse](t, env.ServerURL+"/api/v1/kpi/metrics/run-time?window=30d")
	if md.Hero.Data == nil || md.Hero.Data.Value == nil {
		t.Fatalf("hero = %+v, want a value", md.Hero)
	}
	if got := *md.Hero.Data.Value; got != 60000 || md.Hero.Data.SampleSize != 1 {
		t.Fatalf("hero median/sample = %v/%d, want 60000/1", got, md.Hero.Data.SampleSize)
	}
	if md.Lanes.Data == nil || len(md.Lanes.Data.Items) != 1 || md.Lanes.Data.Items[0].Value == nil || *md.Lanes.Data.Items[0].Value != 60000 {
		t.Fatalf("lanes = %+v, want one lane at 60000", md.Lanes.Data)
	}
	if md.FailureShareByRepo.Data == nil || len(*md.FailureShareByRepo.Data) != 1 || (*md.FailureShareByRepo.Data)[0].Count != 1 {
		t.Fatalf("share = %+v, want one repo with count 1", md.FailureShareByRepo.Data)
	}
	if md.WeeklyTrend.Data == nil {
		t.Fatalf("weekly trend has no data")
	}
	var weeklySamples int
	for _, p := range md.WeeklyTrend.Data.Overall {
		if p.E2ESampleCount != nil {
			weeklySamples += *p.E2ESampleCount
		}
	}
	if weeklySamples != 1 {
		t.Fatalf("weekly pr run-time samples = %d, want 1", weeklySamples)
	}
}

// The false-red hero and its list read the same rollups; a refresh that commits between
// the two reads must not make them disagree.
func TestKPI_FalseRedHeroAndListShareOneSnapshot(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	fixedNow := time.Now().UTC().Truncate(time.Second)

	const repo = "mattermost/mattermost"
	testID := insertTest(t, ctx, env.Pool, repo, "playwright", "h:snap-1", "Snap > t1")
	sigID := insertFailureSig(t, ctx, env, "fp-snap-1")
	seedRed := func(t *testing.T, ctx context.Context, n int) {
		t.Helper()
		pr := 700 + n
		gid := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: "playwright", Name: "playwright-full", Status: "completed",
			Repo: repo, Branch: "pr-snap", Commit: "snap-sha-" + uuid.NewString()[:8], RunID: "snap-run-" + uuid.NewString()[:8], Attempt: "1",
			PRNum: &pr, Stage: "pr", CreatedAt: fixedNow.Add(-time.Duration(30+n) * time.Hour),
		})
		rid := insertReport(t, ctx, env.Pool, gid, "playwright-full", "")
		sid := insertSuite(t, ctx, env.Pool, rid, "S")
		insertCaseWithSig(t, ctx, env.Pool, sid, testID, sigID, "t", "failed", 0, 0)
		mustRefresh(t, ctx, env.Pool, gid)
	}
	seedRed(t, ctx, 1)

	var once sync.Once
	tracer := &injectAfterTracer{marker: "MIN(group_created_at) FILTER (WHERE NOT settled)", inject: func() {
		once.Do(func() { seedRed(t, ctx, 2) })
	}}
	cfg := env.Pool.Config().Copy()
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("traced pool: %v", err)
	}
	t.Cleanup(pool.Close)

	store := &kpi.Store{Pool: pool, Now: func() time.Time { return fixedNow }}
	res, err := store.QueryFalseRed(ctx, testKPIFilters(nil, fixedNow, true), "", "")
	if err != nil {
		t.Fatalf("QueryFalseRed: %v", err)
	}
	if !tracer.fired() {
		t.Fatal("tracer never saw the totals query; the test no longer exercises the race")
	}
	if res.Hero.SettledRedLanes != res.FalseReds.TotalCount {
		t.Fatalf("hero settled red lanes = %d, list total = %d, want one snapshot", res.Hero.SettledRedLanes, res.FalseReds.TotalCount)
	}
}

// The /kpi/prs/red headline counts and its lane list read the same rollups; a refresh that
// commits between the two reads must not make them disagree.
func TestKPI_PRsRedHeadlineAndLanesShareOneSnapshot(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	fixedNow := time.Now().UTC().Truncate(time.Second)

	const repo = "mattermost/mattermost"
	testID := insertTest(t, ctx, env.Pool, repo, "playwright", "h:prsred-snap-1", "PRsRedSnap > t1")
	sigID := insertFailureSig(t, ctx, env, "fp-prsred-snap-1")
	seedRed := func(t *testing.T, ctx context.Context, n int) {
		t.Helper()
		pr := 800 + n
		gid := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: "playwright", Name: "playwright-full", Status: "completed",
			Repo: repo, Branch: "pr-prsred-snap", Commit: "prsred-sha-" + uuid.NewString()[:8], RunID: "prsred-run-" + uuid.NewString()[:8], Attempt: "1",
			PRNum: &pr, Stage: "pr", CreatedAt: fixedNow.Add(-time.Duration(30+n) * time.Hour),
		})
		rid := insertReport(t, ctx, env.Pool, gid, "playwright-full", "")
		sid := insertSuite(t, ctx, env.Pool, rid, "S")
		insertCaseWithSig(t, ctx, env.Pool, sid, testID, sigID, "t", "failed", 0, 0)
		mustRefresh(t, ctx, env.Pool, gid)
	}
	seedRed(t, ctx, 1)

	var once sync.Once
	tracer := &injectAfterTracer{marker: "MIN(group_created_at) FILTER (WHERE NOT settled)", inject: func() {
		once.Do(func() { seedRed(t, ctx, 2) })
	}}
	cfg := env.Pool.Config().Copy()
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("traced pool: %v", err)
	}
	t.Cleanup(pool.Close)

	store := &kpi.Store{Pool: pool, Now: func() time.Time { return fixedNow }}
	res, err := store.QueryPRsRed(ctx, testKPIFilters(nil, fixedNow, true))
	if err != nil {
		t.Fatalf("QueryPRsRed: %v", err)
	}
	if !tracer.fired() {
		t.Fatal("tracer never saw the totals query; the test no longer exercises the race")
	}
	if headline := res.SettledRedLanes + res.UnsettledRedLanes; headline != len(res.Lanes) {
		t.Fatalf("headline red lanes = %d, lane rows = %d, want one snapshot", headline, len(res.Lanes))
	}
}

// injectAfterTracer runs inject once, right after the first query whose SQL contains marker.
type injectAfterTracer struct {
	marker string
	inject func()
	mu     sync.Mutex
	done   bool
}

type tracedSQLKey struct{}

func (tr *injectAfterTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tracedSQLKey{}, data.SQL)
}

func (tr *injectAfterTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	tr.mu.Lock()
	sql, _ := ctx.Value(tracedSQLKey{}).(string)
	hit := !tr.done && data.Err == nil && strings.Contains(sql, tr.marker)
	if hit {
		tr.done = true
	}
	tr.mu.Unlock()
	if hit {
		tr.inject()
	}
}

func (tr *injectAfterTracer) fired() bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.done
}
