// Package kpiredesign provides deterministic PostgreSQL fixture seeders and
// E2E verification helpers for the KPI Trend-First Redesign suite.
package kpiredesign

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

// Canonical repository, framework, stage, status, and lane constants for KPI fixtures.
const (
	RepoDesktop   = "mattermost/desktop"
	RepoWebServer = "mattermost/mattermost"
	RepoMobile    = "mattermost/mattermost-mobile"

	FrameworkPlaywright = "playwright"
	FrameworkCypress    = "cypress"
	FrameworkDetox      = "detox"
	FrameworkMaestro    = "maestro"

	StageMain = "main"
	StagePR   = "pr"

	StatusCompleted = "completed"
	StatusPassed    = "passed"
	StatusFailed    = "failed"
	StatusFlaky     = "flaky"

	PlatformAndroid = "android"
	PlatformIOS     = "ios"

	LanePlaywrightFull     = "playwright-full"
	LaneCypressFull        = "cypress-full"
	LaneCypressEnterprise  = "cypress-full-enterprise"
	LaneDesktopPR          = "desktop-pr"
	LaneDesktopMain        = "desktop-main"
	LaneMobilePRDetoxIOS   = "mobile-pr-detox-ios"
	LaneMobilePRDetoxAndr  = "mobile-pr-detox-android"
	LaneMobileMainDetoxIOS = "mobile-main-detox-ios"
	LaneMobileMainMaestro  = "mobile-main-maestro-android-e2e"

	SentinelMarkerValue = "tsio-sentinel-marker-do-not-leak-9f3a"
)

// SeedManifest captures deterministic entity identifiers and anchor dates
// created by a seeder so Go E2E tests and Playwright live tests stay aligned.
type SeedManifest struct {
	Profile           string               `json:"profile"`
	RefNow            time.Time            `json:"ref_now"`
	HasKpiTargets     bool                 `json:"has_kpi_targets"`
	Repos             []string             `json:"repos"`
	TestIDs           map[string]uuid.UUID `json:"test_ids"`
	SignatureIDs      map[string]uuid.UUID `json:"signature_ids"`
	VerdictIDs        map[string]uuid.UUID `json:"verdict_ids"`
	ReportGroupIDs    map[string]uuid.UUID `json:"report_group_ids"`
	PRNumbers         map[string]int       `json:"pr_numbers"`
	GapWeekStart      string               `json:"gap_week_start"`
	PartialWeekStart  string               `json:"partial_week_start"`
	GroupCount        int                  `json:"group_count"`
	SentinelSecret    string               `json:"sentinel_secret"`
	RefreshGroupCount int                  `json:"refresh_group_count"`
}

func makeSeedUUID(prefix string, index int) uuid.UUID {
	return uuid.MustParse(fmt.Sprintf("%s-0000-4000-8000-%012x", prefix, index))
}

func newManifest(profile string, refNow time.Time) SeedManifest {
	return SeedManifest{
		Profile:        profile,
		RefNow:         refNow.UTC(),
		Repos:          []string{RepoDesktop, RepoWebServer, RepoMobile},
		TestIDs:        map[string]uuid.UUID{},
		SignatureIDs:   map[string]uuid.UUID{},
		VerdictIDs:     map[string]uuid.UUID{},
		ReportGroupIDs: map[string]uuid.UUID{},
		PRNumbers:      map[string]int{},
		SentinelSecret: SentinelMarkerValue,
	}
}

func detectKpiTargetsTable(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	var tbl *string
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.kpi_targets')::text`).Scan(&tbl); err != nil {
		return false, fmt.Errorf("check kpi_targets table: %w", err)
	}
	return tbl != nil, nil
}

// SeedEmpty resets/validates an empty KPI database (preserving static seed tables
// from migrations such as apps and kpi_e2e_lanes).
func SeedEmpty(ctx context.Context, pool *pgxpool.Pool) (SeedManifest, error) {
	hasTargets, err := detectKpiTargetsTable(ctx, pool)
	if err != nil {
		return SeedManifest{}, err
	}
	m := newManifest("empty-db", time.Now().UTC())
	m.HasKpiTargets = hasTargets
	return m, nil
}

// SeedSingleRun populates exactly 1 main-branch orchestrated report group with
// 3 tests (2 passed, 1 failed) so <5-run lane guards and prior=null are exercised.
func SeedSingleRun(ctx context.Context, pool *pgxpool.Pool, refNow time.Time) (SeedManifest, error) {
	now := refNow.UTC()
	hasTargets, err := detectKpiTargetsTable(ctx, pool)
	if err != nil {
		return SeedManifest{}, err
	}

	m := newManifest("single-run", now)
	m.HasKpiTargets = hasTargets

	sigID := makeSeedUUID("20000000", 1)
	if err := insertSignatureWithID(ctx, pool, sigID, "single-run-fp-1", "AssertionError",
		"expect(received).toBe(expected) single run assertion failure",
		"e2e/single_run.spec.ts:14", now.Add(-time.Hour), nil); err != nil {
		return SeedManifest{}, err
	}
	m.SignatureIDs["single_run_sig"] = sigID

	tPass1 := makeSeedUUID("10000000", 10)
	tPass2 := makeSeedUUID("10000000", 11)
	tFail := makeSeedUUID("10000000", 1)
	for _, spec := range []struct {
		id  uuid.UUID
		key string
		ttl string
	}{
		{tPass1, "SINGLE-1", "Single run passing test 1"},
		{tPass2, "SINGLE-2", "Single run passing test 2"},
		{tFail, "SINGLE-FAIL", "Single run failing assertion test"},
	} {
		if err := insertTestExact(ctx, pool, spec.id, RepoWebServer, FrameworkPlaywright, spec.key, "e2e/single_run.spec.ts", spec.ttl); err != nil {
			return SeedManifest{}, err
		}
	}
	m.TestIDs["single_run_fail"] = tFail

	gid := makeSeedUUID("40000000", 1)
	durMs := int64(420_000)
	runAt := now.Add(-2 * time.Hour)
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gid,
		Framework: FrameworkPlaywright,
		Name:      LanePlaywrightFull,
		Status:    StatusCompleted,
		Repo:      RepoWebServer,
		Branch:    "main",
		Commit:    "single1111111111",
		RunID:     "run-single-1",
		Attempt:   "1",
		Stage:     StageMain,
		CreatedAt: runAt,
		DurMs:     &durMs,
	}); err != nil {
		return SeedManifest{}, err
	}
	if err := insertOrchRun(ctx, pool, orchSeed{
		Repo:      RepoWebServer,
		Commit:    "single1111111111",
		RunID:     "run-single-1",
		Name:      LanePlaywrightFull,
		Attempt:   "1",
		Framework: FrameworkPlaywright,
		Status:    StatusCompleted,
		FailCount: 1,
		StartedAt: runAt,
	}); err != nil {
		return SeedManifest{}, err
	}
	repID, err := insertReport(ctx, pool, gid, "shard-1", "")
	if err != nil {
		return SeedManifest{}, err
	}
	suiteID, err := insertSuite(ctx, pool, repID, "Single Run Suite", "e2e/single_run.spec.ts")
	if err != nil {
		return SeedManifest{}, err
	}
	if err := insertCase(ctx, pool, suiteID, tPass1, nil, "Pass 1", StatusPassed, 0, "", 0); err != nil {
		return SeedManifest{}, err
	}
	if err := insertCase(ctx, pool, suiteID, tPass2, nil, "Pass 2", StatusPassed, 0, "", 1); err != nil {
		return SeedManifest{}, err
	}
	if err := insertCase(ctx, pool, suiteID, tFail, &sigID, "Fail 1", StatusFailed, 0, "", 2); err != nil {
		return SeedManifest{}, err
	}
	if err := updateReportCounts(ctx, pool, repID, 1, 3, 2, 1, 0, 0); err != nil {
		return SeedManifest{}, err
	}
	if err := kpi.RefreshGroupRollups(ctx, pool, gid); err != nil {
		return SeedManifest{}, fmt.Errorf("refresh single run group: %w", err)
	}

	m.ReportGroupIDs["single_run"] = gid
	m.GroupCount = 1
	m.RefreshGroupCount = 1
	return m, nil
}

