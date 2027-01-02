package kpi

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

// TestDetailSummary holds the 4 summary tiles for the SSR /kpi/tests/{id}.
// FlakeRate is commit-based: FlakyCommits / TotalCommits (commits with a pass and a fail).
type TestDetailSummary struct {
	FlakeRate    *float64   `json:"flake_rate"`
	FlakyCommits int        `json:"flaky_commits"`
	TotalCommits int        `json:"total_commits"`
	RunsAffected int        `json:"runs_affected"`
	TotalRuns    int        `json:"total_runs"`
	PassCount    int        `json:"pass_count"`
	FailCount    int        `json:"fail_count"`
	FlakyCount   int        `json:"flaky_count"`
	FirstFlakyAt *time.Time `json:"first_flaky_at"`
	LastFlakyAt  *time.Time `json:"last_flaky_at"`
}

// TestDetailRunPoint represents one run in the 30-run square history and recent_runs table.
type TestDetailRunPoint struct {
	ReportGroupID   string    `json:"report_group_id"`
	Outcome         string    `json:"outcome"`
	Stage           string    `json:"stage"`
	Lane            string    `json:"lane"`
	Platform        string    `json:"platform,omitempty"`
	CommitSHA       string    `json:"commit_sha"`
	ShortSHA        string    `json:"short_sha"`
	Branch          string    `json:"branch"`
	GHPRNumber      *int      `json:"gh_pr_number"`
	CreatedAt       time.Time `json:"created_at"`
	ReportURL       string    `json:"report_url"`
	GitHubPRURL     string    `json:"github_pr_url,omitempty"`
	AttemptsSummary string    `json:"attempts_summary"`
	SignatureIDs    []string  `json:"signature_ids"`

	// AttemptChains is set only when the run covers several projects or platforms, whose attempts are not retries of each other.
	AttemptChains []TestDetailAttemptChain `json:"attempt_chains,omitempty"`
}

// TestDetailAttemptChain holds the attempts of one project and platform within a run.
type TestDetailAttemptChain struct {
	Project         string `json:"project,omitempty"`
	Platform        string `json:"platform,omitempty"`
	AttemptsSummary string `json:"attempts_summary"`
}

// TestDetailFailureGroup summarizes one canonical failure signature observed on the test.
type TestDetailFailureGroup struct {
	SignatureID        string  `json:"signature_id"`
	Category           string  `json:"category"`
	CategoryClass      string  `json:"category_class"`
	ShortSummary       string  `json:"short_summary"`
	ErrorClass         *string `json:"error_class"`
	NormalizedMessage  string  `json:"normalized_message"`
	TopFrame           *string `json:"top_frame"`
	OccurrenceCount    int     `json:"occurrence_count"`
	LatestVerdictLabel *string `json:"latest_verdict_label"`
}

// TestDetailLaneRow summarizes per-lane execution and flake counts for the test.
// FlakeRate is run-based: FlakyCount / RunsCount, unlike the commit-based summary rate.
type TestDetailLaneRow struct {
	Lane       string   `json:"lane"`
	Stage      string   `json:"stage"`
	Platform   string   `json:"platform,omitempty"`
	RunsCount  int      `json:"runs_count"`
	FlakyCount int      `json:"flaky_count"`
	FailCount  int      `json:"fail_count"`
	FlakeRate  *float64 `json:"flake_rate"`
}

// TestDetailResponse is the wire shape for the SSR /kpi/tests/{id}.
// error_context is deliberately excluded and never queried.
type TestDetailResponse struct {
	ComputedAt         time.Time                `json:"computed_at"`
	Filters            FilterParams             `json:"filters"`
	Notices            []string                 `json:"notices"`
	SampleSize         int                      `json:"sample_size"`
	TestID             string                   `json:"test_id"`
	TestKey            string                   `json:"test_key"`
	ZephyrKey          *string                  `json:"zephyr_key"`
	File               string                   `json:"file"`
	FullTitle          string                   `json:"full_title"`
	Repository         string                   `json:"repository"`
	App                string                   `json:"app"`
	Framework          string                   `json:"framework"`
	GitHubFileURL      string                   `json:"github_file_url,omitempty"`
	State              string                   `json:"state"`
	IsFlaky            bool                     `json:"is_flaky"`
	FirstSeenAt        time.Time                `json:"first_seen_at"`
	LastSeenAt         time.Time                `json:"last_seen_at"`
	LatestVerdictLabel *string                  `json:"latest_verdict_label"`
	Summary            TestDetailSummary        `json:"summary"`
	RunHistory         []TestDetailRunPoint     `json:"run_history"`
	HowItFails         []TestDetailFailureGroup `json:"how_it_fails"`
	WhereItFlakes      []TestDetailLaneRow      `json:"where_it_flakes"`
	RecentRuns         []TestDetailRunPoint     `json:"recent_runs"`
}