// Seed90DayMultiRepo seeds a deterministic 90-day multi-repo dataset across
// mattermost/mattermost (orchestrated), mattermost/mattermost-mobile (upload-only,
// ios + android), and mattermost/desktop (upload-only), including UTC Monday gap
// weeks, partial current week, <5-run lanes, <24h unsettled PRs, >=30 flaky tests,
// >=30 failure signatures, conflicting/low-confidence verdicts, and sentinel secrets.
func Seed90DayMultiRepo(ctx context.Context, pool *pgxpool.Pool, refNow time.Time) (SeedManifest, error) {
	now := refNow.UTC()
	hasTargets, err := detectKpiTargetsTable(ctx, pool)
	if err != nil {
		return SeedManifest{}, err
	}
	m := newManifest("seeded-90d", now)
	m.HasKpiTargets = hasTargets

	partialMonday := utcMondayStart(now)
	gapMonday := partialMonday.AddDate(0, 0, -28) // Empty UTC Monday gap week 4 weeks ago
	m.GapWeekStart = gapMonday.Format("2006-01-02")
	m.PartialWeekStart = partialMonday.Format("2006-01-02")

	var touchedGroups []uuid.UUID

	sigs, err := seed90dSignatures(ctx, pool, now, &m)
	if err != nil {
		return SeedManifest{}, err
	}
	tests, err := seed90dTests(ctx, pool, &m)
	if err != nil {
		return SeedManifest{}, err
	}

	mainGroups, err := seed90dMainRuns(ctx, pool, now, gapMonday, tests, sigs)
	if err != nil {
		return SeedManifest{}, err
	}
	touchedGroups = append(touchedGroups, mainGroups...)

	prGroups, err := seed90dPRRuns(ctx, pool, now, tests, sigs, &m)
	if err != nil {
		return SeedManifest{}, err
	}
	touchedGroups = append(touchedGroups, prGroups...)

	flakyGroups, err := seed90dFlakyRuns(ctx, pool, now, gapMonday, tests, sigs)
	if err != nil {
		return SeedManifest{}, err
	}
	touchedGroups = append(touchedGroups, flakyGroups...)

	// Simulate >= 500 quiet executions for resurfaced & quiet signatures
	quietDate := now.AddDate(0, 0, -16)
	if err := upsertDailyExecutions(ctx, pool, quietDate, RepoDesktop, "desktop", StageMain, LaneDesktopMain, tests["flaky_fixed"], 550); err != nil {
		return SeedManifest{}, err
	}
	if err := upsertDailyExecutions(ctx, pool, now.AddDate(0, 0, -2), RepoWebServer, "mattermost", StageMain, LanePlaywrightFull, tests["flaky_ongoing"], 520); err != nil {
		return SeedManifest{}, err
	}

	verdictGroups, err := seed90dVerdicts(ctx, pool, now, tests, sigs, &m)
	if err != nil {
		return SeedManifest{}, err
	}

	// Refresh rollups for every created group; re-refresh verdict-touched groups
	seen := make(map[uuid.UUID]struct{}, len(touchedGroups))
	for _, gid := range touchedGroups {
		if _, ok := seen[gid]; ok {
			continue
		}
		seen[gid] = struct{}{}
		if err := kpi.RefreshGroupRollups(ctx, pool, gid); err != nil {
			return SeedManifest{}, fmt.Errorf("refresh rollup %s: %w", gid, err)
		}
		m.RefreshGroupCount++
	}
	for _, gid := range verdictGroups {
		if err := kpi.RefreshGroupRollups(ctx, pool, gid); err != nil {
			return SeedManifest{}, fmt.Errorf("re-refresh verdict rollup %s: %w", gid, err)
		}
		m.RefreshGroupCount++
	}

	m.GroupCount = len(seen)
	return m, nil
}

func utcMondayStart(t time.Time) time.Time {
	u := t.UTC()
	dayStart := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	offset := (int(dayStart.Weekday()) + 6) % 7 // Monday = 0
	return dayStart.AddDate(0, 0, -offset)
}

func inGapWeek(ts, gapMonday time.Time) bool {
	return !ts.Before(gapMonday) && ts.Before(gapMonday.AddDate(0, 0, 7))
}

func seed90dSignatures(
	ctx context.Context,
	pool *pgxpool.Pool,
	now time.Time,
	m *SeedManifest,
) (map[string]uuid.UUID, error) {
	sigs := map[string]uuid.UUID{
		"interactive_dialog_1": makeSeedUUID("20000000", 2),
		"interactive_dialog_2": makeSeedUUID("20000000", 3),
		"channel_attr_api":     makeSeedUUID("20000000", 4),
		"upstream_refused":     makeSeedUUID("20000000", 5),
		"resurfaced":           makeSeedUUID("20000000", 6),
		"dormant":              makeSeedUUID("20000000", 7),
		"rising":               makeSeedUUID("20000000", 8),
		"pr_specific":          makeSeedUUID("20000000", 34),
	}

	defs := []struct {
		key      string
		errClass string
		msg      string
		frame    string
		seenAt   time.Time
		merged   *uuid.UUID
	}{
		{
			"interactive_dialog_1", "TimeoutError",
			"TimeoutError: interactive_dialog submit button #interactive-dialog-submit remained disabled",
			"e2e/channels/interactive_dialog.spec.ts:48", now.AddDate(0, 0, -2), nil,
		},
		{
			"interactive_dialog_2", "ElementNotFound",
			"Error: interactive_dialog modal container did not mount after slash command",
			"e2e/channels/interactive_dialog_modal.spec.ts:91", now.AddDate(0, 0, -1), nil,
		},
		{
			"channel_attr_api", "APIError",
			"Channel attribute API returned 500 Internal Server Error on PATCH /api/v4/channels/attrs",
			"e2e/api/channel_attributes.spec.ts:74", now.AddDate(0, 0, -3), nil,
		},
		{
			"upstream_refused", "InfraError",
			"connect ECONNREFUSED 127.0.0.1:8065 upstream connection refused during app boot",
			"detox/e2e/support/server_boot.ts:29", now.AddDate(0, 0, -2), nil,
		},
		{
			"resurfaced", "AssertionError",
			"expect(received).toBe(expected) Expected unread badge count 3 but received 0",
			"e2e/desktop/unread_badge.spec.ts:112", now.AddDate(0, 0, -24), nil,
		},
		{
			"dormant", "Error",
			"Legacy WebSocket reconnect timeout after server restart on cluster node B",
			"e2e/cluster/ws_reconnect.spec.ts:63", now.AddDate(0, 0, -45), nil,
		},
		{
			"rising", "TimeoutError",
			"TimeoutError: waiting for selector [data-testid=\"channel-header-title\"] on iOS simulator",
			"detox/e2e/test/channels/header_nav.e2e.ts:55", now.AddDate(0, 0, -1), nil,
		},
		{
			"pr_specific", "AssertionError",
			"AssertionError: PR #10402 custom compose draft placeholder mismatch on iOS",
			"detox/e2e/test/channels/compose_draft_pr10402.e2e.ts:42", now.Add(-36 * time.Hour), nil,
		},
	}

	for _, d := range defs {
		id := sigs[d.key]
		if err := insertSignatureWithID(ctx, pool, id, "fp-"+d.key, d.errClass, d.msg, d.frame, d.seenAt, d.merged); err != nil {
			return nil, err
		}
		m.SignatureIDs[d.key] = id
	}

	// Merged lineage pair + additional signatures up to 32 total
	mergedTarget := sigs["interactive_dialog_1"]
	mergedChild := makeSeedUUID("20000000", 9)
	if err := insertSignatureWithID(ctx, pool, mergedChild, "fp-merged-child", "TimeoutError",
		"TimeoutError: interactive_dialog legacy alias", "e2e/channels/interactive_dialog.spec.ts:49",
		now.AddDate(0, 0, -10), &mergedTarget); err != nil {
		return nil, err
	}
	sigs["merged_child"] = mergedChild
	m.SignatureIDs["merged_child"] = mergedChild

	for i := 10; i < 34; i++ {
		id := makeSeedUUID("20000000", i)
		key := fmt.Sprintf("extra_sig_%02d", i)
		sigs[key] = id
		if err := insertSignatureWithID(ctx, pool, id, fmt.Sprintf("fp-extra-%02d", i), "AssertionError",
			fmt.Sprintf("AssertionError: metric_check_%02d != expected_%02d", i, i),
			fmt.Sprintf("e2e/specs/sig_%d.spec.ts:25", i), now.AddDate(0, 0, -(i%30+1)), nil); err != nil {
			return nil, err
		}
	}

	return sigs, nil
}