// QueryTestDetail computes the SSR /kpi/tests/{id} using indexed rollup and scoped lookups.
func (s *Store) QueryTestDetail(ctx context.Context, testID uuid.UUID, f FilterParams) (TestDetailResponse, error) {
	if s == nil || s.Pool == nil {
		return TestDetailResponse{}, errors.New("kpi store pool is nil")
	}
	return cachedQuery(ctx, s, filterCacheKey("test-detail", f, testID.String()), func(ctx context.Context) (TestDetailResponse, error) {
		return s.queryTestDetailUncached(ctx, testID, f)
	})
}

func (s *Store) queryTestDetailUncached(ctx context.Context, testID uuid.UUID, f FilterParams) (TestDetailResponse, error) {
	stateResp, err := s.QueryTestState(ctx, testID, f)
	if err != nil {
		return TestDetailResponse{}, err
	}

	githubFileURL := buildGitHubFileURL(stateResp.Repository, stateResp.File)

	// 1. Commit-level summary (flaky_commits, total_commits, first/last flaky) using kpi_test_commit_outcomes_test_idx.
	bc := &sqlFilterBuilder{}
	cTestPH := bc.add(testID)
	cFromPH := bc.add(f.CurFromDate)
	cToPH := bc.add(f.CurToDate)
	cFilters := appendCommitFilters(bc, "c", f)

	var (
		flakyCommits, totalCommits int
		firstFlakyAt, lastFlakyAt  *time.Time
	)
	err = s.Pool.QueryRow(ctx, `
		WITH commit_agg AS (
			SELECT
				c.repository,
				c.commit_sha,
				c.project,
				c.platform,
				(SUM(c.pass_count) > 0 AND SUM(c.fail_count) > 0) AS is_mixed,
				-- A commit turns flaky once it has both a pass and a fail, not at its first run.
				GREATEST(MIN(c.first_seen_at) FILTER (WHERE c.pass_count > 0),
				         MIN(c.first_seen_at) FILTER (WHERE c.fail_count > 0)) AS mixed_since,
				MAX(c.last_seen_at) FILTER (WHERE c.fail_count > 0) AS last_fail_at
			  FROM kpi_test_commit_outcomes c
			 WHERE c.test_id = `+cTestPH+`
			   AND c.metric_date >= `+cFromPH+`
			   AND c.metric_date <= `+cToPH+cFilters+`
			 GROUP BY c.repository, c.commit_sha, c.project, c.platform
		)
		SELECT
			COUNT(*) FILTER (WHERE is_mixed)::integer,
			COUNT(*)::integer,
			MIN(mixed_since) FILTER (WHERE is_mixed),
			MAX(GREATEST(mixed_since, last_fail_at)) FILTER (WHERE is_mixed)
		  FROM commit_agg
	`, bc.args...).Scan(&flakyCommits, &totalCommits, &firstFlakyAt, &lastFlakyAt)
	if err != nil {
		return TestDetailResponse{}, fmt.Errorf("query test detail commits %s: %w", testID, err)
	}

	// 2. Execution & per-lane summary using kpi_daily_test_executions_test_date_idx.
	be := &sqlFilterBuilder{}
	eTestPH := be.add(testID)
	eFromPH := be.add(f.CurFromDate)
	eToPH := be.add(f.CurToDate)
	eFilters := be.appendSignatureExecFilters("e", f)

	laneRows, err := s.Pool.Query(ctx, `
		SELECT e.lane, e.stage, e.platform,
		       COALESCE(SUM(e.run_count), 0)::integer,
		       COALESCE(SUM(e.pass_count), 0)::integer,
		       COALESCE(SUM(e.fail_count), 0)::integer,
		       COALESCE(SUM(e.flaky_count), 0)::integer
		  FROM kpi_daily_test_executions e
		 WHERE e.test_id = `+eTestPH+`
		   AND e.metric_date >= `+eFromPH+`
		   AND e.metric_date <= `+eToPH+eFilters+`
		 GROUP BY e.lane, e.stage, e.platform
		 ORDER BY SUM(e.flaky_count) DESC, SUM(e.fail_count) DESC, SUM(e.run_count) DESC, e.lane ASC
	`, be.args...)
	if err != nil {
		return TestDetailResponse{}, fmt.Errorf("query test detail lanes %s: %w", testID, err)
	}
	defer laneRows.Close()

	var totalRuns, passCount, failCount, flakyCount int
	whereItFlakes := []TestDetailLaneRow{}
	for laneRows.Next() {
		var r TestDetailLaneRow
		var pCnt int
		if err := laneRows.Scan(&r.Lane, &r.Stage, &r.Platform, &r.RunsCount, &pCnt, &r.FailCount, &r.FlakyCount); err != nil {
			return TestDetailResponse{}, fmt.Errorf("scan test detail lane %s: %w", testID, err)
		}
		totalRuns += r.RunsCount
		passCount += pCnt
		failCount += r.FailCount
		flakyCount += r.FlakyCount
		r.FlakeRate = pctPtr(r.FlakyCount, r.RunsCount)
		whereItFlakes = append(whereItFlakes, r)
	}
	if err := laneRows.Err(); err != nil {
		return TestDetailResponse{}, err
	}

	// 3. Recent 30 runs via indexed commit outcomes -> kpi_group_rollups_rerun_idx -> report_groups -> scoped test_cases.
	recentRuns, err := s.loadTestRecentRuns(ctx, testID, f)
	if err != nil {
		return TestDetailResponse{}, err
	}
	affectedGroups, err := s.loadTestAffectedGroups(ctx, testID, f)
	if err != nil {
		return TestDetailResponse{}, err
	}
	_, sigOccMap, err := s.loadTestScopedAttempts(ctx, testID, affectedGroups, f.Platform)
	if err != nil {
		return TestDetailResponse{}, err
	}

	runHistory := make([]TestDetailRunPoint, len(recentRuns))
	for i := range recentRuns {
		runHistory[len(recentRuns)-1-i] = recentRuns[i]
	}

	howItFails, err := s.loadTestHowItFails(ctx, sigOccMap, f)
	if err != nil {
		return TestDetailResponse{}, err
	}

	return TestDetailResponse{
		ComputedAt:         s.now(),
		Filters:            f,
		Notices:            []string{},
		SampleSize:         totalRuns,
		TestID:             stateResp.TestID,
		TestKey:            stateResp.TestKey,
		ZephyrKey:          stateResp.ZephyrKey,
		File:               stateResp.File,
		FullTitle:          stateResp.FullTitle,
		Repository:         stateResp.Repository,
		App:                stateResp.App,
		Framework:          stateResp.Framework,
		GitHubFileURL:      githubFileURL,
		State:              stateResp.State,
		IsFlaky:            stateResp.IsFlaky,
		FirstSeenAt:        stateResp.FirstSeenAt,
		LastSeenAt:         stateResp.LastSeenAt,
		LatestVerdictLabel: stateResp.LatestVerdictLabel,
		Summary: TestDetailSummary{
			FlakeRate:    pctPtr(flakyCommits, totalCommits),
			FlakyCommits: flakyCommits,
			TotalCommits: totalCommits,
			RunsAffected: failCount + flakyCount,
			TotalRuns:    totalRuns,
			PassCount:    passCount,
			FailCount:    failCount,
			FlakyCount:   flakyCount,
			FirstFlakyAt: firstFlakyAt,
			LastFlakyAt:  lastFlakyAt,
		},
		RunHistory:    runHistory,
		HowItFails:    howItFails,
		WhereItFlakes: whereItFlakes,
		RecentRuns:    recentRuns,
	}, nil
}