func seed90dTests(
	ctx context.Context,
	pool *pgxpool.Pool,
	m *SeedManifest,
) (map[string]uuid.UUID, error) {
	tests := map[string]uuid.UUID{
		"flaky_new":             makeSeedUUID("10000000", 2),
		"flaky_ongoing":         makeSeedUUID("10000000", 3),
		"flaky_fixed":           makeSeedUUID("10000000", 4),
		"mobile_platform_split": makeSeedUUID("10000000", 5),
		"false_red_cause":       makeSeedUUID("10000000", 6),
	}

	named := []struct {
		key   string
		repo  string
		fw    string
		tKey  string
		file  string
		title string
	}{
		{
			"flaky_new", RepoMobile, FrameworkDetox, "MM-T3205",
			"detox/e2e/test/channels/channel_switcher.e2e.ts",
			"MM-T3205 User opens channel switcher on iOS simulator",
		},
		{
			"flaky_ongoing", RepoWebServer, FrameworkPlaywright, "MM-T4786_7",
			"e2e/channels/interactive_dialog.spec.ts",
			"MM-T4786_7 Interactive dialog validation preserves input on slow API",
		},
		{
			"flaky_fixed", RepoDesktop, FrameworkPlaywright, "MM-T2190",
			"e2e/desktop/spellcheck_menu.spec.ts",
			"MM-T2190 Desktop spellcheck context menu renders within 500ms",
		},
		{
			"mobile_platform_split", RepoMobile, FrameworkDetox, "MM-T4901",
			"detox/e2e/test/channels/platform_split.e2e.ts",
			"MM-T4901 Platform split non-flaky test",
		},
		{
			"false_red_cause", RepoMobile, FrameworkDetox, "MM-T5102",
			"detox/e2e/test/notifications/deep_link.e2e.ts",
			"MM-T5102 Push notification deep link opens target DM thread",
		},
	}

	for _, t := range named {
		id := tests[t.key]
		if err := insertTestExact(ctx, pool, id, t.repo, t.fw, t.tKey, t.file, t.title); err != nil {
			return nil, err
		}
		m.TestIDs[t.key] = id
	}

	// Additional tests so >= 30 flaky/test entries exist across repos
	for i := 20; i < 50; i++ {
		id := makeSeedUUID("10000000", i)
		key := fmt.Sprintf("extra_test_%02d", i)
		tests[key] = id
		repo := RepoWebServer
		fw := FrameworkPlaywright
		switch i % 3 {
		case 0:
			repo = RepoMobile
			fw = FrameworkDetox
		case 1:
			repo = RepoDesktop
			fw = FrameworkPlaywright
		}
		if err := insertTestExact(ctx, pool, id, repo, fw, fmt.Sprintf("MM-T%d", 6000+i),
			fmt.Sprintf("e2e/specs/flaky_%d.spec.ts", i),
			fmt.Sprintf("MM-T%d Deterministic test case #%d", 6000+i, i)); err != nil {
			return nil, err
		}
	}

	return tests, nil
}

func seed90dMainRuns(
	ctx context.Context,
	pool *pgxpool.Pool,
	now, gapMonday time.Time,
	tests, sigs map[string]uuid.UUID,
) ([]uuid.UUID, error) {
	var groups []uuid.UUID

	// 1. Orchestrated Web & Server main runs across 3 calendar months (skipping gap week),
	//    plus >=5-run 100% lanes and a current partial week run.
	offsets := []int{82, 70, 56, 42, 21, 14, 7, 3, 1, 0}
	for idx, dayOff := range offsets {
		runAt := now.AddDate(0, 0, -dayOff).Add(-2 * time.Hour)
		if inGapWeek(runAt, gapMonday) {
			runAt = gapMonday.AddDate(0, 0, -2)
		}
		gid := makeSeedUUID("42000000", idx+1)
		commit := fmt.Sprintf("webmain%08x", idx+1)
		runID := fmt.Sprintf("run-web-main-%d", idx+1)
		lane := LanePlaywrightFull
		fw := FrameworkPlaywright
		if idx >= 5 {
			lane = LaneCypressEnterprise
			fw = FrameworkCypress
		}
		dur := int64(720_000 + idx*12_000)
		hasRetried := idx%2 == 1
		if err := insertGroupExact(ctx, pool, groupSeed{
			ID:        gid,
			Framework: fw,
			Name:      lane,
			Status:    StatusCompleted,
			Repo:      RepoWebServer,
			Branch:    "main",
			Commit:    commit,
			RunID:     runID,
			Attempt:   "1",
			Stage:     StageMain,
			CreatedAt: runAt,
			DurMs:     &dur,
		}); err != nil {
			return nil, err
		}
		if err := insertOrchRun(ctx, pool, orchSeed{
			Repo:           RepoWebServer,
			Commit:         commit,
			RunID:          runID,
			Name:           lane,
			Attempt:        "1",
			Framework:      fw,
			Status:         StatusCompleted,
			FailCount:      0,
			HasRetriedUnit: hasRetried,
			StartedAt:      runAt,
		}); err != nil {
			return nil, err
		}
		if err := seedSingleCaseGroup(ctx, pool, gid, "", tests["flaky_ongoing"], nil, StatusPassed, 0); err != nil {
			return nil, err
		}
		groups = append(groups, gid)
	}

	// Attempt 2 rerun on main (must be excluded from KPI 1 attempt-1 pass rate)
	attempt2At := now.AddDate(0, 0, -5)
	if inGapWeek(attempt2At, gapMonday) {
		attempt2At = gapMonday.AddDate(0, 0, -1)
	}
	gidAtt2 := makeSeedUUID("42000000", 50)
	durAtt2 := int64(690_000)
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidAtt2,
		Framework: FrameworkPlaywright,
		Name:      LanePlaywrightFull,
		Status:    StatusCompleted,
		Repo:      RepoWebServer,
		Branch:    "main",
		Commit:    "webmain00000001",
		RunID:     "run-web-main-1",
		Attempt:   "2",
		Stage:     StageMain,
		CreatedAt: attempt2At,
		DurMs:     &durAtt2,
	}); err != nil {
		return nil, err
	}
	if err := seedSingleCaseGroup(ctx, pool, gidAtt2, "", tests["flaky_ongoing"], nil, StatusPassed, 0); err != nil {
		return nil, err
	}
	groups = append(groups, gidAtt2)

	// Main failing run sharing channel_attr_api within +-24h of settled PR #10398 (for failing_elsewhere)
	mainFailAt := now.Add(-44 * time.Hour)
	gidMainFail := makeSeedUUID("42000000", 51)
	durFail := int64(780_000)
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidMainFail,
		Framework: FrameworkCypress,
		Name:      LaneCypressFull,
		Status:    StatusCompleted,
		Repo:      RepoWebServer,
		Branch:    "main",
		Commit:    "webmainfail44h0",
		RunID:     "run-web-main-fail",
		Attempt:   "1",
		Stage:     StageMain,
		CreatedAt: mainFailAt,
		DurMs:     &durFail,
	}); err != nil {
		return nil, err
	}
	if err := insertOrchRun(ctx, pool, orchSeed{
		Repo:      RepoWebServer,
		Commit:    "webmainfail44h0",
		RunID:     "run-web-main-fail",
		Name:      LaneCypressFull,
		Attempt:   "1",
		Framework: FrameworkCypress,
		Status:    StatusCompleted,
		FailCount: 1,
		StartedAt: mainFailAt,
	}); err != nil {
		return nil, err
	}
	sigMain := sigs["channel_attr_api"]
	if err := seedSingleCaseGroup(ctx, pool, gidMainFail, "", tests["flaky_ongoing"], &sigMain, StatusFailed, 0); err != nil {
		return nil, err
	}
	groups = append(groups, gidMainFail)

	// Desktop unorchestrated main runs (6 pass, 4 fail -> 10 runs, no orchestration_runs)
	for i := 0; i < 10; i++ {
		runAt := now.AddDate(0, 0, -(i*5 + 1))
		if inGapWeek(runAt, gapMonday) {
			runAt = gapMonday.AddDate(0, 0, -1)
		}
		gid := makeSeedUUID("42000000", 60+i)
		if i == 0 {
			gid = makeSeedUUID("40000000", 8)
		}
		status := StatusPassed
		var sigPtr *uuid.UUID
		if i < 4 {
			status = StatusFailed
			s := sigs["resurfaced"]
			sigPtr = &s
		}
		if err := insertGroupExact(ctx, pool, groupSeed{
			ID:        gid,
			Framework: FrameworkPlaywright,
			Name:      LaneDesktopMain,
			Status:    StatusCompleted,
			Repo:      RepoDesktop,
			Branch:    "main",
			Commit:    fmt.Sprintf("deskmain%07x", i),
			RunID:     fmt.Sprintf("run-desk-main-%d", i),
			Attempt:   "1",
			Stage:     StageMain,
			CreatedAt: runAt,
		}); err != nil {
			return nil, err
		}
		if err := seedSingleCaseGroup(ctx, pool, gid, "", tests["flaky_fixed"], sigPtr, status, 0); err != nil {
			return nil, err
		}
		groups = append(groups, gid)
	}

	// Mobile unorchestrated <5-run lanes (1 Maestro Android run, 2 Detox iOS runs -> "Too few runs")
	mobileRuns := []struct {
		idx      int
		lane     string
		fw       string
		platform string
		status   string
		sigKey   string
	}{
		{80, LaneMobileMainMaestro, FrameworkMaestro, PlatformAndroid, StatusFailed, "upstream_refused"},
		{81, LaneMobileMainDetoxIOS, FrameworkDetox, PlatformIOS, StatusFailed, "rising"},
		{82, LaneMobileMainDetoxIOS, FrameworkDetox, PlatformIOS, StatusPassed, ""},
	}
	for _, mr := range mobileRuns {
		runAt := now.AddDate(0, 0, -(mr.idx - 79))
		gid := makeSeedUUID("42000000", mr.idx)
		var sigPtr *uuid.UUID
		if mr.sigKey != "" {
			s := sigs[mr.sigKey]
			sigPtr = &s
		}
		if err := insertGroupExact(ctx, pool, groupSeed{
			ID:        gid,
			Framework: mr.fw,
			Name:      mr.lane,
			Status:    StatusCompleted,
			Repo:      RepoMobile,
			Branch:    "main",
			Commit:    fmt.Sprintf("mobmain%08x", mr.idx),
			RunID:     fmt.Sprintf("run-mob-main-%d", mr.idx),
			Attempt:   "1",
			Stage:     StageMain,
			Platform:  mr.platform,
			CreatedAt: runAt,
		}); err != nil {
			return nil, err
		}
		if err := seedSingleCaseGroup(ctx, pool, gid, mr.platform, tests["flaky_new"], sigPtr, mr.status, 0); err != nil {
			return nil, err
		}
		groups = append(groups, gid)
	}

	return groups, nil
}