func buildGitHubFileURL(repo, file string) string {
	cleanRepo := strings.Trim(repo, "/")
	cleanFile := strings.TrimLeft(file, "/")
	if cleanRepo == "" || cleanFile == "" || !strings.Contains(cleanRepo, "/") {
		return ""
	}
	return (&url.URL{
		Scheme: "https",
		Host:   "github.com",
		Path:   "/" + cleanRepo + "/blob/main/" + cleanFile,
	}).String()
}

const (
	testOutcomePassed  = "passed"
	testOutcomeFailed  = "failed"
	testOutcomeSkipped = "skipped"
)

type testGroupMeta struct {
	id        uuid.UUID
	repo      string
	stage     string
	lane      string
	platform  string
	commitSHA string
	rawBranch string
	runGroup  string
	ghRunID   string
	ghAttempt string
	prNum     *int
	createdAt time.Time
}

type testAttemptRec struct {
	project  string
	platform string
	status   string
	retry    int
	sigID    *uuid.UUID
}

func (s *Store) loadTestRecentRuns(
	ctx context.Context,
	testID uuid.UUID,
	f FilterParams,
) ([]TestDetailRunPoint, error) {
	repos, shas, lanes, err := s.loadTestCandidateCommitKeys(ctx, testID, f)
	if err != nil {
		return nil, err
	}
	if len(repos) == 0 {
		return []TestDetailRunPoint{}, nil
	}

	groups, err := s.loadTestRecentGroups(ctx, testID, repos, shas, lanes, f)
	if err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return []TestDetailRunPoint{}, nil
	}

	attemptsByGroup, _, err := s.loadTestScopedAttempts(ctx, testID, groups, f.Platform)
	if err != nil {
		return nil, err
	}

	out := make([]TestDetailRunPoint, 0, len(groups))
	for _, gm := range groups {
		atts := attemptsByGroup[gm.id]
		if len(atts) == 0 {
			continue
		}
		pt, _ := buildTestDetailRunPoint(gm, atts, f.Platform)
		out = append(out, pt)
	}
	return out, nil
}

func (s *Store) loadTestAffectedGroups(ctx context.Context, testID uuid.UUID, f FilterParams) ([]testGroupMeta, error) {
	b := &sqlFilterBuilder{}
	testPH := b.add(testID)
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	cFilters := appendCommitFilters(b, "c", f)
	scope := b.appendCommonFilters("gr", f, true)

	rows, err := s.Pool.Query(ctx, `
		WITH failed_keys AS (
			SELECT DISTINCT c.repository, c.commit_sha, c.lane, c.platform
			  FROM kpi_test_commit_outcomes c
			 WHERE c.test_id = `+testPH+`
			   AND c.metric_date >= `+fromPH+`
			   AND c.metric_date <= `+toPH+cFilters+`
			   AND c.fail_count > 0
		)
		SELECT DISTINCT gr.report_group_id
		  FROM failed_keys k
		  JOIN kpi_group_rollups gr
		    ON gr.repository = k.repository
		   AND gr.commit_sha = k.commit_sha
		   AND gr.lane = k.lane
		   AND gr.is_all_platforms = false
		   AND gr.platform = k.platform
		 WHERE gr.metric_date >= `+fromPH+` AND gr.metric_date <= `+toPH+scope+`
		   AND (
		         COALESCE((gr.test_counts -> `+testPH+`::uuid::text ->> 'fail')::int, 0) > 0
		      OR COALESCE((gr.test_counts -> `+testPH+`::uuid::text ->> 'flaky')::int, 0) > 0
		   )
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("load test affected groups %s: %w", testID, err)
	}
	defer rows.Close()

	var groups []testGroupMeta
	for rows.Next() {
		var gm testGroupMeta
		if err := rows.Scan(&gm.id); err != nil {
			return nil, fmt.Errorf("scan test affected group %s: %w", testID, err)
		}
		groups = append(groups, gm)
	}
	return groups, rows.Err()
}

func (s *Store) loadTestCandidateCommitKeys(
	ctx context.Context,
	testID uuid.UUID,
	f FilterParams,
) ([]string, []string, []string, error) {
	b := &sqlFilterBuilder{}
	testPH := b.add(testID)
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	cFilters := appendCommitFilters(b, "c", f)

	// Step A: fetch candidate (repository, commit_sha, lane) pairs from kpi_test_commit_outcomes_test_idx.
	cRows, err := s.Pool.Query(ctx, `
		SELECT c.repository, c.commit_sha, c.lane, MAX(c.last_seen_at) AS seen_at
		  FROM kpi_test_commit_outcomes c
		 WHERE c.test_id = `+testPH+`
		   AND c.metric_date >= `+fromPH+`
		   AND c.metric_date <= `+toPH+cFilters+`
		 GROUP BY c.repository, c.commit_sha, c.lane
		 ORDER BY seen_at DESC
		 LIMIT 60
	`, b.args...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load test commit keys %s: %w", testID, err)
	}
	defer cRows.Close()

	var repos, shas, lanes []string
	for cRows.Next() {
		var repo, sha, lane string
		var seen time.Time
		if err := cRows.Scan(&repo, &sha, &lane, &seen); err != nil {
			return nil, nil, nil, err
		}
		repos = append(repos, repo)
		shas = append(shas, sha)
		lanes = append(lanes, lane)
	}
	return repos, shas, lanes, cRows.Err()
}

func (s *Store) loadTestRecentGroups(
	ctx context.Context,
	testID uuid.UUID,
	repos, shas, lanes []string,
	f FilterParams,
) ([]testGroupMeta, error) {
	return s.loadTestRecentGroupsQ(ctx, s.Pool, testID, repos, shas, lanes, f)
}

func (s *Store) loadTestRecentGroupsQ(
	ctx context.Context,
	q dbQuerier,
	testID uuid.UUID,
	repos, shas, lanes []string,
	f FilterParams,
) ([]testGroupMeta, error) {
	b := &sqlFilterBuilder{}
	b.add(repos)
	b.add(shas)
	b.add(lanes)
	testPH := b.add(testID)
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	scope := b.appendCommonFilters("gr", f, true)
	platJoin := " AND gr.is_all_platforms = false"
	if f.Platform != "" {
		platJoin += " AND gr.platform = " + b.add(f.Platform)
	}
	gRows, err := q.Query(ctx, `
		WITH keys AS (
			SELECT DISTINCT repo, sha, lane
			  FROM UNNEST($1::text[], $2::text[], $3::text[]) AS u(repo, sha, lane)
		)
		SELECT DISTINCT ON (rg.id)
		       rg.id,
		       rg.repository,
		       rg.stage,
		       rg.name,
		       COALESCE(rg.platform, ''),
		       rg.commit_sha,
		       COALESCE(rg.branch, ''),
		       COALESCE(rg.run_group, ''),
		       COALESCE(rg.gh_run_id, ''),
		       COALESCE(rg.gh_run_attempt, ''),
		       rg.gh_pr_number,
		       rg.created_at
		  FROM keys k
		  JOIN kpi_group_rollups gr
		    ON gr.repository = k.repo
		   AND gr.commit_sha = k.sha
		   AND gr.lane = k.lane`+platJoin+`
		  JOIN report_groups rg ON rg.id = gr.report_group_id
		 WHERE gr.metric_date >= `+fromPH+` AND gr.metric_date <= `+toPH+scope+`
		   AND gr.test_counts ? `+testPH+`::text
		 ORDER BY rg.id, rg.created_at DESC
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("load test report groups %s: %w", testID, err)
	}
	defer gRows.Close()

	groups := make([]testGroupMeta, 0, 30)
	for gRows.Next() {
		var gm testGroupMeta
		if err := gRows.Scan(
			&gm.id, &gm.repo, &gm.stage, &gm.lane, &gm.platform, &gm.commitSHA,
			&gm.rawBranch, &gm.runGroup, &gm.ghRunID, &gm.ghAttempt, &gm.prNum, &gm.createdAt,
		); err != nil {
			return nil, err
		}
		groups = append(groups, gm)
	}
	if err := gRows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(groups, func(i, j int) bool {
		if !groups[i].createdAt.Equal(groups[j].createdAt) {
			return groups[i].createdAt.After(groups[j].createdAt)
		}
		return groups[i].id.String() > groups[j].id.String()
	})
	if len(groups) > 30 {
		groups = groups[:30]
	}
	return groups, nil
}