func seed90dPRRuns(
	ctx context.Context,
	pool *pgxpool.Pool,
	now time.Time,
	tests, sigs map[string]uuid.UUID,
	m *SeedManifest,
) ([]uuid.UUID, error) {
	var groups []uuid.UUID

	prRerun := 10394
	prShared := 10398
	prSpecific := 10402
	prUnsettled := 10415
	prConflict := 40217

	m.PRNumbers["false_red_rerun"] = prRerun
	m.PRNumbers["false_red_shared"] = prShared
	m.PRNumbers["false_red_specific"] = prSpecific
	m.PRNumbers["unsettled_red"] = prUnsettled
	m.PRNumbers["conflict_pr"] = prConflict

	// 1. Settled red PR (-48h) that went green on attempt 2 -> went_green_on_rerun
	gidRerun1 := makeSeedUUID("40000000", 2)
	gidRerun2 := makeSeedUUID("40000000", 12)
	sigFalseRed := sigs["upstream_refused"]
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidRerun1,
		Framework: FrameworkDetox,
		Name:      LaneMobilePRDetoxAndr,
		Status:    StatusCompleted,
		Repo:      RepoMobile,
		Branch:    "pr-10394",
		Commit:    "pr10394commit001",
		RunID:     "run-pr-10394",
		Attempt:   "1",
		PRNum:     &prRerun,
		Stage:     StagePR,
		Platform:  PlatformAndroid,
		CreatedAt: now.Add(-48 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := seedSingleCaseGroup(ctx, pool, gidRerun1, PlatformAndroid, tests["false_red_cause"], &sigFalseRed, StatusFailed, 0); err != nil {
		return nil, err
	}
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidRerun2,
		Framework: FrameworkDetox,
		Name:      LaneMobilePRDetoxAndr,
		Status:    StatusCompleted,
		Repo:      RepoMobile,
		Branch:    "pr-10394",
		Commit:    "pr10394commit001",
		RunID:     "run-pr-10394",
		Attempt:   "2",
		PRNum:     &prRerun,
		Stage:     StagePR,
		Platform:  PlatformAndroid,
		CreatedAt: now.Add(-47 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := seedSingleCaseGroup(ctx, pool, gidRerun2, PlatformAndroid, tests["false_red_cause"], nil, StatusPassed, 0); err != nil {
		return nil, err
	}
	m.ReportGroupIDs["pr_false_red_rerun"] = gidRerun1
	groups = append(groups, gidRerun1, gidRerun2)

	// 2. Settled red PR (-45h) failing with signature also on main -> failing_elsewhere
	gidShared := makeSeedUUID("40000000", 3)
	durShared := int64(744_000) // 12m 24s median PR run time
	sigShared := sigs["channel_attr_api"]
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidShared,
		Framework: FrameworkCypress,
		Name:      LaneCypressFull,
		Status:    StatusCompleted,
		Repo:      RepoWebServer,
		Branch:    "pr-10398",
		Commit:    "pr10398commit001",
		RunID:     "run-pr-10398",
		Attempt:   "1",
		PRNum:     &prShared,
		Stage:     StagePR,
		CreatedAt: now.Add(-45 * time.Hour),
		DurMs:     &durShared,
	}); err != nil {
		return nil, err
	}
	if err := insertOrchRun(ctx, pool, orchSeed{
		Repo:      RepoWebServer,
		Commit:    "pr10398commit001",
		RunID:     "run-pr-10398",
		Name:      LaneCypressFull,
		Attempt:   "1",
		Framework: FrameworkCypress,
		Status:    StatusCompleted,
		FailCount: 1,
		StartedAt: now.Add(-45 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := seedSingleCaseGroup(ctx, pool, gidShared, "", tests["flaky_ongoing"], &sigShared, StatusFailed, 0); err != nil {
		return nil, err
	}
	m.ReportGroupIDs["pr_false_red_main"] = gidShared
	groups = append(groups, gidShared)

	// 3. Settled red PR (-36h) PR-specific -> other (dedicated signature not shared with main/other runs)
	gidSpec := makeSeedUUID("40000000", 4)
	sigSpec := sigs["pr_specific"]
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidSpec,
		Framework: FrameworkDetox,
		Name:      LaneMobilePRDetoxIOS,
		Status:    StatusCompleted,
		Repo:      RepoMobile,
		Branch:    "pr-10402",
		Commit:    "pr10402commit001",
		RunID:     "run-pr-10402",
		Attempt:   "1",
		PRNum:     &prSpecific,
		Stage:     StagePR,
		Platform:  PlatformIOS,
		CreatedAt: now.Add(-36 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := seedSingleCaseGroup(ctx, pool, gidSpec, PlatformIOS, tests["flaky_new"], &sigSpec, StatusFailed, 0); err != nil {
		return nil, err
	}
	m.ReportGroupIDs["pr_false_red_specific"] = gidSpec
	groups = append(groups, gidSpec)

	// 4. Unsettled red PR (< 24h old -> -3h) excluded from settled false-red denominator
	gidUnsettled := makeSeedUUID("40000000", 5)
	sigUnsettled := sigs["resurfaced"]
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidUnsettled,
		Framework: FrameworkPlaywright,
		Name:      LaneDesktopPR,
		Status:    StatusCompleted,
		Repo:      RepoDesktop,
		Branch:    "pr-10415",
		Commit:    "pr10415commit001",
		RunID:     "run-pr-10415",
		Attempt:   "1",
		PRNum:     &prUnsettled,
		Stage:     StagePR,
		CreatedAt: now.Add(-3 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := seedSingleCaseGroup(ctx, pool, gidUnsettled, "", tests["flaky_fixed"], &sigUnsettled, StatusFailed, 0); err != nil {
		return nil, err
	}
	m.ReportGroupIDs["pr_unsettled"] = gidUnsettled
	groups = append(groups, gidUnsettled)

	// 5. Conflicting AI triage PR #40217 across two orchestrated lanes (plus p90 duration)
	gidConfA := makeSeedUUID("40000000", 6)
	gidConfB := makeSeedUUID("40000000", 7)
	durP90 := int64(1_252_000) // 20m 52s
	sigDial := sigs["interactive_dialog_1"]
	for _, item := range []struct {
		id   uuid.UUID
		lane string
		fw   string
		dur  *int64
	}{
		{gidConfA, LanePlaywrightFull, FrameworkPlaywright, &durShared},
		{gidConfB, LaneCypressFull, FrameworkCypress, &durP90},
	} {
		if err := insertGroupExact(ctx, pool, groupSeed{
			ID:        item.id,
			Framework: item.fw,
			Name:      item.lane,
			Status:    StatusCompleted,
			Repo:      RepoWebServer,
			Branch:    "pr-40217",
			Commit:    "pr40217commit001",
			RunID:     "run-pr-40217",
			Attempt:   "1",
			PRNum:     &prConflict,
			Stage:     StagePR,
			CreatedAt: now.Add(-30 * time.Hour),
			DurMs:     item.dur,
		}); err != nil {
			return nil, err
		}
		if err := insertOrchRun(ctx, pool, orchSeed{
			Repo:      RepoWebServer,
			Commit:    "pr40217commit001",
			RunID:     "run-pr-40217",
			Name:      item.lane,
			Attempt:   "1",
			Framework: item.fw,
			Status:    StatusCompleted,
			FailCount: 1,
			StartedAt: now.Add(-30 * time.Hour),
		}); err != nil {
			return nil, err
		}
		if err := seedSingleCaseGroup(ctx, pool, item.id, "", tests["flaky_ongoing"], &sigDial, StatusFailed, 0); err != nil {
			return nil, err
		}
	}
	m.ReportGroupIDs["conflict_pr_40217_a"] = gidConfA
	m.ReportGroupIDs["conflict_pr_40217_b"] = gidConfB
	groups = append(groups, gidConfA, gidConfB)

	// 6. Mobile PR platform split (ios pass + android fail on same test/commit -> NOT flaky!)
	gidSplitIOS := makeSeedUUID("40000000", 13)
	gidSplitAnd := makeSeedUUID("40000000", 14)
	prSplit := 10420
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidSplitIOS,
		Framework: FrameworkDetox,
		Name:      LaneMobilePRDetoxIOS,
		Status:    StatusCompleted,
		Repo:      RepoMobile,
		Branch:    "pr-10420",
		Commit:    "pr10420split0001",
		RunID:     "run-pr-10420-ios",
		Attempt:   "1",
		PRNum:     &prSplit,
		Stage:     StagePR,
		Platform:  PlatformIOS,
		CreatedAt: now.Add(-50 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := seedSingleCaseGroup(ctx, pool, gidSplitIOS, PlatformIOS, tests["mobile_platform_split"], nil, StatusPassed, 0); err != nil {
		return nil, err
	}
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidSplitAnd,
		Framework: FrameworkDetox,
		Name:      LaneMobilePRDetoxAndr,
		Status:    StatusCompleted,
		Repo:      RepoMobile,
		Branch:    "pr-10420",
		Commit:    "pr10420split0001",
		RunID:     "run-pr-10420-andr",
		Attempt:   "1",
		PRNum:     &prSplit,
		Stage:     StagePR,
		Platform:  PlatformAndroid,
		CreatedAt: now.Add(-50 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := seedSingleCaseGroup(ctx, pool, gidSplitAnd, PlatformAndroid, tests["mobile_platform_split"], &sigFalseRed, StatusFailed, 0); err != nil {
		return nil, err
	}
	groups = append(groups, gidSplitIOS, gidSplitAnd)

	// 7. Recent StagePR run on RepoWebServer linking interactive_dialog_2 so
	// interactive_dialog_1 + interactive_dialog_2 form an active 2-signature
	// shared_root_causes cluster in live mode.
	gidDial2 := makeSeedUUID("40000000", 15)
	prDial2 := 10421
	sigDial2 := sigs["interactive_dialog_2"]
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidDial2,
		Framework: FrameworkPlaywright,
		Name:      LanePlaywrightFull,
		Status:    StatusCompleted,
		Repo:      RepoWebServer,
		Branch:    "pr-10421",
		Commit:    "pr10421commit001",
		RunID:     "run-pr-10421",
		Attempt:   "1",
		PRNum:     &prDial2,
		Stage:     StagePR,
		CreatedAt: now.Add(-32 * time.Hour),
	}); err != nil {
		return nil, err
	}
	repDial2, err := insertReport(ctx, pool, gidDial2, "shard-1", "")
	if err != nil {
		return nil, err
	}
	suiteDial2, err := insertSuite(ctx, pool, repDial2, "Interactive Dialog Modal Suite", "e2e/channels/interactive_dialog_modal.spec.ts")
	if err != nil {
		return nil, err
	}
	for ord := 0; ord < 3; ord++ {
		if err := insertCase(ctx, pool, suiteDial2, tests["extra_test_20"], &sigDial2, fmt.Sprintf("Interactive dialog modal #%d", ord+1), StatusFailed, 0, "", ord); err != nil {
			return nil, err
		}
	}
	if err := updateReportCounts(ctx, pool, repDial2, 1, 3, 0, 3, 0, 0); err != nil {
		return nil, err
	}
	groups = append(groups, gidDial2)

	return groups, nil
}

func seed90dFlakyRuns(
	ctx context.Context,
	pool *pgxpool.Pool,
	now, gapMonday time.Time,
	tests, sigs map[string]uuid.UUID,
) ([]uuid.UUID, error) {
	var groups []uuid.UUID

	// 1. New flaky test (2 distinct recent commits in 14d so flaky.go >=2 commit rule matches)
	newCommits := []struct {
		idx    int
		commit string
		runID  string
		branch string
		offset time.Duration
	}{
		{1, "flakynewcommit01", "run-flaky-new-1", "pr-10430", -26 * time.Hour},
		{2, "flakynewcommit02", "run-flaky-new-2", "pr-10431", -50 * time.Hour},
	}
	for _, nc := range newCommits {
		gidNew := makeSeedUUID("43000000", nc.idx)
		runAt := now.Add(nc.offset)
		if inGapWeek(runAt, gapMonday) {
			runAt = gapMonday.AddDate(0, 0, 7)
		}
		if err := insertGroupExact(ctx, pool, groupSeed{
			ID:        gidNew,
			Framework: FrameworkDetox,
			Name:      LaneMobilePRDetoxIOS,
			Status:    StatusCompleted,
			Repo:      RepoMobile,
			Branch:    nc.branch,
			Commit:    nc.commit,
			RunID:     nc.runID,
			Attempt:   "1",
			Stage:     StagePR,
			Platform:  PlatformIOS,
			CreatedAt: runAt,
		}); err != nil {
			return nil, err
		}
		if err := seedPlaywrightFlakeCase(ctx, pool, gidNew, PlatformIOS, tests["flaky_new"], sigs["rising"]); err != nil {
			return nil, err
		}
		groups = append(groups, gidNew)
	}

	// 2. Ongoing flaky test (>=2 flaky commits in 14d plus -16d commit before t14PH)
	for i := 0; i < 3; i++ {
		gid := makeSeedUUID("43000000", 10+i)
		runAt := now.AddDate(0, 0, -(i*3 + 1))
		if inGapWeek(runAt, gapMonday) {
			runAt = gapMonday.AddDate(0, 0, -1)
		}
		if err := insertGroupExact(ctx, pool, groupSeed{
			ID:        gid,
			Framework: FrameworkCypress,
			Name:      LaneCypressFull,
			Status:    StatusCompleted,
			Repo:      RepoWebServer,
			Branch:    fmt.Sprintf("pr-flaky-%d", i),
			Commit:    fmt.Sprintf("flakyongoing%04x", i),
			RunID:     fmt.Sprintf("run-flaky-ong-%d", i),
			Attempt:   "1",
			Stage:     StagePR,
			CreatedAt: runAt,
		}); err != nil {
			return nil, err
		}
		if err := seedSingleCaseGroup(ctx, pool, gid, "", tests["flaky_ongoing"], nil, StatusFlaky, 1); err != nil {
			return nil, err
		}
		groups = append(groups, gid)
	}
	gidOngOld := makeSeedUUID("43000000", 13)
	ongOldAt := now.AddDate(0, 0, -16)
	if inGapWeek(ongOldAt, gapMonday) {
		ongOldAt = gapMonday.AddDate(0, 0, -1)
	}
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidOngOld,
		Framework: FrameworkCypress,
		Name:      LaneCypressFull,
		Status:    StatusCompleted,
		Repo:      RepoWebServer,
		Branch:    "pr-flaky-3",
		Commit:    "flakyongoing0003",
		RunID:     "run-flaky-ong-3",
		Attempt:   "1",
		Stage:     StagePR,
		CreatedAt: ongOldAt,
	}); err != nil {
		return nil, err
	}
	if err := seedSingleCaseGroup(ctx, pool, gidOngOld, "", tests["flaky_ongoing"], nil, StatusFlaky, 1); err != nil {
		return nil, err
	}
	groups = append(groups, gidOngOld)

	// Clean passing PR runs so flaky_ongoing has >= 30 runs in 30d recent_runs/run_history
	for k := 0; k < 16; k++ {
		gid := makeSeedUUID("43000000", 200+k)
		runAt := now.AddDate(0, 0, -(k + 2)).Add(-3 * time.Hour)
		if inGapWeek(runAt, gapMonday) {
			runAt = gapMonday.AddDate(0, 0, 7).Add(time.Duration(k+1) * time.Hour)
		}
		if err := insertGroupExact(ctx, pool, groupSeed{
			ID:        gid,
			Framework: FrameworkPlaywright,
			Name:      LanePlaywrightFull,
			Status:    StatusCompleted,
			Repo:      RepoWebServer,
			Branch:    fmt.Sprintf("pr-clean-%d", k),
			Commit:    fmt.Sprintf("flakyongclean%03x", k),
			RunID:     fmt.Sprintf("run-flaky-ong-clean-%d", k),
			Attempt:   "1",
			Stage:     StagePR,
			CreatedAt: runAt,
		}); err != nil {
			return nil, err
		}
		if err := seedSingleCaseGroup(ctx, pool, gid, "", tests["flaky_ongoing"], nil, StatusPassed, 0); err != nil {
			return nil, err
		}
		groups = append(groups, gid)
	}

	// 3. Fixed flaky test (flaky 35d ago, clean passes in recent 30d/14d)
	gidFixedOld := makeSeedUUID("43000000", 20)
	fixedOldAt := now.AddDate(0, 0, -35)
	if inGapWeek(fixedOldAt, gapMonday) {
		fixedOldAt = gapMonday.AddDate(0, 0, -2)
	}
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidFixedOld,
		Framework: FrameworkPlaywright,
		Name:      LaneDesktopMain,
		Status:    StatusCompleted,
		Repo:      RepoDesktop,
		Branch:    "main",
		Commit:    "flakyfixedold001",
		RunID:     "run-flaky-fixed-old",
		Attempt:   "1",
		Stage:     StageMain,
		CreatedAt: fixedOldAt,
	}); err != nil {
		return nil, err
	}
	if err := seedPlaywrightFlakeCase(ctx, pool, gidFixedOld, "", tests["flaky_fixed"], sigs["resurfaced"]); err != nil {
		return nil, err
	}
	groups = append(groups, gidFixedOld)

	// 4. Resurfaced failure signature tail fail at -3h
	gidResurf := makeSeedUUID("43000000", 25)
	sigResurf := sigs["resurfaced"]
	if err := insertGroupExact(ctx, pool, groupSeed{
		ID:        gidResurf,
		Framework: FrameworkPlaywright,
		Name:      LaneDesktopMain,
		Status:    StatusCompleted,
		Repo:      RepoDesktop,
		Branch:    "main",
		Commit:    "resurfaced3h0001",
		RunID:     "run-resurfaced-3h",
		Attempt:   "1",
		Stage:     StageMain,
		CreatedAt: now.Add(-3 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := seedSingleCaseGroup(ctx, pool, gidResurf, "", tests["flaky_fixed"], &sigResurf, StatusFailed, 0); err != nil {
		return nil, err
	}
	groups = append(groups, gidResurf)

	// 5. Additional flaky commits (2 distinct commits each) for extra_test_20..47 so paginated /flaky lists >= 30 rows
	for i := 20; i < 48; i++ {
		repo := RepoWebServer
		fw := FrameworkPlaywright
		lane := LanePlaywrightFull
		plat := ""
		switch i % 3 {
		case 0:
			repo = RepoMobile
			fw = FrameworkDetox
			lane = LaneMobilePRDetoxIOS
			plat = PlatformIOS
		case 1:
			repo = RepoDesktop
			fw = FrameworkPlaywright
			lane = LaneDesktopPR
		}
		testID := tests[fmt.Sprintf("extra_test_%02d", i)]
		sigID := sigs[fmt.Sprintf("extra_sig_%02d", 10+(i%20))]
		for c := 0; c < 2; c++ {
			uuidIdx := 30 + i
			commit := fmt.Sprintf("extraflaky%06x", i)
			runID := fmt.Sprintf("run-extra-flaky-%d", i)
			branch := fmt.Sprintf("pr-extra-%d", i)
			if c == 1 {
				uuidIdx = 100 + i
				commit = fmt.Sprintf("extraflaky%06xb", i)
				runID = fmt.Sprintf("run-extra-flaky-%d-b", i)
				branch = fmt.Sprintf("pr-extra-%d-b", i)
			}
			gid := makeSeedUUID("43000000", uuidIdx)
			runAt := now.AddDate(0, 0, -(i%10 + 1 + c))
			if inGapWeek(runAt, gapMonday) {
				runAt = gapMonday.AddDate(0, 0, -1)
			}
			if err := insertGroupExact(ctx, pool, groupSeed{
				ID:        gid,
				Framework: fw,
				Name:      lane,
				Status:    StatusCompleted,
				Repo:      repo,
				Branch:    branch,
				Commit:    commit,
				RunID:     runID,
				Attempt:   "1",
				Stage:     StagePR,
				Platform:  plat,
				CreatedAt: runAt,
			}); err != nil {
				return nil, err
			}
			if err := seedPlaywrightFlakeCase(ctx, pool, gid, plat, testID, sigID); err != nil {
				return nil, err
			}
			groups = append(groups, gid)
		}
	}

	return groups, nil
}

func seed90dVerdicts(
	ctx context.Context,
	pool *pgxpool.Pool,
	now time.Time,
	tests, sigs map[string]uuid.UUID,
	m *SeedManifest,
) ([]uuid.UUID, error) {
	vConflictUnblocked := makeSeedUUID("30000000", 1)
	vConflictBlocked := makeSeedUUID("30000000", 2)
	vLowConfidence := makeSeedUUID("30000000", 3)
	vHighBlocked := makeSeedUUID("30000000", 4)

	m.VerdictIDs["conflict_unblocked"] = vConflictUnblocked
	m.VerdictIDs["conflict_blocked"] = vConflictBlocked
	m.VerdictIDs["low_confidence"] = vLowConfidence
	m.VerdictIDs["high_confidence_blocked"] = vHighBlocked

	gidA := m.ReportGroupIDs["conflict_pr_40217_a"]
	gidB := m.ReportGroupIDs["conflict_pr_40217_b"]
	gidSpec := m.ReportGroupIDs["pr_false_red_specific"]
	gidMain := m.ReportGroupIDs["pr_false_red_main"]

	if err := insertVerdictExact(ctx, pool, verdictSeed{
		ID:            vConflictUnblocked,
		ReportGroupID: gidA,
		Repo:          RepoWebServer,
		TestID:        tests["flaky_ongoing"],
		SigID:         sigs["interactive_dialog_1"],
		Label:         "flaky-infra",
		Rule:          "ai",
		Confidence:    0.88,
		Summary:       "### AI Triage Summary\n\n- Matched flaky interactive_dialog pattern; unblocked on lane A.",
		TriageURL:     "https://github.com/mattermost/mattermost/actions/runs/900402171",
		CreatedAt:     now.Add(-29 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := insertVerdictExact(ctx, pool, verdictSeed{
		ID:            vConflictBlocked,
		ReportGroupID: gidB,
		Repo:          RepoWebServer,
		TestID:        tests["flaky_ongoing"],
		SigID:         sigs["interactive_dialog_1"],
		Label:         "product-bug",
		Rule:          "ai",
		Confidence:    0.87,
		Summary:       "### AI Triage Summary\n\n- Conflicting blocked verdict recorded on lane B.",
		TriageURL:     "https://github.com/mattermost/mattermost/actions/runs/900402172",
		CreatedAt:     now.Add(-28 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := insertVerdictExact(ctx, pool, verdictSeed{
		ID:            vLowConfidence,
		ReportGroupID: gidSpec,
		Repo:          RepoMobile,
		TestID:        tests["flaky_new"],
		SigID:         sigs["pr_specific"],
		Label:         "flaky-infra",
		Rule:          "ai",
		Confidence:    0.62,
		Summary:       "### AI Triage Summary\n\n- Low confidence (62% < 70%) verdict requiring review.",
		TriageURL:     "https://github.com/mattermost/mattermost-mobile/actions/runs/90010402",
		CreatedAt:     now.Add(-25 * time.Hour),
	}); err != nil {
		return nil, err
	}
	if err := insertVerdictExact(ctx, pool, verdictSeed{
		ID:            vHighBlocked,
		ReportGroupID: gidMain,
		Repo:          RepoWebServer,
		TestID:        tests["flaky_ongoing"],
		SigID:         sigs["channel_attr_api"],
		Label:         "product-bug",
		Rule:          "R-04",
		Confidence:    0.94,
		Summary:       "### AI Triage Summary\n\n- Rule R-04 matched active main-branch API 500 regression.",
		TriageURL:     "https://github.com/mattermost/mattermost/actions/runs/90010398",
		ReusedFromID:  &vConflictBlocked,
		CreatedAt:     now.Add(-24 * time.Hour),
	}); err != nil {
		return nil, err
	}

	// Store Markdown triage_summary on conflict group
	if _, err := pool.Exec(ctx, `UPDATE report_groups SET triage_summary = $2 WHERE id = $1`,
		gidA, "### AI Triage Summary\n\n- PR #40217 has conflicting verdicts across lanes."); err != nil {
		return nil, fmt.Errorf("update triage_summary: %w", err)
	}

	return []uuid.UUID{gidA, gidB, gidSpec, gidMain}, nil
}

// ---- Low-level SQL helpers ----

type groupSeed struct {
	ID        uuid.UUID
	Framework string
	Name      string
	Status    string
	Repo      string
	Branch    string
	Commit    string
	RunID     string
	Attempt   string
	PRNum     *int
	Stage     string
	Platform  string
	CreatedAt time.Time
	DurMs     *int64
}

type orchSeed struct {
	Repo           string
	Commit         string
	RunID          string
	Name           string
	Attempt        string
	Framework      string
	Status         string
	FailCount      int
	HasRetriedUnit bool
	StartedAt      time.Time
}

type verdictSeed struct {
	ID            uuid.UUID
	ReportGroupID uuid.UUID
	Repo          string
	TestID        uuid.UUID
	SigID         uuid.UUID
	Label         string
	Rule          string
	Confidence    float64
	Summary       string
	TriageURL     string
	ReusedFromID  *uuid.UUID
	CreatedAt     time.Time
}

func insertSignatureWithID(
	ctx context.Context,
	pool *pgxpool.Pool,
	id uuid.UUID,
	fingerprint, errClass, normMsg, topFrame string,
	firstSeenAt time.Time,
	mergedIntoID *uuid.UUID,
) error {
	if _, err := pool.Exec(ctx, `
		INSERT INTO failure_signatures (
			id, fingerprint, algo_version, error_class, normalized_message, top_frame, first_seen_at, merged_into_id
		) VALUES ($1, $2, 2, $3, $4, $5, $6, $7)
	`, id, fingerprint, errClass, normMsg, topFrame, firstSeenAt, mergedIntoID); err != nil {
		return fmt.Errorf("insert failure_signature %s: %w", fingerprint, err)
	}
	return nil
}

func insertTestExact(
	ctx context.Context,
	pool *pgxpool.Pool,
	id uuid.UUID,
	repo, framework, testKey, file, fullTitle string,
) error {
	if _, err := pool.Exec(ctx, `
		INSERT INTO tests (id, repository, framework, test_key, file, full_title)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, id, repo, framework, testKey, file, fullTitle); err != nil {
		return fmt.Errorf("insert test %s: %w", testKey, err)
	}
	return nil
}

func insertGroupExact(ctx context.Context, pool *pgxpool.Pool, s groupSeed) error {
	var plat *string
	if s.Platform != "" {
		plat = &s.Platform
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO report_groups (
			id, framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
			gh_pr_number, stage, platform, total_duration_ms, created_at, updated_at, last_upload_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $14, $14)
	`, s.ID, s.Framework, s.Name, s.Status, s.Repo, s.Branch, s.Commit, s.RunID, s.Attempt,
		s.PRNum, s.Stage, plat, s.DurMs, s.CreatedAt); err != nil {
		return fmt.Errorf("insert report_group %s/%s: %w", s.Name, s.Commit, err)
	}
	return nil
}

func insertOrchRun(ctx context.Context, pool *pgxpool.Pool, s orchSeed) error {
	var runID uuid.UUID
	var terminalAt *time.Time
	if s.Status != "in_progress" {
		ts := s.StartedAt.Add(time.Minute)
		terminalAt = &ts
	}
	passCount := 1
	if s.FailCount > 0 {
		passCount = 0
	}
	totalUnits := passCount + s.FailCount
	if err := pool.QueryRow(ctx, `
		INSERT INTO orchestration_runs (
			repository, commit_sha, gh_run_id, name, gh_run_attempt, framework,
			lease_timeout_ms, idle_timeout_ms, status,
			pending_count, completed_pass_count, completed_fail_count, total_units,
			dispatch_units_hash, started_at, last_activity_at, terminal_at, owner_oidc_subject
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			60000, 60000, $7,
			0, $8, $9, $10,
			'\xdeadbeef'::bytea, $11, $11, $12, 'test-oidc'
		)
		RETURNING id
	`, s.Repo, s.Commit, s.RunID, s.Name, s.Attempt, s.Framework, s.Status,
		passCount, s.FailCount, totalUnits, s.StartedAt, terminalAt).Scan(&runID); err != nil {
		return fmt.Errorf("insert orchestration_run %s: %w", s.Name, err)
	}
	if s.HasRetriedUnit {
		if _, err := pool.Exec(ctx, `
			INSERT INTO dispatch_units (run_id, dispatch_seq, spec_path, state, lease_count, fail_count, outcome_set_at)
			VALUES ($1, 0, 'e2e/retried.spec.ts', 'completed_pass', 2, 1, $2)
		`, runID, s.StartedAt.Add(time.Minute)); err != nil {
			return fmt.Errorf("insert dispatch_unit: %w", err)
		}
	}
	return nil
}

func insertReport(ctx context.Context, pool *pgxpool.Pool, groupID uuid.UUID, name, platform string) (uuid.UUID, error) {
	var plat *string
	if platform != "" {
		plat = &platform
	}
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO reports (report_group_id, name, status, platform)
		VALUES ($1, $2, 'complete', $3)
		RETURNING id
	`, groupID, name, plat).Scan(&id); err != nil {
		return uuid.Nil, fmt.Errorf("insert report: %w", err)
	}
	return id, nil
}

func insertSuite(ctx context.Context, pool *pgxpool.Pool, reportID uuid.UUID, title, file string) (uuid.UUID, error) {
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO suites (report_id, title, file, ordinal)
		VALUES ($1, $2, $3, 0)
		RETURNING id
	`, reportID, title, file).Scan(&id); err != nil {
		return uuid.Nil, fmt.Errorf("insert suite: %w", err)
	}
	return id, nil
}

func insertCase(
	ctx context.Context,
	pool *pgxpool.Pool,
	suiteID, testID uuid.UUID,
	sigID *uuid.UUID,
	title, status string,
	retry int,
	project string,
	ordinal int,
) error {
	var proj *string
	if project != "" {
		proj = &project
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO test_cases (suite_id, title, full_title, status, retry_count, project, ordinal, test_id, signature_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, suiteID, title, "Suite > "+title, status, retry, proj, ordinal, testID, sigID); err != nil {
		return fmt.Errorf("insert test_case %s: %w", title, err)
	}
	return nil
}

func updateReportCounts(
	ctx context.Context,
	pool *pgxpool.Pool,
	reportID uuid.UUID,
	totalSuites, totalCases, passedCases, failedCases, skippedCases, flakyCases int,
) error {
	if _, err := pool.Exec(ctx, `
		UPDATE reports
		   SET total_suites = $2,
		       total_cases = $3,
		       passed_cases = $4,
		       failed_cases = $5,
		       skipped_cases = $6,
		       flaky_cases = $7
		 WHERE id = $1
	`, reportID, totalSuites, totalCases, passedCases, failedCases, skippedCases, flakyCases); err != nil {
		return fmt.Errorf("update report counts: %w", err)
	}
	return nil
}

func seedSingleCaseGroup(
	ctx context.Context,
	pool *pgxpool.Pool,
	groupID uuid.UUID,
	platform string,
	testID uuid.UUID,
	sigID *uuid.UUID,
	status string,
	retry int,
) error {
	repID, err := insertReport(ctx, pool, groupID, "shard-1", platform)
	if err != nil {
		return err
	}
	suiteID, err := insertSuite(ctx, pool, repID, "Suite", "e2e/test.spec.ts")
	if err != nil {
		return err
	}
	if err := insertCase(ctx, pool, suiteID, testID, sigID, "Test Case", status, retry, "", 0); err != nil {
		return err
	}
	var passed, failed, skipped, flaky int
	switch status {
	case StatusPassed:
		passed = 1
	case StatusFailed:
		failed = 1
	case StatusFlaky:
		flaky = 1
	default:
		skipped = 1
	}
	return updateReportCounts(ctx, pool, repID, 1, 1, passed, failed, skipped, flaky)
}

func seedPlaywrightFlakeCase(
	ctx context.Context,
	pool *pgxpool.Pool,
	groupID uuid.UUID,
	platform string,
	testID, sigID uuid.UUID,
) error {
	repID, err := insertReport(ctx, pool, groupID, "shard-1", platform)
	if err != nil {
		return err
	}
	suiteID, err := insertSuite(ctx, pool, repID, "Flake Suite", "e2e/flaky.spec.ts")
	if err != nil {
		return err
	}
	if err := insertCase(ctx, pool, suiteID, testID, &sigID, "Flaky Case", StatusFailed, 0, "", 0); err != nil {
		return err
	}
	if err := insertCase(ctx, pool, suiteID, testID, nil, "Flaky Case", StatusPassed, 1, "", 1); err != nil {
		return err
	}
	return updateReportCounts(ctx, pool, repID, 1, 1, 0, 0, 0, 1)
}

func upsertDailyExecutions(
	ctx context.Context,
	pool *pgxpool.Pool,
	metricDate time.Time,
	repo, app, stage, lane string,
	testID uuid.UUID,
	runs int,
) error {
	if _, err := pool.Exec(ctx, `
		INSERT INTO kpi_daily_test_executions (
			metric_date, repository, app, stage, lane, platform, test_id, run_count, pass_count
		) VALUES ($1, $2, $3, $4, $5, '', $6, $7, $7)
		ON CONFLICT (metric_date, repository, stage, lane, platform, test_id)
		DO UPDATE SET run_count = kpi_daily_test_executions.run_count + EXCLUDED.run_count,
		              pass_count = kpi_daily_test_executions.pass_count + EXCLUDED.pass_count
	`, metricDate.UTC().Format("2006-01-02"), repo, app, stage, lane, testID, runs); err != nil {
		return fmt.Errorf("upsert kpi_daily_test_executions: %w", err)
	}
	return nil
}

func insertVerdictExact(ctx context.Context, pool *pgxpool.Pool, s verdictSeed) error {
	errCtx := `{"marker_token":"` + SentinelMarkerValue + `"}`
	if _, err := pool.Exec(ctx, `
		INSERT INTO verdicts (
			id, report_group_id, repository, test_id, signature_id,
			label, decided_by, rule, confidence, summary, model, triage_url,
			error_context, reused_from_id, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, 'llm', $7, $8, $9, 'claude-sonnet', $10, $11::jsonb, $12, $13)
	`, s.ID, s.ReportGroupID, s.Repo, s.TestID, s.SigID, s.Label, s.Rule, s.Confidence,
		s.Summary, s.TriageURL, errCtx, s.ReusedFromID, s.CreatedAt); err != nil {
		return fmt.Errorf("insert verdict %s: %w", s.ID, err)
	}
	return nil
}