func (s *Store) loadTestScopedAttempts(
	ctx context.Context,
	testID uuid.UUID,
	groups []testGroupMeta,
	platformFilter string,
) (map[uuid.UUID][]testAttemptRec, map[uuid.UUID]int, error) {
	return s.loadTestScopedAttemptsQ(ctx, s.Pool, testID, groups, platformFilter)
}

func (s *Store) loadTestScopedAttemptsQ(
	ctx context.Context,
	q dbQuerier,
	testID uuid.UUID,
	groups []testGroupMeta,
	platformFilter string,
) (map[uuid.UUID][]testAttemptRec, map[uuid.UUID]int, error) {
	groupIDs := make([]uuid.UUID, len(groups))
	for i, gm := range groups {
		groupIDs[i] = gm.id
	}

	b := &sqlFilterBuilder{}
	groupsPH := b.add(groupIDs)
	testPH := b.add(testID)
	platFilter := ""
	if platformFilter != "" {
		platFilter = " AND COALESCE(NULLIF(r.platform, ''), NULLIF(rg.platform, ''), '') = " + b.add(platformFilter)
	}

	tcRows, err := q.Query(ctx, `
		SELECT r.report_group_id,
		       COALESCE(NULLIF(r.platform, ''), NULLIF(rg.platform, ''), ''),
		       COALESCE(tc.project, ''),
		       tc.status,
		       tc.retry_count,
		       tc.signature_id
		  FROM reports r
		  JOIN report_groups rg ON rg.id = r.report_group_id
		  JOIN suites s ON s.report_id = r.id
		  JOIN test_cases tc ON tc.suite_id = s.id
		 WHERE r.report_group_id = ANY(`+groupsPH+`)
		   AND tc.test_id = `+testPH+platFilter+`
		 ORDER BY r.report_group_id, r.created_at ASC, s.ordinal ASC, tc.ordinal ASC, tc.retry_count ASC
	`, b.args...)
	if err != nil {
		return nil, nil, fmt.Errorf("load scoped test attempts %s: %w", testID, err)
	}
	defer tcRows.Close()

	attemptsByGroup := map[uuid.UUID][]testAttemptRec{}
	sigOccMap := map[uuid.UUID]int{}
	for tcRows.Next() {
		var gid uuid.UUID
		var plat, project, status string
		var retry int
		var sigID *uuid.UUID
		if err := tcRows.Scan(&gid, &plat, &project, &status, &retry, &sigID); err != nil {
			return nil, nil, err
		}
		if platformFilter != "" && plat != platformFilter {
			continue
		}
		attemptsByGroup[gid] = append(attemptsByGroup[gid], testAttemptRec{
			project:  project,
			platform: plat,
			status:   status,
			retry:    retry,
			sigID:    sigID,
		})
		if sigID != nil && *sigID != uuid.Nil {
			sigOccMap[*sigID]++
		}
	}
	return attemptsByGroup, sigOccMap, tcRows.Err()
}

func buildTestDetailRunPoint(gm testGroupMeta, atts []testAttemptRec, platformFilter string) (TestDetailRunPoint, bool) {
	parts := make([]string, 0, len(atts))
	var chains []TestDetailAttemptChain
	sigSet := map[string]struct{}{}
	statuses := map[string][]string{} // retry chain per project and platform
	linkPlat := platformFilter
	if linkPlat == "" && len(atts) > 0 {
		linkPlat = atts[0].platform
	}
	for _, a := range atts {
		part := fmt.Sprintf("a%d:%s", a.retry+1, a.status)
		parts = append(parts, part)
		if i := slices.IndexFunc(chains, func(c TestDetailAttemptChain) bool { return c.Project == a.project && c.Platform == a.platform }); i >= 0 {
			chains[i].AttemptsSummary += ", " + part
		} else {
			chains = append(chains, TestDetailAttemptChain{Project: a.project, Platform: a.platform, AttemptsSummary: part})
		}
		slice := a.project + "\x00" + a.platform
		statuses[slice] = append(statuses[slice], strings.TrimSpace(a.status))
		if platformFilter == "" && a.platform != linkPlat {
			linkPlat = "" // attempts span platforms, so no single filter shows them all
		}
		if a.sigID != nil && *a.sigID != uuid.Nil {
			sigSet[a.sigID.String()] = struct{}{}
		}
	}
	outcome := teststatus.CombineProjectVerdicts(slices.Collect(maps.Keys(statuses)), func(slice string) string {
		return teststatus.TestVerdict(statuses[slice], false)
	})
	affected := outcome == testOutcomeFailed || outcome == TestStateFlaky
	if len(chains) < 2 {
		chains = nil
	}

	shortSHA := gm.commitSHA
	if len(shortSHA) > 7 {
		shortSHA = shortSHA[:7]
	}
	var prURL string
	if gm.prNum != nil && *gm.prNum > 0 && strings.Contains(gm.repo, "/") {
		prURL = fmt.Sprintf("https://github.com/%s/pull/%d", gm.repo, *gm.prNum)
	}
	sigs := make([]string, 0, len(sigSet))
	for sid := range sigSet {
		sigs = append(sigs, sid)
	}
	sort.Strings(sigs)

	plat := gm.platform
	if plat == "" && len(atts) > 0 {
		plat = atts[0].platform
	}
	if platformFilter != "" {
		plat = platformFilter
	}
	reportURL := buildRunURL(gm.repo, gm.rawBranch, gm.commitSHA, gm.lane, gm.runGroup, gm.ghRunID, gm.ghAttempt)
	if reportURL != "/" && linkPlat != "" && !strings.Contains(reportURL, "platform=") {
		sep := "?"
		if strings.Contains(reportURL, "?") {
			sep = "&"
		}
		reportURL += sep + "platform=" + url.QueryEscape(linkPlat)
	}

	return TestDetailRunPoint{
		ReportGroupID:   gm.id.String(),
		Outcome:         outcome,
		Stage:           gm.stage,
		Lane:            gm.lane,
		Platform:        plat,
		CommitSHA:       gm.commitSHA,
		ShortSHA:        shortSHA,
		Branch:          stripBranchRefPrefix(gm.rawBranch),
		GHPRNumber:      gm.prNum,
		CreatedAt:       gm.createdAt,
		ReportURL:       reportURL,
		GitHubPRURL:     prURL,
		AttemptsSummary: strings.Join(parts, ", "),
		SignatureIDs:    sigs,
		AttemptChains:   chains,
	}, affected
}

func (s *Store) loadTestHowItFails(
	ctx context.Context,
	sigOccMap map[uuid.UUID]int,
	f FilterParams,
) ([]TestDetailFailureGroup, error) {
	if len(sigOccMap) == 0 {
		return []TestDetailFailureGroup{}, nil
	}
	sigIDs := make([]uuid.UUID, 0, len(sigOccMap))
	for id := range sigOccMap {
		sigIDs = append(sigIDs, id)
	}

	rows, err := s.Pool.Query(ctx, `
		WITH RECURSIVE `+sigRootCTEsBodySQL("WHERE fs.id = ANY($1)")+`
		SELECT sr.sig_id, sr.canonical_id,
		       c.error_class, c.normalized_message, c.top_frame
		  FROM sig_root sr
		  JOIN failure_signatures c ON c.id = sr.canonical_id
	`, sigIDs)
	if err != nil {
		return nil, fmt.Errorf("load test failure signatures: %w", err)
	}
	defer rows.Close()

	memberToCanon := map[uuid.UUID]uuid.UUID{}
	type sigMeta struct {
		errClass *string
		normMsg  string
		topFrame *string
		occ      int
	}
	byCanon := map[uuid.UUID]*sigMeta{}
	for rows.Next() {
		var id, canonID uuid.UUID
		var errClass, topFrame *string
		var normMsg string
		if err := rows.Scan(&id, &canonID, &errClass, &normMsg, &topFrame); err != nil {
			return nil, err
		}
		memberToCanon[id] = canonID
		sm := byCanon[canonID]
		if sm == nil {
			sm = &sigMeta{errClass: errClass, normMsg: normMsg, topFrame: topFrame}
			byCanon[canonID] = sm
		}
		sm.occ += sigOccMap[id]
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	verdictLabels, err := s.loadLatestVerdictLabelsBatch(ctx, s.Pool, memberToCanon, f)
	if err != nil {
		return nil, err
	}

	out := make([]TestDetailFailureGroup, 0, len(byCanon))
	for cid, sm := range byCanon {
		cat, catCls, shortSum := ClassifyAndSummarizeFailure(sm.errClass, sm.normMsg)
		var lblPtr *string
		if lbl, ok := verdictLabels[cid]; ok {
			l := lbl
			lblPtr = &l
		}
		out = append(out, TestDetailFailureGroup{
			SignatureID:        cid.String(),
			Category:           cat,
			CategoryClass:      catCls,
			ShortSummary:       shortSum,
			ErrorClass:         sm.errClass,
			NormalizedMessage:  verdicts.RedactString(sm.normMsg),
			TopFrame:           redactOptional(sm.topFrame),
			OccurrenceCount:    sm.occ,
			LatestVerdictLabel: lblPtr,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].OccurrenceCount != out[j].OccurrenceCount {
			return out[i].OccurrenceCount > out[j].OccurrenceCount
		}
		return out[i].SignatureID < out[j].SignatureID
	})
	return out, nil
}
