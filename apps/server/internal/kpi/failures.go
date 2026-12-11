package kpi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

const (
	failureHistoryMaxDays         = 365
	maxFailureDetailAffectedTests = 100
)

// canonicalRootExprSQL resolves the canonical signature UUID from a terminal sig_up row:
// - acyclic root (merged_into_id IS NULL): cur_id
// - cycle closed (merged_into_id = ANY(path)): minimum UUID strictly among cycle members
// - defensive fallback: cur_id
const canonicalRootExprSQL = `CASE
	WHEN merged_into_id IS NULL THEN cur_id
	WHEN merged_into_id = ANY(path) THEN (
		SELECT x
		  FROM unnest(path[array_position(path, merged_into_id):]) AS x
		 ORDER BY x ASC
		 LIMIT 1
	)
	ELSE cur_id
END`

// sigRootCTEsBodySQL builds the recursive sig_up / terminal_up / sig_root CTE chain
// resolving multi-hop merged_into_id links for the seed rows selected by seedFromJoinWhere.
func sigRootCTEsBodySQL(seedFromJoinWhere string) string {
	return `
		sig_up AS (
			SELECT fs.id AS start_id, fs.id AS cur_id, fs.merged_into_id, ARRAY[fs.id] AS path, 0 AS depth
			  FROM failure_signatures fs
			 ` + seedFromJoinWhere + `
			UNION ALL
			SELECT u.start_id, p.id AS cur_id, p.merged_into_id, u.path || p.id, u.depth + 1
			  FROM sig_up u
			  JOIN failure_signatures p ON p.id = u.merged_into_id
			 WHERE u.merged_into_id IS NOT NULL
			   AND NOT (p.id = ANY(u.path))
		),
		terminal_up AS (
			SELECT DISTINCT ON (start_id)
			       start_id,
			       cur_id,
			       merged_into_id,
			       path
			  FROM sig_up
			 ORDER BY start_id, depth DESC
		),
		sig_root AS (
			SELECT start_id AS sig_id,
			       ` + canonicalRootExprSQL + ` AS canonical_id
			  FROM terminal_up
		)`
}

// QueryFailureDetail computes GET /api/v1/kpi/failures/{id} strictly from pre-aggregated rollup tables.
func (s *Store) QueryFailureDetail(ctx context.Context, sigID uuid.UUID, f FilterParams) (FailureDetailResponse, error) {
	if s == nil || s.Pool == nil {
		return FailureDetailResponse{}, errors.New("kpi store pool is nil")
	}
	return cachedQueryConditional(ctx, s, filterCacheKey("faildetail", f, sigID.String()), func(ctx context.Context) (FailureDetailResponse, bool, error) {
		return s.queryFailureDetailUncached(ctx, sigID, f)
	})
}

func (s *Store) queryFailureDetailUncached(ctx context.Context, sigID uuid.UUID, f FilterParams) (FailureDetailResponse, bool, error) {

	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return FailureDetailResponse{}, false, fmt.Errorf("begin failure detail read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	fam, found, err := s.loadSignatureFamilyByID(ctx, tx, sigID)
	if err != nil {
		return FailureDetailResponse{}, false, err
	}
	if !found {
		return FailureDetailResponse{}, false, ErrNotFound
	}

	firstSeen, err := s.loadFailureFirstSeen(ctx, tx, fam.FirstSeenAt, fam.FirstSeenGroupID)
	if err != nil {
		return FailureDetailResponse{}, false, err
	}

	curToDay := utcDayNum(f.CurToDate)
	curFromDay := utcDayNum(f.CurFromDate)
	historyFrom := failureHistoryStart(f)

	metrics, err := s.loadDailySignatureMetrics(ctx, tx, fam.MemberIDs, historyFrom, f.CurToDate, f)
	if err != nil {
		return FailureDetailResponse{}, false, err
	}

	acc := newSigAccum(nil)
	repoAccums := map[string]*repoAccum{}
	memberToCanon := make(map[uuid.UUID]uuid.UUID, len(fam.MemberIDs))
	for _, mid := range fam.MemberIDs {
		memberToCanon[mid] = fam.CanonicalID
	}

	for _, row := range metrics {
		acc.addMetricRow(row, curFromDay, curToDay)
		dNum := utcDayNum(row.MetricDate)
		if dNum >= curFromDay && dNum <= curToDay {
			addRepoAccumRow(repoAccums, row)
		}
	}

	// Distinct report groups come from group-level rollups: the daily rollup is split per
	// platform and keeps no group membership, so summing it double counts groups.
	groupStats, err := s.loadFailureGroupStats(ctx, tx, memberToCanon, historyFrom, f)
	if err != nil {
		return FailureDetailResponse{}, false, err
	}
	gs := groupStats[fam.CanonicalID]
	if gs == nil {
		gs = newFailureGroupStats()
	}
	acc.windowGroups = len(gs.window)
	acc.windowExecs = len(gs.execs)
	acc.group7d = distinctGroups7d(gs.byDay, curFromDay, curToDay)
	for d, set := range gs.byDay {
		acc.groupByDay[d] = len(set)
	}
	for repo, set := range gs.byRepo {
		if ra := repoAccums[repo]; ra != nil {
			ra.groups = len(set)
			ra.execs = gs.execsByRepo[repo]
		}
	}
	testGroupCount := make(map[uuid.UUID]int, len(gs.testWindow))
	for tid, set := range gs.testWindow {
		testGroupCount[tid] = len(set)
	}

	testList := mapKeysUUID(acc.historyTestIDs)
	execRows, err := s.loadDailyTestExecutions(ctx, tx, testList, historyFrom, f.CurToDate, f)
	if err != nil {
		return FailureDetailResponse{}, false, err
	}

	runsByDay, testWinRuns, testWinFails, repoTestWinRuns := aggregateDetailExecs(execRows, curFromDay, curToDay)
	winExecByTestDay := map[uuid.UUID]map[int64]int{}
	for _, er := range execRows {
		dNum := utcDayNum(er.MetricDate)
		if dNum < curFromDay || dNum > curToDay {
			continue
		}
		if _, ok := acc.windowTestIDs[er.TestID]; !ok {
			continue
		}
		dm := winExecByTestDay[er.TestID]
		if dm == nil {
			dm = map[int64]int{}
			winExecByTestDay[er.TestID] = dm
		}
		dm[dNum] += er.RunCount
	}
	winRunsByDay := collectRunsForTests(acc.windowTestIDs, winExecByTestDay)
	var firstSeenBoundDay *int64
	if hasScopeFilters(f) {
		scopedFirst, err := s.loadScopedFirstSeenDays(ctx, tx, memberToCanon, f.CurToDate, f)
		if err != nil {
			return FailureDetailResponse{}, false, err
		}
		if d, ok := scopedFirst[fam.CanonicalID]; ok {
			firstSeenBoundDay = &d
		}
	} else {
		d := utcDayNum(fam.FirstSeenAt)
		firstSeenBoundDay = &d
	}
	rates := computeWindowRates(acc, runsByDay, winRunsByDay, curFromDay, curToDay, firstSeenBoundDay)

	windowTestList := mapKeysUUID(acc.windowTestIDs)
	affectedTests, err := s.loadAffectedTestsMetadata(ctx, tx, windowTestList, testGroupCount, testWinRuns, testWinFails, gs.testLastSeen)
	if err != nil {
		return FailureDetailResponse{}, false, err
	}
	latestVerdict, err := s.loadLatestFailureVerdict(ctx, tx, fam.MemberIDs, f)
	if err != nil {
		return FailureDetailResponse{}, false, err
	}
	latestRunURL, shouldCache := s.resolveFailureLatestRunURL(ctx, tx, sigID, fam.MemberIDs, f)

	var lastSeenPtr *time.Time
	if acc.hasLastSeen {
		ts := acc.lastSeenAtAny
		lastSeenPtr = &ts
	}
	cat, catCls, shortSum := ClassifyAndSummarizeFailure(fam.ErrorClass, fam.NormalizedMessage)

	return FailureDetailResponse{
		ComputedAt:             s.now(),
		Notices:                []string{},
		Filters:                f,
		RequestedSignatureID:   sigID.String(),
		CanonicalSignatureID:   fam.CanonicalID.String(),
		MergedIntoID:           fam.RequestedMergedIntoID,
		MergedSignatureIDs:     fam.MergedSignatureIDs,
		Fingerprint:            fam.Fingerprint,
		AlgoVersion:            fam.AlgoVersion,
		ErrorClass:             fam.ErrorClass,
		NormalizedMessage:      fam.NormalizedMessage,
		TopFrame:               fam.TopFrame,
		Category:               cat,
		CategoryClass:          catCls,
		ShortSummary:           shortSum,
		SampleMessage:          fam.SampleMessage,
		State:                  rates.state,
		QuietDays:              rates.quietDays,
		OccurrenceCount:        acc.windowOcc,
		RawAttemptCount:        acc.windowRaw,
		GroupCount:             acc.windowGroups,
		GroupCount7d:           acc.group7d,
		AffectedTestCount:      len(acc.windowTestIDs),
		AffectedTestRuns:       rates.affectedRunsWin,
		RatePer1k:              rates.rateWin,
		AffectedRunPct:         affectedRunPctPtr(acc.windowExecs, rates.affectedRunsWin),
		Occurrences14d:         acc.occ14d,
		AffectedRuns14d:        rates.affectedRuns14d,
		RatePer1k14d:           rates.rate14d,
		PriorOccurrences14d:    acc.priorOcc14d,
		PriorAffectedRuns14d:   rates.priorAffectedRuns14d,
		PriorRatePer1k14d:      rates.priorRate14d,
		DeltaRatePer1k:         rates.deltaRate,
		Occurrences7d:          acc.occ7d,
		AffectedRuns7d:         rates.affectedRuns7d,
		LastSeenAt:             lastSeenPtr,
		FirstSeen:              firstSeen,
		LatestRunURL:           latestRunURL,
		LatestVerdict:          latestVerdict,
		DailySeries:            buildFailureDailySeries(f, acc, winRunsByDay),
		AffectedTests:          affectedTests,
		AffectedTestsTruncated: len(windowTestList) > maxFailureDetailAffectedTests,
		AffectedTestsLimit:     maxFailureDetailAffectedTests,
		AffectedRepos:          buildAffectedRepos(repoAccums, repoTestWinRuns),
		PRNumbers:              sortedSetInts(acc.prs),
	}, shouldCache, nil
}

func (s *Store) queryRecurringFailuresSummaryQ(ctx context.Context, q dbQuerier, f FilterParams) (*RecurringFailuresSummary, error) {
	_, summary, err := s.computeRecurringFailures(ctx, q, f, false)
	if err != nil {
		return nil, err
	}
	return &summary, nil
}

func (s *Store) queryWeeklyRecurringFailureCountsQ(ctx context.Context, q dbQuerier, f FilterParams, weeks []time.Time) (map[string]int, error) {
	counts := make(map[string]int, len(weeks))
	err := s.queryWeeklyRecurringFailureCountsWithRepoQ(ctx, q, f, weeks, false, func(_ string, wk string, cnt int) {
		counts[wk] = cnt
	})
	return counts, err
}

func (s *Store) queryWeeklyRecurringFailureCountsWithRepoQ(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	weeks []time.Time,
	byRepo bool,
	onRow func(repo, wk string, cnt int),
) error {
	if len(weeks) == 0 {
		return nil
	}

	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	where := fmt.Sprintf("m.metric_date >= %s AND m.metric_date <= %s AND m.occurrence_count > 0%s",
		fromPH, toPH, b.appendSignatureExecFilters("m", f))

	repoCol, repoDistinct, repoOut, repoGroup := "''", "", "'', ", ""
	if byRepo {
		repoCol = "m.repository"
		repoDistinct = "ws.repository, "
		repoOut = "repository, "
		repoGroup = "repository, "
	}

	rows, err := q.Query(ctx, `
		WITH RECURSIVE
		window_sigs AS (
			SELECT `+repoCol+` AS repository, m.metric_date, m.signature_id
			  FROM kpi_daily_signature_metrics m
			 WHERE `+where+`
		),
		distinct_sigs AS (
			SELECT DISTINCT signature_id FROM window_sigs
		),
		sig_up AS (
			SELECT fs.id AS start_id, fs.id AS cur_id, fs.merged_into_id, ARRAY[fs.id] AS path, 0 AS depth
			  FROM failure_signatures fs
			  JOIN distinct_sigs d ON d.signature_id = fs.id
			UNION ALL
			SELECT u.start_id, p.id AS cur_id, p.merged_into_id, u.path || p.id, u.depth + 1
			  FROM sig_up u
			  JOIN failure_signatures p ON p.id = u.merged_into_id
			 WHERE u.merged_into_id IS NOT NULL
			   AND NOT (p.id = ANY(u.path))
		),
		terminal_up AS (
			SELECT DISTINCT ON (start_id)
			       start_id,
			       cur_id,
			       merged_into_id,
			       path
			  FROM sig_up
			 ORDER BY start_id, depth DESC
		),
		sig_root AS (
			SELECT start_id AS sig_id,
			       `+canonicalRootExprSQL+` AS canonical_id
			  FROM terminal_up
		),
		weekly_distinct AS (
			SELECT DISTINCT
			       `+repoDistinct+`date_trunc('week', ws.metric_date::timestamp)::date AS week_start,
			       sr.canonical_id
			  FROM window_sigs ws
			  JOIN sig_root sr ON sr.sig_id = ws.signature_id
		)
		SELECT `+repoOut+`to_char(week_start, 'YYYY-MM-DD'), COUNT(*)::integer
		  FROM weekly_distinct
		 GROUP BY `+repoGroup+`week_start
	`, b.args...)
	if err != nil {
		return fmt.Errorf("query weekly recurring failure counts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var repo, wk string
		var cnt int
		if err := rows.Scan(&repo, &wk, &cnt); err != nil {
			return fmt.Errorf("scan weekly recurring failure count: %w", err)
		}
		onRow(repo, wk, cnt)
	}
	return rows.Err()
}

type canonicalSigInfo struct {
	ID                uuid.UUID
	Fingerprint       string
	AlgoVersion       int
	ErrorClass        *string
	NormalizedMessage string
	TopFrame          *string
	FirstSeenAt       time.Time
	MemberIDs         []uuid.UUID
	MergedIDs         []string
}

type dailySigMetricRow struct {
	MetricDate      time.Time
	Repository      string
	App             string
	Lane            string
	SignatureID     uuid.UUID
	OccurrenceCount int
	RawAttemptCount int
	GroupCount      int
	AffectedTestIDs []uuid.UUID
	PRNumbers       []int
	LastSeenAt      time.Time
}

type dailyExecRow struct {
	TestID     uuid.UUID
	MetricDate time.Time
	Repository string
	RunCount   int
	FailCount  int
}

type sigAccum struct {
	info           *canonicalSigInfo
	occByDay       map[int64]int
	rawByDay       map[int64]int
	groupByDay     map[int64]int
	historyTestIDs map[uuid.UUID]struct{}
	windowTestIDs  map[uuid.UUID]struct{}
	repos          map[string]struct{}
	apps           map[string]struct{}
	lanes          map[string]struct{}
	prs            map[int]struct{}
	hasOcc         bool
	firstSeenDay   int64
	windowOcc      int
	windowRaw      int
	windowGroups   int
	windowExecs    int
	occ14d         int
	priorOcc14d    int
	occ7d          int
	group7d        int
	lastSeenAt     time.Time
	hasLastSeen    bool
	lastSeenAtAny  time.Time
}

func newSigAccum(info *canonicalSigInfo) *sigAccum {
	return &sigAccum{
		info:           info,
		occByDay:       map[int64]int{},
		rawByDay:       map[int64]int{},
		groupByDay:     map[int64]int{},
		historyTestIDs: map[uuid.UUID]struct{}{},
		windowTestIDs:  map[uuid.UUID]struct{}{},
		repos:          map[string]struct{}{},
		apps:           map[string]struct{}{},
		lanes:          map[string]struct{}{},
		prs:            map[int]struct{}{},
	}
}

func (a *sigAccum) addMetricRow(row dailySigMetricRow, curFromDay, curToDay int64) {
	dNum := utcDayNum(row.MetricDate)
	if row.OccurrenceCount > 0 {
		a.occByDay[dNum] += row.OccurrenceCount
		a.rawByDay[dNum] += row.RawAttemptCount
		if !a.hasOcc || dNum < a.firstSeenDay {
			a.firstSeenDay = dNum
			a.hasOcc = true
		}
	}
	if !a.hasLastSeen || row.LastSeenAt.After(a.lastSeenAtAny) {
		a.lastSeenAtAny = row.LastSeenAt
		a.hasLastSeen = true
	}
	for _, tid := range row.AffectedTestIDs {
		a.historyTestIDs[tid] = struct{}{}
	}
	if dNum >= curFromDay && dNum <= curToDay {
		a.addWindowFields(row)
	}
	if dNum >= curToDay-(TrendWindowDays-1) && dNum <= curToDay {
		a.occ14d += row.OccurrenceCount
	}
	priorEnd := curToDay - TrendWindowDays
	priorStart := priorEnd - (TrendWindowDays - 1)
	if dNum >= priorStart && dNum <= priorEnd {
		a.priorOcc14d += row.OccurrenceCount
	}
	sub7Start := max(curFromDay, curToDay-(StateWindowDays-1))
	if dNum >= sub7Start && dNum <= curToDay {
		a.occ7d += row.OccurrenceCount
	}
}

func (a *sigAccum) addWindowFields(row dailySigMetricRow) {
	a.windowOcc += row.OccurrenceCount
	a.windowRaw += row.RawAttemptCount
	if row.LastSeenAt.After(a.lastSeenAt) {
		a.lastSeenAt = row.LastSeenAt
	}
	for _, tid := range row.AffectedTestIDs {
		a.windowTestIDs[tid] = struct{}{}
	}
	if row.Repository != "" {
		a.repos[row.Repository] = struct{}{}
	}
	if row.App != "" {
		a.apps[row.App] = struct{}{}
	}
	if row.Lane != "" {
		a.lanes[row.Lane] = struct{}{}
	}
	for _, pr := range row.PRNumbers {
		if pr > 0 {
			a.prs[pr] = struct{}{}
		}
	}
}

type windowRates struct {
	affectedRunsWin      int
	affectedRuns14d      int
	priorAffectedRuns14d int
	affectedRuns7d       int
	rateWin              *float64
	rate14d              *float64
	priorRate14d         *float64
	deltaRate            *float64
	state                string
	quietDays            *int
}

func computeWindowRates(
	acc *sigAccum,
	runsByDay map[int64]int,
	winRunsByDay map[int64]int,
	curFromDay, curToDay int64,
	firstSeenBoundDay *int64,
) windowRates {
	trailing7dStart := curToDay - (StateWindowDays - 1)
	trailing14dStart := curToDay - (TrendWindowDays - 1)
	prior14dEnd := trailing14dStart - 1
	prior14dStart := trailing14dStart - TrendWindowDays

	runsWin := sumDays(winRunsByDay, curFromDay, curToDay)
	runs14d := sumDays(runsByDay, trailing14dStart, curToDay)
	priorRuns14d := sumDays(runsByDay, prior14dStart, prior14dEnd)
	runs7d := sumDays(runsByDay, trailing7dStart, curToDay)

	rate14d := ratePer1kPtr(acc.occ14d, runs14d)
	priorRate14d := ratePer1kPtr(acc.priorOcc14d, priorRuns14d)

	firstSeenDay := acc.firstSeenDay
	if acc.hasOcc && firstSeenBoundDay != nil && *firstSeenBoundDay < firstSeenDay {
		firstSeenDay = *firstSeenBoundDay
	}
	state, quietDays := computeFailureState(curToDay, acc.hasOcc, firstSeenDay, acc.occByDay, runsByDay)

	return windowRates{
		affectedRunsWin:      runsWin,
		affectedRuns14d:      runs14d,
		priorAffectedRuns14d: priorRuns14d,
		affectedRuns7d:       runs7d,
		rateWin:              ratePer1kPtr(acc.windowOcc, runsWin),
		rate14d:              rate14d,
		priorRate14d:         priorRate14d,
		deltaRate:            diffFloatPtr(rate14d, priorRate14d),
		state:                state,
		quietDays:            quietDays,
	}
}

func (s *Store) computeRecurringFailures(ctx context.Context, q dbQuerier, f FilterParams, includeDetails bool) ([]RecurringFailureRow, RecurringFailuresSummary, error) {
	canonMap, memberToCanon, allMemberIDs, err := s.loadActiveCanonicalFamilies(ctx, q, f)
	if err != nil {
		return nil, RecurringFailuresSummary{}, err
	}
	if len(canonMap) == 0 {
		return []RecurringFailureRow{}, RecurringFailuresSummary{}, nil
	}

	curToDay := utcDayNum(f.CurToDate)
	curFromDay := utcDayNum(f.CurFromDate)
	historyFrom := failureHistoryStart(f)

	metrics, err := s.loadDailySignatureMetrics(ctx, q, allMemberIDs, historyFrom, f.CurToDate, f)
	if err != nil {
		return nil, RecurringFailuresSummary{}, err
	}

	accums := make(map[uuid.UUID]*sigAccum, len(canonMap))
	for cid, info := range canonMap {
		accums[cid] = newSigAccum(info)
	}
	allTestIDSet := map[uuid.UUID]struct{}{}
	for _, row := range metrics {
		cid, ok := memberToCanon[row.SignatureID]
		if !ok {
			continue
		}
		accums[cid].addMetricRow(row, curFromDay, curToDay)
		for _, tid := range row.AffectedTestIDs {
			allTestIDSet[tid] = struct{}{}
		}
	}

	if includeDetails {
		groupStats, err := s.loadFailureGroupStats(ctx, q, memberToCanon, f.CurFromDate, f)
		if err != nil {
			return nil, RecurringFailuresSummary{}, err
		}
		for cid, gs := range groupStats {
			if acc := accums[cid]; acc != nil {
				acc.windowGroups = len(gs.window)
				acc.windowExecs = len(gs.execs)
				acc.group7d = distinctGroups7d(gs.byDay, curFromDay, curToDay)
			}
		}
	}

	execRows, err := s.loadDailyTestExecutions(ctx, q, mapKeysUUID(allTestIDSet), historyFrom, f.CurToDate, f)
	if err != nil {
		return nil, RecurringFailuresSummary{}, err
	}
	execByTestDay := groupExecRunsByTestDay(execRows)

	verdictLabels, err := s.loadLatestVerdictLabelsBatch(ctx, q, memberToCanon, f)
	if err != nil {
		return nil, RecurringFailuresSummary{}, err
	}

	var scopedFirstDays map[uuid.UUID]int64
	if hasScopeFilters(f) {
		scopedFirstDays, err = s.loadScopedFirstSeenDays(ctx, q, memberToCanon, f.CurToDate, f)
		if err != nil {
			return nil, RecurringFailuresSummary{}, err
		}
	}

	var rows []RecurringFailureRow
	if includeDetails {
		rows = make([]RecurringFailureRow, 0, len(accums))
	}
	var summary RecurringFailuresSummary
	for cid, acc := range accums {
		if acc.windowOcc <= 0 {
			continue
		}
		runsByDay := collectRunsForTests(acc.historyTestIDs, execByTestDay)
		winRunsByDay := collectRunsForTestsWindow(acc.windowTestIDs, execByTestDay, curFromDay, curToDay)
		var firstSeenBoundDay *int64
		if hasScopeFilters(f) {
			if d, ok := scopedFirstDays[cid]; ok {
				firstSeenBoundDay = &d
			}
		} else {
			d := utcDayNum(acc.info.FirstSeenAt)
			firstSeenBoundDay = &d
		}
		rates := computeWindowRates(acc, runsByDay, winRunsByDay, curFromDay, curToDay, firstSeenBoundDay)

		var labelPtr *string
		if lbl, ok := verdictLabels[cid]; ok {
			l := lbl
			labelPtr = &l
		}
		recordSummaryState(&summary, acc.windowOcc, rates.state, labelPtr != nil)
		if includeDetails {
			rows = append(rows, buildRecurringFailureRow(cid, acc, rates, curToDay, labelPtr))
		}
	}
	return rows, summary, nil
}

func failureHistoryStart(f FilterParams) time.Time {
	historyFrom := f.CurToDate.AddDate(0, 0, -failureHistoryMaxDays)
	if f.CurFromDate.Before(historyFrom) {
		return f.CurFromDate
	}
	return historyFrom
}

func groupExecRunsByTestDay(execRows []dailyExecRow) map[uuid.UUID]map[int64]int {
	out := map[uuid.UUID]map[int64]int{}
	for _, er := range execRows {
		dm := out[er.TestID]
		if dm == nil {
			dm = map[int64]int{}
			out[er.TestID] = dm
		}
		dm[utcDayNum(er.MetricDate)] += er.RunCount
	}
	return out
}

func collectRunsForTests(testIDs map[uuid.UUID]struct{}, execByTestDay map[uuid.UUID]map[int64]int) map[int64]int {
	runsByDay := map[int64]int{}
	for tid := range testIDs {
		for dNum, cnt := range execByTestDay[tid] {
			runsByDay[dNum] += cnt
		}
	}
	return runsByDay
}

func collectRunsForTestsWindow(testIDs map[uuid.UUID]struct{}, execByTestDay map[uuid.UUID]map[int64]int, fromDay, toDay int64) map[int64]int {
	runsByDay := map[int64]int{}
	for tid := range testIDs {
		for dNum, cnt := range execByTestDay[tid] {
			if dNum >= fromDay && dNum <= toDay {
				runsByDay[dNum] += cnt
			}
		}
	}
	return runsByDay
}

func recordSummaryState(summary *RecurringFailuresSummary, occ int, state string, triaged bool) {
	summary.TotalSignatures++
	summary.TotalOccurrences += occ
	if triaged {
		summary.TriagedCount++
	}
	switch state {
	case FailureStateActive:
		summary.ActiveCount++
	case FailureStateResurfaced:
		summary.ResurfacedCount++
	case FailureStateQuiet:
		summary.QuietCount++
	case FailureStateNotEnoughRuns:
		summary.NotEnoughRunsCount++
	}
}

func buildRecurringFailureRow(
	cid uuid.UUID,
	acc *sigAccum,
	rates windowRates,
	curToDay int64,
	labelPtr *string,
) RecurringFailureRow {
	cat, catCls, shortSum := ClassifyAndSummarizeFailure(acc.info.ErrorClass, acc.info.NormalizedMessage)
	trend14d := make([]int, TrendWindowDays)
	start14d := curToDay - (TrendWindowDays - 1)
	for i := 0; i < TrendWindowDays; i++ {
		trend14d[i] = acc.occByDay[start14d+int64(i)]
	}
	firstSeenDay := utcDayNum(acc.info.FirstSeenAt)
	isActive := rates.state == FailureStateActive || rates.state == FailureStateResurfaced
	trendDir := computeFailureTrendDirection(firstSeenDay, start14d, acc.occ14d, acc.priorOcc14d, rates.deltaRate, isActive)

	return RecurringFailureRow{
		SignatureID:          cid.String(),
		Fingerprint:          acc.info.Fingerprint,
		AlgoVersion:          acc.info.AlgoVersion,
		ErrorClass:           acc.info.ErrorClass,
		NormalizedMessage:    StripLastLogLines(acc.info.NormalizedMessage),
		TopFrame:             acc.info.TopFrame,
		Category:             cat,
		CategoryClass:        catCls,
		ShortSummary:         shortSum,
		MergedSignatureIDs:   ensureNonNilSlice(acc.info.MergedIDs),
		State:                rates.state,
		QuietDays:            rates.quietDays,
		OccurrenceCount:      acc.windowOcc,
		RawAttemptCount:      acc.windowRaw,
		GroupCount:           acc.windowGroups,
		AffectedTestCount:    len(acc.windowTestIDs),
		AffectedTestRuns:     rates.affectedRunsWin,
		RatePer1k:            rates.rateWin,
		AffectedRunPct:       affectedRunPctPtr(acc.windowExecs, rates.affectedRunsWin),
		Occurrences14d:       acc.occ14d,
		AffectedRuns14d:      rates.affectedRuns14d,
		RatePer1k14d:         rates.rate14d,
		PriorOccurrences14d:  acc.priorOcc14d,
		PriorAffectedRuns14d: rates.priorAffectedRuns14d,
		PriorRatePer1k14d:    rates.priorRate14d,
		DeltaRatePer1k:       rates.deltaRate,
		Occurrences7d:        acc.occ7d,
		AffectedRuns7d:       rates.affectedRuns7d,
		Trend14d:             trend14d,
		TrendDirection:       trendDir,
		FirstSeenAt:          acc.info.FirstSeenAt,
		LastSeenAt:           acc.lastSeenAt,
		Repositories:         sortedSetStrings(acc.repos),
		Apps:                 sortedSetStrings(acc.apps),
		Lanes:                sortedSetStrings(acc.lanes),
		PRNumbers:            sortedSetInts(acc.prs),
		LatestVerdictLabel:   labelPtr,
		affectedTestIDs:      mapKeysUUID(acc.windowTestIDs),
	}
}

const (
	trendNew     = "New"
	trendRising  = "Rising"
	trendFalling = "Falling"
	trendSteady  = "Steady"
)

func computeFailureTrendDirection(firstSeenDay, start14d int64, occ14d, priorOcc14d int, deltaRate *float64, isActive bool) string {
	if !isActive {
		if deltaRate != nil && *deltaRate < -0.05 {
			return trendFalling
		}
		if occ14d < priorOcc14d {
			return trendFalling
		}
		return trendSteady
	}
	if firstSeenDay >= start14d && priorOcc14d == 0 {
		return trendNew
	}
	if deltaRate != nil {
		if *deltaRate > 0.05 {
			return trendRising
		}
		if *deltaRate < -0.05 {
			return trendFalling
		}
	}
	if occ14d > priorOcc14d {
		return trendRising
	}
	if occ14d < priorOcc14d {
		return trendFalling
	}
	return trendSteady
}

type repoAccum struct {
	app       string
	occ       int
	groups    int
	execs     int
	lanes     map[string]struct{}
	testIDSet map[uuid.UUID]struct{}
}

func addRepoAccumRow(repoAccums map[string]*repoAccum, row dailySigMetricRow) {
	ra := repoAccums[row.Repository]
	if ra == nil {
		ra = &repoAccum{
			app:       row.App,
			lanes:     map[string]struct{}{},
			testIDSet: map[uuid.UUID]struct{}{},
		}
		repoAccums[row.Repository] = ra
	}
	if ra.app == "" && row.App != "" {
		ra.app = row.App
	}
	ra.occ += row.OccurrenceCount
	ra.lanes[row.Lane] = struct{}{}
	for _, tid := range row.AffectedTestIDs {
		ra.testIDSet[tid] = struct{}{}
	}
}

func aggregateDetailExecs(
	execRows []dailyExecRow,
	curFromDay, curToDay int64,
) (
	runsByDay map[int64]int,
	testWinRuns map[uuid.UUID]int,
	testWinFails map[uuid.UUID]int,
	repoTestWinRuns map[string]map[uuid.UUID]int,
) {
	runsByDay = map[int64]int{}
	testWinRuns = map[uuid.UUID]int{}
	testWinFails = map[uuid.UUID]int{}
	repoTestWinRuns = map[string]map[uuid.UUID]int{}

	for _, er := range execRows {
		dNum := utcDayNum(er.MetricDate)
		runsByDay[dNum] += er.RunCount
		if dNum >= curFromDay && dNum <= curToDay {
			testWinRuns[er.TestID] += er.RunCount
			testWinFails[er.TestID] += er.FailCount
			rm := repoTestWinRuns[er.Repository]
			if rm == nil {
				rm = map[uuid.UUID]int{}
				repoTestWinRuns[er.Repository] = rm
			}
			rm[er.TestID] += er.RunCount
		}
	}
	return runsByDay, testWinRuns, testWinFails, repoTestWinRuns
}

func buildFailureDailySeries(f FilterParams, acc *sigAccum, runsByDay map[int64]int) []FailureDailyPoint {
	series := make([]FailureDailyPoint, 0, f.WindowDays)
	for d := f.CurFromDate; !d.After(f.CurToDate); d = d.AddDate(0, 0, 1) {
		dNum := utcDayNum(d)
		occ := acc.occByDay[dNum]
		runs := runsByDay[dNum]
		series = append(series, FailureDailyPoint{
			Date:             d.Format("2006-01-02"),
			OccurrenceCount:  occ,
			RawAttemptCount:  acc.rawByDay[dNum],
			GroupCount:       acc.groupByDay[dNum],
			AffectedTestRuns: runs,
			RatePer1k:        ratePer1kPtr(occ, runs),
		})
	}
	return series
}

func buildAffectedRepos(
	repoAccums map[string]*repoAccum,
	repoTestWinRuns map[string]map[uuid.UUID]int,
) []FailureAffectedRepo {
	affectedRepos := make([]FailureAffectedRepo, 0, len(repoAccums))
	for repo, ra := range repoAccums {
		runs := 0
		if rm := repoTestWinRuns[repo]; rm != nil {
			for tid := range ra.testIDSet {
				runs += rm[tid]
			}
		}
		affectedRepos = append(affectedRepos, FailureAffectedRepo{
			Repository:      repo,
			App:             ra.app,
			OccurrenceCount: ra.occ,
			GroupCount:      ra.groups,
			AffectedRuns:    runs,
			RatePer1k:       ratePer1kPtr(ra.occ, runs),
			AffectedRunPct:  affectedRunPctPtr(ra.execs, runs),
			Lanes:           sortedSetStrings(ra.lanes),
		})
	}
	sort.Slice(affectedRepos, func(i, j int) bool {
		if affectedRepos[i].OccurrenceCount != affectedRepos[j].OccurrenceCount {
			return affectedRepos[i].OccurrenceCount > affectedRepos[j].OccurrenceCount
		}
		return affectedRepos[i].Repository < affectedRepos[j].Repository
	})
	return affectedRepos
}

func (s *Store) loadActiveCanonicalFamilies(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
) (map[uuid.UUID]*canonicalSigInfo, map[uuid.UUID]uuid.UUID, []uuid.UUID, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	where := fmt.Sprintf("m.metric_date >= %s AND m.metric_date <= %s AND m.occurrence_count > 0%s",
		fromPH, toPH, b.appendSignatureExecFilters("m", f))

	rows, err := q.Query(ctx, `
		WITH RECURSIVE
		active_sigs AS (
			SELECT DISTINCT m.signature_id
			  FROM kpi_daily_signature_metrics m
			 WHERE `+where+`
		),
		sig_up AS (
			SELECT fs.id AS start_id, fs.id AS cur_id, fs.merged_into_id, ARRAY[fs.id] AS path, 0 AS depth
			  FROM failure_signatures fs
			  JOIN active_sigs a ON a.signature_id = fs.id
			UNION ALL
			SELECT u.start_id, p.id AS cur_id, p.merged_into_id, u.path || p.id, u.depth + 1
			  FROM sig_up u
			  JOIN failure_signatures p ON p.id = u.merged_into_id
			 WHERE u.merged_into_id IS NOT NULL
			   AND NOT (p.id = ANY(u.path))
		),
		terminal_up AS (
			SELECT DISTINCT ON (start_id)
			       cur_id,
			       merged_into_id,
			       path
			  FROM sig_up
			 ORDER BY start_id, depth DESC
		),
		distinct_roots AS (
			SELECT `+canonicalRootExprSQL+` AS canonical_id
			  FROM terminal_up
		),
		unique_roots AS (
			SELECT DISTINCT canonical_id FROM distinct_roots
		),
		family AS (
			SELECT r.canonical_id, r.canonical_id AS member_id, ARRAY[r.canonical_id] AS path
			  FROM unique_roots r
			UNION ALL
			SELECT fam.canonical_id, c.id AS member_id, fam.path || c.id
			  FROM family fam
			  JOIN failure_signatures c ON c.merged_into_id = fam.member_id
			 WHERE NOT (c.id = ANY(fam.path))
		)
		SELECT DISTINCT
		       fam.canonical_id,
		       fam.member_id,
		       c.fingerprint,
		       c.algo_version,
		       c.error_class,
		       c.normalized_message,
		       c.top_frame,
		       mfs.first_seen_at
		  FROM family fam
		  JOIN failure_signatures c ON c.id = fam.canonical_id
		  JOIN failure_signatures mfs ON mfs.id = fam.member_id
	`, b.args...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load active canonical signature families: %w", err)
	}
	defer rows.Close()

	canonMap := map[uuid.UUID]*canonicalSigInfo{}
	memberToCanon := map[uuid.UUID]uuid.UUID{}
	memberSeen := map[uuid.UUID]struct{}{}

	for rows.Next() {
		var (
			canonID, memberID uuid.UUID
			fp, normMsg       string
			algo              int
			errCls, topFrame  *string
			firstSeen         time.Time
		)
		if err := rows.Scan(&canonID, &memberID, &fp, &algo, &errCls, &normMsg, &topFrame, &firstSeen); err != nil {
			return nil, nil, nil, fmt.Errorf("scan canonical signature family: %w", err)
		}
		info := canonMap[canonID]
		if info == nil {
			info = &canonicalSigInfo{
				ID:                canonID,
				Fingerprint:       fp,
				AlgoVersion:       algo,
				ErrorClass:        errCls,
				NormalizedMessage: verdicts.RedactString(normMsg),
				TopFrame:          redactOptionalFrame(topFrame),
				FirstSeenAt:       firstSeen,
				MergedIDs:         []string{},
			}
			canonMap[canonID] = info
		} else if firstSeen.Before(info.FirstSeenAt) {
			info.FirstSeenAt = firstSeen
		}
		memberToCanon[memberID] = canonID
		if _, exists := memberSeen[memberID]; !exists {
			memberSeen[memberID] = struct{}{}
			info.MemberIDs = append(info.MemberIDs, memberID)
			if memberID != canonID {
				info.MergedIDs = append(info.MergedIDs, memberID.String())
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}

	allMembers := make([]uuid.UUID, 0, len(memberSeen))
	for id := range memberSeen {
		allMembers = append(allMembers, id)
	}
	for _, info := range canonMap {
		sort.Strings(info.MergedIDs)
	}
	return canonMap, memberToCanon, allMembers, nil
}

type signatureFamilyDetail struct {
	CanonicalID           uuid.UUID
	RequestedMergedIntoID *string
	Fingerprint           string
	AlgoVersion           int
	ErrorClass            *string
	NormalizedMessage     string
	TopFrame              *string
	SampleMessage         *string
	FirstSeenAt           time.Time
	FirstSeenGroupID      *uuid.UUID
	MemberIDs             []uuid.UUID
	MergedSignatureIDs    []string
}

func (s *Store) loadSignatureFamilyByID(ctx context.Context, q dbQuerier, sigID uuid.UUID) (signatureFamilyDetail, bool, error) {
	rows, err := q.Query(ctx, `
		WITH RECURSIVE
		seed AS (
			SELECT id, merged_into_id
			  FROM failure_signatures
			 WHERE id = $1
		),
		up AS (
			SELECT fs.id AS cur_id, fs.merged_into_id, ARRAY[fs.id] AS path, 0 AS depth
			  FROM failure_signatures fs
			  JOIN seed s ON s.id = fs.id
			UNION ALL
			SELECT p.id AS cur_id, p.merged_into_id, u.path || p.id, u.depth + 1
			  FROM up u
			  JOIN failure_signatures p ON p.id = u.merged_into_id
			 WHERE u.merged_into_id IS NOT NULL
			   AND NOT (p.id = ANY(u.path))
		),
		terminal_up AS (
			SELECT cur_id, merged_into_id, path
			  FROM up
			 ORDER BY depth DESC
			 LIMIT 1
		),
		root AS (
			SELECT `+canonicalRootExprSQL+` AS canonical_id
			  FROM terminal_up
		),
		family AS (
			SELECT r.canonical_id, r.canonical_id AS member_id, ARRAY[r.canonical_id] AS path
			  FROM root r
			UNION ALL
			SELECT fam.canonical_id, c.id AS member_id, fam.path || c.id
			  FROM family fam
			  JOIN failure_signatures c ON c.merged_into_id = fam.member_id
			 WHERE NOT (c.id = ANY(fam.path))
		)
		SELECT DISTINCT
		       req.merged_into_id::text,
		       fam.canonical_id,
		       c.fingerprint,
		       c.algo_version,
		       c.error_class,
		       c.normalized_message,
		       c.top_frame,
		       c.sample_message,
		       fam.member_id,
		       mfs.first_seen_at,
		       mfs.first_seen_report_group_id
		  FROM family fam
		  JOIN failure_signatures req ON req.id = $1
		  JOIN failure_signatures c ON c.id = fam.canonical_id
		  JOIN failure_signatures mfs ON mfs.id = fam.member_id
	`, sigID)
	if err != nil {
		return signatureFamilyDetail{}, false, fmt.Errorf("load signature family %s: %w", sigID, err)
	}
	defer rows.Close()

	var (
		out      signatureFamilyDetail
		found    bool
		seenMem  = map[uuid.UUID]struct{}{}
		earliest time.Time
	)
	for rows.Next() {
		var (
			reqMergedInto     *string
			canonID, memberID uuid.UUID
			fp, normMsg       string
			algo              int
			errCls, topFrame  *string
			sampleMsg         *string
			memberFirstSeen   time.Time
			memberFirstGroup  *uuid.UUID
		)
		if err := rows.Scan(
			&reqMergedInto, &canonID, &fp, &algo, &errCls, &normMsg, &topFrame, &sampleMsg,
			&memberID, &memberFirstSeen, &memberFirstGroup,
		); err != nil {
			return signatureFamilyDetail{}, false, fmt.Errorf("scan signature family %s: %w", sigID, err)
		}
		// Stored error text is raw and outlives report deletion; strip credentials before serving it.
		normMsg = verdicts.RedactString(normMsg)
		if sampleMsg != nil {
			redacted := verdicts.RedactString(*sampleMsg)
			sampleMsg = &redacted
		}
		if !found {
			found = true
			out = signatureFamilyDetail{
				CanonicalID:           canonID,
				RequestedMergedIntoID: reqMergedInto,
				Fingerprint:           fp,
				AlgoVersion:           algo,
				ErrorClass:            errCls,
				NormalizedMessage:     StripLastLogLines(normMsg),
				TopFrame:              redactOptionalFrame(topFrame),
				SampleMessage:         sampleMsg,
				FirstSeenAt:           memberFirstSeen,
				FirstSeenGroupID:      memberFirstGroup,
				MergedSignatureIDs:    []string{},
			}
			earliest = memberFirstSeen
		} else if memberFirstSeen.Before(earliest) || (memberFirstSeen.Equal(earliest) && out.FirstSeenGroupID == nil && memberFirstGroup != nil) {
			earliest = memberFirstSeen
			out.FirstSeenAt = memberFirstSeen
			out.FirstSeenGroupID = memberFirstGroup
		}
		if _, ok := seenMem[memberID]; !ok {
			seenMem[memberID] = struct{}{}
			out.MemberIDs = append(out.MemberIDs, memberID)
			if memberID != canonID {
				out.MergedSignatureIDs = append(out.MergedSignatureIDs, memberID.String())
			}
		}
	}
	if err := rows.Err(); err != nil {
		return signatureFamilyDetail{}, false, err
	}
	if !found {
		return signatureFamilyDetail{}, false, nil
	}
	sort.Strings(out.MergedSignatureIDs)
	return out, true, nil
}

func (s *Store) loadFailureFirstSeen(ctx context.Context, q dbQuerier, firstSeenAt time.Time, groupID *uuid.UUID) (FailureFirstSeen, error) {
	fs := FailureFirstSeen{
		FirstSeenAt: firstSeenAt,
	}
	if groupID == nil || *groupID == uuid.Nil {
		return fs, nil
	}
	gidStr := groupID.String()
	fs.ReportGroupID = &gidStr

	var (
		repo, lane, rawBranch, runGroup, commitSHA, ghRunID, ghRunAttempt string
		prNum                                                             *int
	)
	err := q.QueryRow(ctx, `
		SELECT repository, name, COALESCE(branch, ''), COALESCE(run_group, ''), commit_sha,
		       COALESCE(gh_run_id, ''), COALESCE(gh_run_attempt, ''), gh_pr_number
		  FROM report_groups
		 WHERE id = $1
	`, *groupID).Scan(&repo, &lane, &rawBranch, &runGroup, &commitSHA, &ghRunID, &ghRunAttempt, &prNum)
	if errors.Is(err, pgx.ErrNoRows) {
		return fs, nil
	}
	if err != nil {
		return FailureFirstSeen{}, fmt.Errorf("load first_seen report_group: %w", err)
	}
	branch := stripBranchRefPrefix(rawBranch)
	fs.Repository = &repo
	fs.Lane = &lane
	fs.Branch = &branch
	fs.CommitSHA = &commitSHA
	fs.GHPRNumber = prNum
	fs.RunURL = appendGroupIDParam(buildRunURL(repo, rawBranch, commitSHA, lane, runGroup, ghRunID, ghRunAttempt), groupID.String())
	return fs, nil
}

func (s *Store) resolveFailureLatestRunURL(
	ctx context.Context,
	q dbQuerier,
	sigID uuid.UUID,
	memberIDs []uuid.UUID,
	f FilterParams,
) (string, bool) {
	u, err := s.loadFailureLatestRunURL(ctx, q, memberIDs, f)
	if err != nil {
		slog.Default().Warn("kpi failure detail latest run url lookup failed",
			slog.String("signature_id", sigID.String()),
			slog.String("error", err.Error()),
		)
		return "", false
	}
	return u, true
}

func (s *Store) loadFailureLatestRunURL(ctx context.Context, q dbQuerier, memberIDs []uuid.UUID, f FilterParams) (string, error) {
	if len(memberIDs) == 0 {
		return "", nil
	}
	b := &sqlFilterBuilder{}
	sigPH := b.add(memberIDs)
	fromPH := b.add(failureHistoryStart(f))
	toPH := b.add(f.CurToDate)
	where := fmt.Sprintf(
		"gs.signature_id = ANY(%s) AND gs.occurrence_count > 0 AND gs.metric_date >= %s AND gs.metric_date <= %s%s",
		sigPH, fromPH, toPH, b.appendSignatureExecFilters("gs", f),
	)

	var groupID, repo, lane, rawBranch, runGroup, commitSHA, ghRunID, ghRunAttempt string
	err := q.QueryRow(ctx, `
		SELECT rg.id::text, rg.repository, rg.name, COALESCE(rg.branch, ''), COALESCE(rg.run_group, ''),
		       rg.commit_sha, COALESCE(rg.gh_run_id, ''), COALESCE(rg.gh_run_attempt, '')
		  FROM kpi_group_signature_rollups gs
		  JOIN report_groups rg ON rg.id = gs.report_group_id
		 WHERE `+where+`
		 ORDER BY gs.last_seen_at DESC, rg.created_at DESC
		 LIMIT 1
	`, b.args...).Scan(&groupID, &repo, &lane, &rawBranch, &runGroup, &commitSHA, &ghRunID, &ghRunAttempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load latest failure run url: %w", err)
	}
	u := appendGroupIDParam(buildRunURL(repo, rawBranch, commitSHA, lane, runGroup, ghRunID, ghRunAttempt), groupID)
	if u == "/" {
		return "", nil
	}
	return u, nil
}

func hasScopeFilters(f FilterParams) bool {
	return f.App != "" || f.Repo != "" || f.Stage != "" || f.Lane != "" || f.Platform != ""
}

func (s *Store) loadScopedFirstSeenDays(
	ctx context.Context,
	q dbQuerier,
	memberToCanon map[uuid.UUID]uuid.UUID,
	toDate time.Time,
	f FilterParams,
) (map[uuid.UUID]int64, error) {
	if len(memberToCanon) == 0 || !hasScopeFilters(f) {
		return nil, nil
	}
	sigIDs := make([]uuid.UUID, 0, len(memberToCanon))
	for mid := range memberToCanon {
		sigIDs = append(sigIDs, mid)
	}
	b := &sqlFilterBuilder{}
	sigPH := b.add(sigIDs)
	toPH := b.add(toDate)
	where := fmt.Sprintf("m.signature_id = ANY(%s) AND m.metric_date <= %s AND m.occurrence_count > 0%s",
		sigPH, toPH, b.appendSignatureExecFilters("m", f))

	rows, err := q.Query(ctx, `
		SELECT m.signature_id, MIN(m.metric_date)
		  FROM kpi_daily_signature_metrics m
		 WHERE `+where+`
		 GROUP BY m.signature_id
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("load scoped signature first seen dates: %w", err)
	}
	defer rows.Close()

	out := map[uuid.UUID]int64{}
	for rows.Next() {
		var sigID uuid.UUID
		var minDate time.Time
		if err := rows.Scan(&sigID, &minDate); err != nil {
			return nil, fmt.Errorf("scan scoped signature first seen date: %w", err)
		}
		cid, ok := memberToCanon[sigID]
		if !ok {
			continue
		}
		d := utcDayNum(minDate)
		if cur, exists := out[cid]; !exists || d < cur {
			out[cid] = d
		}
	}
	return out, rows.Err()
}

func (s *Store) loadDailySignatureMetrics(
	ctx context.Context,
	q dbQuerier,
	memberIDs []uuid.UUID,
	fromDate, toDate time.Time,
	f FilterParams,
) ([]dailySigMetricRow, error) {
	if len(memberIDs) == 0 {
		return nil, nil
	}
	b := &sqlFilterBuilder{}
	sigPH := b.add(memberIDs)
	fromPH := b.add(fromDate)
	toPH := b.add(toDate)
	where := fmt.Sprintf("m.signature_id = ANY(%s) AND m.metric_date >= %s AND m.metric_date <= %s%s",
		sigPH, fromPH, toPH, b.appendSignatureExecFilters("m", f))

	rows, err := q.Query(ctx, `
		SELECT m.metric_date, m.repository, m.app, m.lane, m.signature_id,
		       m.occurrence_count, m.raw_attempt_count, m.group_count,
		       m.affected_test_ids, m.pr_numbers, m.last_seen_at
		  FROM kpi_daily_signature_metrics m
		 WHERE `+where,
		b.args...,
	)
	if err != nil {
		return nil, fmt.Errorf("load daily signature metrics: %w", err)
	}
	defer rows.Close()

	var out []dailySigMetricRow
	for rows.Next() {
		var r dailySigMetricRow
		if err := rows.Scan(
			&r.MetricDate, &r.Repository, &r.App, &r.Lane, &r.SignatureID,
			&r.OccurrenceCount, &r.RawAttemptCount, &r.GroupCount,
			&r.AffectedTestIDs, &r.PRNumbers, &r.LastSeenAt,
		); err != nil {
			return nil, fmt.Errorf("scan daily signature metric: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// failureGroupStats holds distinct report-group membership for one canonical signature.
type failureGroupStats struct {
	window       map[uuid.UUID]struct{}
	byDay        map[int64]map[uuid.UUID]struct{}
	byRepo       map[string]map[uuid.UUID]struct{}
	testWindow   map[uuid.UUID]map[uuid.UUID]struct{}
	testLastSeen map[uuid.UUID]time.Time
	execs        map[[3]string]struct{} // distinct window executions: (group, platform, "test_id:project")
	execsByRepo  map[string]int
}

func newFailureGroupStats() *failureGroupStats {
	return &failureGroupStats{
		window:       map[uuid.UUID]struct{}{},
		byDay:        map[int64]map[uuid.UUID]struct{}{},
		byRepo:       map[string]map[uuid.UUID]struct{}{},
		testWindow:   map[uuid.UUID]map[uuid.UUID]struct{}{},
		testLastSeen: map[uuid.UUID]time.Time{},
		execs:        map[[3]string]struct{}{},
		execsByRepo:  map[string]int{},
	}
}

func addToSet[K comparable](m map[K]map[uuid.UUID]struct{}, k K, id uuid.UUID) {
	set := m[k]
	if set == nil {
		set = map[uuid.UUID]struct{}{}
		m[k] = set
	}
	set[id] = struct{}{}
}

// distinctGroups7d counts distinct report groups in the trailing 7-day sub-window. Daily
// rollups are split per platform, so summing their group counts double counts groups.
func distinctGroups7d(byDay map[int64]map[uuid.UUID]struct{}, curFromDay, curToDay int64) int {
	seen := map[uuid.UUID]struct{}{}
	for d := max(curFromDay, curToDay-(StateWindowDays-1)); d <= curToDay; d++ {
		for gid := range byDay[d] {
			seen[gid] = struct{}{}
		}
	}
	return len(seen)
}

// loadFailureGroupStats counts each report group once per canonical signature from
// kpi_group_signature_rollups, which keeps group membership (the daily rollup does not).
// shortcut: per-test last_seen_at is the latest observation of the groups containing the
// test, since the rollup stores one timestamp per (group, platform, signature); upgrade
// when a per-test timestamp is rolled up.
func (s *Store) loadFailureGroupStats(
	ctx context.Context,
	q dbQuerier,
	memberToCanon map[uuid.UUID]uuid.UUID,
	fromDate time.Time,
	f FilterParams,
) (map[uuid.UUID]*failureGroupStats, error) {
	out := map[uuid.UUID]*failureGroupStats{}
	if len(memberToCanon) == 0 {
		return out, nil
	}
	memberIDs := make([]uuid.UUID, 0, len(memberToCanon))
	for id := range memberToCanon {
		memberIDs = append(memberIDs, id)
	}
	b := &sqlFilterBuilder{}
	sigPH := b.add(memberIDs)
	fromPH := b.add(fromDate)
	toPH := b.add(f.CurToDate)
	where := fmt.Sprintf("g.signature_id = ANY(%s) AND g.metric_date >= %s AND g.metric_date <= %s%s",
		sigPH, fromPH, toPH, b.appendSignatureExecFilters("g", f))

	rows, err := q.Query(ctx, `
		SELECT g.report_group_id, g.signature_id, g.repository, g.platform, g.metric_date, g.last_seen_at,
		       g.affected_test_ids, g.affected_test_projects
		  FROM kpi_group_signature_rollups g
		 WHERE `+where, b.args...)
	if err != nil {
		return nil, fmt.Errorf("load failure group stats: %w", err)
	}
	defer rows.Close()

	curFromDay, curToDay := utcDayNum(f.CurFromDate), utcDayNum(f.CurToDate)
	for rows.Next() {
		var gid, sigID uuid.UUID
		var repo, platform string
		var date, lastSeen time.Time
		var testIDs []uuid.UUID
		var testProjects []string
		if err := rows.Scan(&gid, &sigID, &repo, &platform, &date, &lastSeen, &testIDs, &testProjects); err != nil {
			return nil, fmt.Errorf("scan failure group stat: %w", err)
		}
		cid, ok := memberToCanon[sigID]
		if !ok {
			continue
		}
		gs := out[cid]
		if gs == nil {
			gs = newFailureGroupStats()
			out[cid] = gs
		}
		d := utcDayNum(date)
		addToSet(gs.byDay, d, gid)
		for _, tid := range testIDs {
			if ts, seen := gs.testLastSeen[tid]; !seen || lastSeen.After(ts) {
				gs.testLastSeen[tid] = lastSeen
			}
		}
		if d >= curFromDay && d <= curToDay {
			gs.window[gid] = struct{}{}
			addToSet(gs.byRepo, repo, gid)
			for _, tid := range testIDs {
				addToSet(gs.testWindow, tid, gid)
			}
			// Merged member signatures can hit the same execution; count it once.
			for _, tp := range testProjects {
				k := [3]string{gid.String(), platform, tp}
				if _, dup := gs.execs[k]; !dup {
					gs.execs[k] = struct{}{}
					gs.execsByRepo[repo]++ // a group belongs to one repository
				}
			}
		}
	}
	return out, rows.Err()
}

func (s *Store) loadDailyTestExecutions(
	ctx context.Context,
	q dbQuerier,
	testIDs []uuid.UUID,
	fromDate, toDate time.Time,
	f FilterParams,
) ([]dailyExecRow, error) {
	if len(testIDs) == 0 {
		return nil, nil
	}
	b := &sqlFilterBuilder{}
	testPH := b.add(testIDs)
	fromPH := b.add(fromDate)
	toPH := b.add(toDate)
	where := fmt.Sprintf("e.test_id = ANY(%s) AND e.metric_date >= %s AND e.metric_date <= %s%s",
		testPH, fromPH, toPH, b.appendSignatureExecFilters("e", f))

	rows, err := q.Query(ctx, `
		SELECT e.test_id, e.metric_date, e.repository,
		       COALESCE(SUM(e.run_count), 0)::integer,
		       COALESCE(SUM(e.fail_count), 0)::integer
		  FROM kpi_daily_test_executions e
		 WHERE `+where+`
		 GROUP BY e.test_id, e.metric_date, e.repository
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("load daily test executions: %w", err)
	}
	defer rows.Close()

	var out []dailyExecRow
	for rows.Next() {
		var r dailyExecRow
		if err := rows.Scan(&r.TestID, &r.MetricDate, &r.Repository, &r.RunCount, &r.FailCount); err != nil {
			return nil, fmt.Errorf("scan daily test execution: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) loadAffectedTestsMetadata(
	ctx context.Context,
	q dbQuerier,
	testIDs []uuid.UUID,
	groupCounts map[uuid.UUID]int,
	runCounts map[uuid.UUID]int,
	failCounts map[uuid.UUID]int,
	lastSeenMap map[uuid.UUID]time.Time,
) ([]FailureAffectedTest, error) {
	if len(testIDs) == 0 {
		return []FailureAffectedTest{}, nil
	}
	selected := testIDs
	if len(selected) > maxFailureDetailAffectedTests {
		selected = append([]uuid.UUID(nil), testIDs...)
		sort.Slice(selected, func(i, j int) bool {
			gi, gj := groupCounts[selected[i]], groupCounts[selected[j]]
			if gi != gj {
				return gi > gj
			}
			ri, rj := runCounts[selected[i]], runCounts[selected[j]]
			if ri != rj {
				return ri > rj
			}
			return selected[i].String() < selected[j].String()
		})
		selected = selected[:maxFailureDetailAffectedTests]
	}
	rows, err := q.Query(ctx, `
		SELECT id, test_key, zephyr_key, file, full_title, repository, framework
		  FROM tests
		 WHERE id = ANY($1)
	`, selected)
	if err != nil {
		return nil, fmt.Errorf("load affected tests metadata: %w", err)
	}
	defer rows.Close()

	out := make([]FailureAffectedTest, 0, len(testIDs))
	for rows.Next() {
		var (
			id                                 uuid.UUID
			testKey, file, fullTitle, repo, fw string
			zephyr                             *string
		)
		if err := rows.Scan(&id, &testKey, &zephyr, &file, &fullTitle, &repo, &fw); err != nil {
			return nil, fmt.Errorf("scan affected test metadata: %w", err)
		}
		out = append(out, FailureAffectedTest{
			TestID:     id.String(),
			TestKey:    testKey,
			ZephyrKey:  zephyr,
			File:       file,
			FullTitle:  fullTitle,
			Repository: repo,
			Framework:  fw,
			GroupCount: groupCounts[id],
			RunCount:   runCounts[id],
			FailCount:  failCounts[id],
			LastSeenAt: lastSeenMap[id],
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].GroupCount != out[j].GroupCount {
			return out[i].GroupCount > out[j].GroupCount
		}
		if out[i].RunCount != out[j].RunCount {
			return out[i].RunCount > out[j].RunCount
		}
		if out[i].FullTitle != out[j].FullTitle {
			return out[i].FullTitle < out[j].FullTitle
		}
		return out[i].TestID < out[j].TestID
	})
	return out, nil
}

func appendVerdictScopeFilters(b *sqlFilterBuilder, f FilterParams) string {
	var sb strings.Builder
	if f.Repo != "" {
		ph := b.add(f.Repo)
		if strings.Contains(f.Repo, "/") {
			fmt.Fprintf(&sb, " AND lower(v.repository) = lower(%s)", ph)
		} else {
			fmt.Fprintf(&sb, " AND (lower(v.repository) = lower(%s) OR lower(split_part(v.repository, '/', 2)) = lower(%s))", ph, ph)
		}
	}
	if f.App != "" {
		ph := b.add(f.App)
		fmt.Fprintf(&sb, ` AND COALESCE(
			(SELECT ap.app FROM apps ap WHERE lower(ap.repository) = lower(v.repository) ORDER BY (ap.repository = v.repository) DESC LIMIT 1),
			NULLIF(split_part(v.repository, '/', 2), ''),
			v.repository
		) = %s`, ph)
	}
	return sb.String()
}

func (s *Store) loadLatestVerdictLabelsBatch(
	ctx context.Context,
	q dbQuerier,
	memberToCanon map[uuid.UUID]uuid.UUID,
	f FilterParams,
) (map[uuid.UUID]string, error) {
	if len(memberToCanon) == 0 {
		return map[uuid.UUID]string{}, nil
	}
	sigIDs := make([]uuid.UUID, 0, len(memberToCanon))
	canonIDs := make([]uuid.UUID, 0, len(memberToCanon))
	for mid, cid := range memberToCanon {
		sigIDs = append(sigIDs, mid)
		canonIDs = append(canonIDs, cid)
	}

	b := &sqlFilterBuilder{}
	sigPH := b.add(sigIDs)
	canonPH := b.add(canonIDs)
	scopeWhere := appendVerdictScopeFilters(b, f)

	// error_context is deliberately omitted from SELECT so it can never leak.
	rows, err := q.Query(ctx, `
		WITH sig_map AS (
			SELECT * FROM UNNEST(`+sigPH+`::uuid[], `+canonPH+`::uuid[]) AS m(sig_id, canonical_id)
		)
		SELECT DISTINCT ON (sm.canonical_id)
		       sm.canonical_id,
		       v.label
		  FROM verdicts v
		  JOIN sig_map sm ON sm.sig_id = v.signature_id
		 WHERE v.superseded_at IS NULL`+scopeWhere+`
		 ORDER BY sm.canonical_id, v.created_at DESC, v.id DESC
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("load latest verdict labels: %w", err)
	}
	defer rows.Close()

	out := map[uuid.UUID]string{}
	for rows.Next() {
		var cid uuid.UUID
		var label string
		if err := rows.Scan(&cid, &label); err != nil {
			return nil, fmt.Errorf("scan latest verdict label: %w", err)
		}
		out[cid] = label
	}
	return out, rows.Err()
}

func (s *Store) loadLatestFailureVerdict(
	ctx context.Context,
	q dbQuerier,
	memberIDs []uuid.UUID,
	f FilterParams,
) (*FailureVerdict, error) {
	if len(memberIDs) == 0 {
		return nil, nil
	}
	b := &sqlFilterBuilder{}
	sigPH := b.add(memberIDs)
	scopeWhere := appendVerdictScopeFilters(b, f)

	// error_context is deliberately omitted from SELECT so it can never leak.
	var v FailureVerdict
	err := q.QueryRow(ctx, `
		SELECT v.id::text, v.label, v.decided_by, v.rule, v.confidence::float8,
		       v.summary, v.model, v.triage_url, v.created_at
		  FROM verdicts v
		 WHERE v.signature_id = ANY(`+sigPH+`)
		   AND v.superseded_at IS NULL`+scopeWhere+`
		 ORDER BY v.created_at DESC, v.id DESC
		 LIMIT 1
	`, b.args...).Scan(
		&v.ID, &v.Label, &v.DecidedBy, &v.Rule, &v.Confidence,
		&v.Summary, &v.Model, &v.TriageURL, &v.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load latest failure verdict: %w", err)
	}
	if v.Summary != nil {
		redacted := verdicts.RedactString(*v.Summary)
		v.Summary = &redacted
	}
	return &v, nil
}

// computeFailureState evaluates Active / Resurfaced / Quiet / Not enough runs
// (never "Fixed") and quiet_days from daily occurrence and execution counts.
func computeFailureState(
	todayDay int64,
	hasOcc bool,
	firstSeenDay int64,
	occByDay map[int64]int,
	runsByDay map[int64]int,
) (string, *int) {
	trailing7dStart := todayDay - (StateWindowDays - 1)
	occ7d := sumDays(occByDay, trailing7dStart, todayDay)
	runs7d := sumDays(runsByDay, trailing7dStart, todayDay)

	if occ7d == 0 {
		var quietDays *int
		if hasOcc {
			var lastOccDay int64
			foundLast := false
			for d, cnt := range occByDay {
				if cnt > 0 && d <= todayDay && (!foundLast || d > lastOccDay) {
					lastOccDay = d
					foundLast = true
				}
			}
			if foundLast {
				qd := int(todayDay - lastOccDay)
				quietDays = &qd
			}
		}
		if runs7d >= QuietRunThreshold {
			return FailureStateQuiet, quietDays
		}
		return FailureStateNotEnoughRuns, quietDays
	}

	// occ7d > 0: check whether a 7-consecutive-day Quiet window (0 occurrences and >= 500 runs)
	// existed strictly after firstSeenDay and strictly before the latest occurrence in trailing 7d.
	var maxRecurrenceDay int64
	for d := trailing7dStart; d <= todayDay; d++ {
		if occByDay[d] > 0 {
			maxRecurrenceDay = d
		}
	}

	scanStart := firstSeenDay + 1
	if minBound := todayDay - failureHistoryMaxDays; scanStart < minBound {
		scanStart = minBound
	}
	lastWindowStart := maxRecurrenceDay - StateWindowDays
	if scanStart <= lastWindowStart {
		// Initialize sliding 7-day sums over [scanStart, scanStart + StateWindowDays - 1].
		var winOcc, winRuns int
		for d := scanStart; d < scanStart+StateWindowDays; d++ {
			winOcc += occByDay[d]
			winRuns += runsByDay[d]
		}
		for wStart := scanStart; wStart <= lastWindowStart; wStart++ {
			if winOcc == 0 && winRuns >= QuietRunThreshold {
				return FailureStateResurfaced, nil
			}
			winOcc -= occByDay[wStart]
			winRuns -= runsByDay[wStart]
			nextDay := wStart + StateWindowDays
			winOcc += occByDay[nextDay]
			winRuns += runsByDay[nextDay]
		}
	}

	return FailureStateActive, nil
}

func cmpFloatPtrDescNullsLastOrdered(a, b *float64) int {
	if (a == nil) != (b == nil) {
		if a != nil {
			return -1
		}
		return 1
	}
	if a != nil && *a != *b {
		if *a > *b {
			return -1
		}
		return 1
	}
	return 0
}

func cmpFailureRow(a, b RecurringFailureRow, sortBy string) int {
	switch sortBy {
	case SortRateDesc:
		if c := cmpFloatPtrDescNullsLastOrdered(a.RatePer1k, b.RatePer1k); c != 0 {
			return c
		}
	case SortTrendDesc:
		if c := cmpFloatPtrDescNullsLastOrdered(a.DeltaRatePer1k, b.DeltaRatePer1k); c != 0 {
			return c
		}
		if c := cmpFloatPtrDescNullsLastOrdered(a.RatePer1k14d, b.RatePer1k14d); c != 0 {
			return c
		}
	case SortLastSeenDesc:
		if !a.LastSeenAt.Equal(b.LastSeenAt) {
			if a.LastSeenAt.After(b.LastSeenAt) {
				return -1
			}
			return 1
		}
	case SortNameAsc:
		if a.NormalizedMessage != b.NormalizedMessage {
			if a.NormalizedMessage < b.NormalizedMessage {
				return -1
			}
			return 1
		}
	}

	if a.OccurrenceCount != b.OccurrenceCount {
		if a.OccurrenceCount > b.OccurrenceCount {
			return -1
		}
		return 1
	}
	if c := cmpFloatPtrDescNullsLastOrdered(a.RatePer1k, b.RatePer1k); c != 0 {
		return c
	}
	if !a.LastSeenAt.Equal(b.LastSeenAt) {
		if a.LastSeenAt.After(b.LastSeenAt) {
			return -1
		}
		return 1
	}
	return strings.Compare(a.SignatureID, b.SignatureID)
}

func sortRecurringFailures(rows []RecurringFailureRow, sortBy string) {
	sort.Slice(rows, func(i, j int) bool {
		return cmpFailureRow(rows[i], rows[j], sortBy) < 0
	})
}

func ratePer1kPtr(occurrences, affectedRuns int) *float64 {
	if affectedRuns <= 0 {
		return nil
	}
	v := math.Round(float64(occurrences)*10000.0/float64(affectedRuns)) / 10.0
	if v > 1000.0 {
		v = 1000.0
	}
	return &v
}

func affectedRunPctPtr(hitExecs, affectedRuns int) *float64 {
	if affectedRuns <= 0 {
		return nil
	}
	v := math.Round(float64(hitExecs)*1000.0/float64(affectedRuns)) / 10.0
	if v > 100.0 {
		v = 100.0
	}
	return &v
}

func utcDayNum(t time.Time) int64 {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400
}

func sumDays(m map[int64]int, fromDay, toDay int64) int {
	total := 0
	for d := fromDay; d <= toDay; d++ {
		total += m[d]
	}
	return total
}

func mapKeysUUID(m map[uuid.UUID]struct{}) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	return out
}

func sortedSetStrings(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func sortedSetInts(m map[int]struct{}) []int {
	out := make([]int, 0, len(m))
	for n := range m {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

// Redesigned failures index filter state constants.
const (
	FailuresTabActive  = "active"
	FailuresTabDormant = "dormant"
	FailuresTabNew     = "new"
	FailuresTabRising  = "rising"
	FailuresTabAll     = "all"
)

// FailuresIndexSummary extends RecurringFailuresSummary with M2b tab counts.
type FailuresIndexSummary struct {
	TotalSignatures    int  `json:"total_signatures"`
	ActiveCount        int  `json:"active_count"`
	ResurfacedCount    int  `json:"resurfaced_count"`
	QuietCount         int  `json:"quiet_count"`
	NotEnoughRunsCount int  `json:"not_enough_runs_count"`
	DormantCount       int  `json:"dormant_count"`
	NewCount           int  `json:"new_count"`
	RisingCount        int  `json:"rising_count"`
	HistoryTooShort    bool `json:"history_too_short"`
	TotalOccurrences   int  `json:"total_occurrences"`
	TriagedCount       int  `json:"triaged_count"`
}

// SharedRootCauseGroup clusters active failure patterns sharing a domain token.
type SharedRootCauseGroup struct {
	Token             string   `json:"token"`
	Label             string   `json:"label"`
	SignatureCount    int      `json:"signature_count"`
	DistinctTestCount int      `json:"distinct_test_count,omitempty"`
	TotalOccurrences  int      `json:"total_occurrences"`
	SignatureIDs      []string `json:"signature_ids"`
	SampleSummary     string   `json:"sample_summary"`
	MemberSignatures  []string `json:"member_signatures,omitempty"`
}

// ErrorTypeChip holds per-category pattern counts for filter chips on GET /api/v1/kpi/failures.
type ErrorTypeChip struct {
	Category      string `json:"category"`
	CategoryClass string `json:"category_class"`
	Count         int    `json:"count"`
}

// FailuresIndexResponse is the wire shape for redesigned GET /api/v1/kpi/failures.
type FailuresIndexResponse struct {
	ComputedAt       time.Time                       `json:"computed_at"`
	Filters          FilterParams                    `json:"filters"`
	FilterOptions    FilterOptions                   `json:"filter_options"`
	StateFilter      string                          `json:"state_filter"`
	ErrorTypeFilter  string                          `json:"error_type_filter,omitempty"`
	TokenFilter      string                          `json:"token_filter,omitempty"`
	SearchQuery      string                          `json:"search_query,omitempty"`
	WindowDays       int                             `json:"window_days"`
	SampleSize       int                             `json:"sample_size"`
	Notices          []string                        `json:"notices"`
	Summary          FailuresIndexSummary            `json:"summary"`
	SharedRootCauses []SharedRootCauseGroup          `json:"shared_root_causes"`
	ErrorTypeChips   []ErrorTypeChip                 `json:"error_type_chips"`
	LaneCoverage     LaneCoverage                    `json:"lane_coverage"`
	Page             CursorPage[RecurringFailureRow] `json:"page"`
}

type failuresCursor struct {
	Sort        string    `json:"s"`
	SignatureID string    `json:"id"`
	Occ         int       `json:"o"`
	RatePer1k   *float64  `json:"r,omitempty"`
	DeltaRate   *float64  `json:"d,omitempty"`
	Rate14d     *float64  `json:"r14,omitempty"`
	LastSeenAt  time.Time `json:"ls"`
	NormMsg     string    `json:"m,omitempty"`
	Dir         string    `json:"dir,omitempty"`
}

var allowedErrorTypeCategories = []string{
	"UI Timeout",
	"API Error",
	"Element Missing",
	"Assertion",
	"Infra",
	"Hook Timeout",
	"Browser Closed",
	"Failure",
}

// QueryFailuresIndex computes GET /api/v1/kpi/failures with state tabs, error type chips,
// token-grouped top 3 shared root causes, 14d sparkline trends, and keyset CursorPage pagination.
func (s *Store) QueryFailuresIndex(
	ctx context.Context,
	f FilterParams,
	stateFilter string,
	errorType string,
	tokenFilter string,
	searchQ string,
	rawCursor string,
) (FailuresIndexResponse, error) {
	if s == nil || s.Pool == nil {
		return FailuresIndexResponse{}, errors.New("kpi store pool is nil")
	}
	if f.Limit <= 0 {
		f.Limit = DefaultKeysetLimit
	}
	if f.Limit > MaxKeysetLimit {
		f.Limit = MaxKeysetLimit
	}
	if f.Sort == "" {
		f.Sort = SortOccurrencesDesc
	}
	var notices []string
	stateFilter = SanitizeEnumParam("state", stateFilter, FailuresTabActive,
		[]string{FailuresTabActive, FailuresTabDormant, FailuresTabNew, FailuresTabRising, FailuresTabAll},
		nil, &notices)
	errorType = SanitizeEnumParam("error_type", errorType, "", allowedErrorTypeCategories,
		map[string]string{
			"ui_timeout":      "UI Timeout",
			"api_error":       "API Error",
			"element_missing": "Element Missing",
			"assertion":       "Assertion",
			"infra":           "Infra",
			"hook_timeout":    "Hook Timeout",
			"browser_closed":  "Browser Closed",
			"failure":         "Failure",
		}, &notices)
	tokenFilter = strings.ToLower(SanitizeSearchQuery(tokenFilter, 64, &notices))
	searchQ = SanitizeSearchQuery(searchQ, 128, &notices)

	cur, hasCur := DecodeCursorPermissive(rawCursor, func(c failuresCursor) bool {
		_, err := uuid.Parse(c.SignatureID)
		return err == nil && c.Sort == f.Sort && isValidCursorDir(c.Dir)
	}, &notices)
	cursorKey := ""
	if hasCur {
		cursorKey = rawCursor
	}

	extra := fmt.Sprintf("%s:%q:%q:%q:%s", stateFilter, errorType, tokenFilter, searchQ, cursorKey)
	res, err := cachedQuery(ctx, s, filterCacheKey("failures-index", f, extra), func(ctx context.Context) (FailuresIndexResponse, error) {
		return s.queryFailuresIndexUncached(ctx, f, stateFilter, errorType, tokenFilter, searchQ, cur, hasCur)
	})
	if err != nil {
		return FailuresIndexResponse{}, err
	}
	res.Notices = notices
	return res, nil
}

func (s *Store) queryFailuresIndexUncached(
	ctx context.Context,
	f FilterParams,
	stateFilter, errorType, tokenFilter, searchQ string,
	cur failuresCursor,
	hasCur bool,
) (FailuresIndexResponse, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return FailuresIndexResponse{}, fmt.Errorf("begin failures index read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cov, err := s.queryLaneCoverageQ(ctx, tx, f, "", true, nil)
	if err != nil {
		return FailuresIndexResponse{}, err
	}

	allRows, baseSum, err := s.computeRecurringFailures(ctx, tx, f, true)
	if err != nil {
		return FailuresIndexResponse{}, err
	}

	historyTooShort := false
	eb := &sqlFilterBuilder{}
	eWhere := "m.occurrence_count > 0" + eb.appendSignatureExecFilters("m", f)
	var minMetricDate *time.Time
	if err := tx.QueryRow(ctx, `SELECT MIN(m.metric_date) FROM kpi_daily_signature_metrics m WHERE `+eWhere, eb.args...).Scan(&minMetricDate); err != nil {
		return FailuresIndexResponse{}, fmt.Errorf("failures min metric date: %w", err)
	}
	// Release the snapshot connection before the options loader acquires one from the pool.
	_ = tx.Rollback(ctx)
	if minMetricDate == nil {
		historyTooShort = true
	} else {
		spanDays := utcDayNum(f.CurToDate) - utcDayNum(*minMetricDate) + 1
		if spanDays < int64(2*TrendWindowDays) {
			historyTooShort = true
		}
	}
	if historyTooShort {
		for i := range allRows {
			if allRows[i].TrendDirection == trendNew {
				allRows[i].TrendDirection = trendSteady
			}
		}
	}

	sum := FailuresIndexSummary{
		TotalSignatures:    baseSum.TotalSignatures,
		ActiveCount:        baseSum.ActiveCount,
		ResurfacedCount:    baseSum.ResurfacedCount,
		QuietCount:         baseSum.QuietCount,
		NotEnoughRunsCount: baseSum.NotEnoughRunsCount,
		DormantCount:       baseSum.QuietCount + baseSum.NotEnoughRunsCount,
		HistoryTooShort:    historyTooShort,
		TotalOccurrences:   baseSum.TotalOccurrences,
		TriagedCount:       baseSum.TriagedCount,
	}

	chips, sharedCauses, filtered := classifyAndClusterFailures(allRows, &sum, stateFilter, errorType, tokenFilter, searchQ)
	sortRecurringFailures(filtered, f.Sort)

	page := sliceCursorPage(
		filtered, hasCur, hasCur && cur.Dir == cursorDirPrev, f.Limit,
		func(r RecurringFailureRow) bool { return failureRowBeforeCursor(r, cur, f.Sort) },
		func(r RecurringFailureRow) bool { return failureRowAfterCursor(r, cur, f.Sort) },
		func(r RecurringFailureRow, dir string) failuresCursor { return makeFailuresCursor(f.Sort, r, dir) },
	)
	filterOpts, optErr := s.loadFilterOptionsScopedUncached(ctx, f, FilterScopeFailures)
	if optErr != nil {
		filterOpts = emptyFilterOptions()
	}

	return FailuresIndexResponse{
		ComputedAt:       s.now(),
		Filters:          f,
		FilterOptions:    filterOpts,
		StateFilter:      stateFilter,
		ErrorTypeFilter:  errorType,
		TokenFilter:      tokenFilter,
		SearchQuery:      searchQ,
		WindowDays:       f.WindowDays,
		SampleSize:       sum.TotalSignatures,
		Notices:          []string{},
		Summary:          sum,
		SharedRootCauses: sharedCauses,
		ErrorTypeChips:   chips,
		LaneCoverage:     cov,
		Page:             page,
	}, nil
}

func makeFailuresCursor(sortBy string, r RecurringFailureRow, dir string) failuresCursor {
	normMsg := ""
	if sortBy == SortNameAsc {
		normMsg = r.NormalizedMessage
	}
	return failuresCursor{
		Sort:        sortBy,
		SignatureID: r.SignatureID,
		Occ:         r.OccurrenceCount,
		RatePer1k:   r.RatePer1k,
		DeltaRate:   r.DeltaRatePer1k,
		Rate14d:     r.RatePer1k14d,
		LastSeenAt:  r.LastSeenAt,
		NormMsg:     normMsg,
		Dir:         dir,
	}
}

func containsToken(tokens []string, target string) bool {
	for _, t := range tokens {
		if t == target {
			return true
		}
	}
	return false
}

type tokenAccum struct {
	occ        int
	sigIDs     map[string]struct{}
	testIDs    map[uuid.UUID]struct{}
	summaryOcc map[string]int
}

func classifyAndClusterFailures(
	allRows []RecurringFailureRow,
	sum *FailuresIndexSummary,
	stateFilter, errorType, tokenFilter, searchQ string,
) ([]ErrorTypeChip, []SharedRootCauseGroup, []RecurringFailureRow) {
	chipMap := map[string]ErrorTypeChip{}
	tokenClusters := map[string]*tokenAccum{}
	filtered := make([]RecurringFailureRow, 0, len(allRows))
	qLow := strings.ToLower(searchQ)

	for _, r := range allRows {
		isActive := r.State == FailureStateActive || r.State == FailureStateResurfaced
		isNew := isActive && !sum.HistoryTooShort && r.TrendDirection == trendNew
		isRising := isActive && r.TrendDirection == trendRising
		if isNew {
			sum.NewCount++
		}
		if isRising {
			sum.RisingCount++
		}

		if failureRowMatchesState(stateFilter, isActive, isNew, isRising) {
			ch := chipMap[r.Category]
			ch.Category = r.Category
			ch.CategoryClass = r.CategoryClass
			ch.Count++
			chipMap[r.Category] = ch
		}

		var tokens []string
		if isActive || tokenFilter != "" {
			tokens = ExtractDomainTokens(r.NormalizedMessage, r.TopFrame)
		}
		if isActive {
			recordTokenClusters(tokenClusters, tokens, r)
		}
		if failureRowMatchesFilters(r, stateFilter, errorType, tokenFilter, qLow, tokens, isActive, isNew, isRising) {
			filtered = append(filtered, r)
		}
	}

	return buildSortedErrorChips(chipMap), buildTopSharedRootCauses(tokenClusters), filtered
}

func squashAlnum(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func recordTokenClusters(clusters map[string]*tokenAccum, tokens []string, r RecurringFailureRow) {
	summarySquashed := squashAlnum(r.ShortSummary)
	for _, tok := range tokens {
		tokSquashed := squashAlnum(tok)
		if r.ShortSummary != "" && tokSquashed != "" && !strings.Contains(summarySquashed, tokSquashed) {
			continue
		}
		ta := clusters[tok]
		if ta == nil {
			ta = &tokenAccum{
				sigIDs:     map[string]struct{}{},
				testIDs:    map[uuid.UUID]struct{}{},
				summaryOcc: map[string]int{},
			}
			clusters[tok] = ta
		}
		if _, seen := ta.sigIDs[r.SignatureID]; !seen {
			ta.sigIDs[r.SignatureID] = struct{}{}
			ta.occ += r.OccurrenceCount
			for _, tid := range r.affectedTestIDs {
				ta.testIDs[tid] = struct{}{}
			}
			if r.ShortSummary != "" {
				if prev, ok := ta.summaryOcc[r.ShortSummary]; !ok || r.OccurrenceCount > prev {
					ta.summaryOcc[r.ShortSummary] = r.OccurrenceCount
				}
			}
		}
	}
}

func failureRowMatchesState(stateFilter string, isActive, isNew, isRising bool) bool {
	switch stateFilter {
	case FailuresTabActive:
		return isActive
	case FailuresTabDormant:
		return !isActive
	case FailuresTabNew:
		return isNew
	case FailuresTabRising:
		return isRising
	default:
		return true
	}
}

func failureRowMatchesFilters(
	r RecurringFailureRow,
	stateFilter, errorType, tokenFilter, qLow string,
	tokens []string,
	isActive, isNew, isRising bool,
) bool {
	if !failureRowMatchesState(stateFilter, isActive, isNew, isRising) {
		return false
	}
	if errorType != "" && !strings.EqualFold(r.Category, errorType) {
		return false
	}
	if tokenFilter != "" {
		if !containsToken(tokens, tokenFilter) {
			return false
		}
		if r.ShortSummary != "" {
			if tokSquashed := squashAlnum(tokenFilter); tokSquashed != "" && !strings.Contains(squashAlnum(r.ShortSummary), tokSquashed) {
				return false
			}
		}
	}
	if qLow != "" && !failureRowMatchesSearch(r, qLow) {
		return false
	}
	return true
}

func buildSortedErrorChips(chipMap map[string]ErrorTypeChip) []ErrorTypeChip {
	chips := make([]ErrorTypeChip, 0, len(chipMap))
	for _, ch := range chipMap {
		chips = append(chips, ch)
	}
	sort.Slice(chips, func(i, j int) bool {
		if chips[i].Count != chips[j].Count {
			return chips[i].Count > chips[j].Count
		}
		return chips[i].Category < chips[j].Category
	})
	return chips
}

func topClusterSummaries(summaryOcc map[string]int, limit int) []string {
	if len(summaryOcc) == 0 || limit <= 0 {
		return nil
	}
	type item struct {
		summary string
		occ     int
	}
	items := make([]item, 0, len(summaryOcc))
	for s, occ := range summaryOcc {
		items = append(items, item{summary: s, occ: occ})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].occ != items[j].occ {
			return items[i].occ > items[j].occ
		}
		return items[i].summary < items[j].summary
	})
	if len(items) > limit {
		items = items[:limit]
	}
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.summary
	}
	return out
}

func buildTopSharedRootCauses(tokenClusters map[string]*tokenAccum) []SharedRootCauseGroup {
	candidates := make([]SharedRootCauseGroup, 0, len(tokenClusters))
	for tok, ta := range tokenClusters {
		if len(ta.sigIDs) < 2 || len(ta.testIDs) < 2 {
			continue
		}
		ids := sortedSetStrings(ta.sigIDs)
		summaries := topClusterSummaries(ta.summaryOcc, 3)
		sample := ""
		if len(summaries) > 0 {
			sample = summaries[0]
		}
		candidates = append(candidates, SharedRootCauseGroup{
			Token:             tok,
			Label:             strings.ReplaceAll(tok, "_", " "),
			SignatureCount:    len(ids),
			DistinctTestCount: len(ta.testIDs),
			TotalOccurrences:  ta.occ,
			SignatureIDs:      ids,
			SampleSummary:     sample,
			MemberSignatures:  summaries,
		})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].SignatureCount != candidates[j].SignatureCount {
			return candidates[i].SignatureCount > candidates[j].SignatureCount
		}
		if candidates[i].TotalOccurrences != candidates[j].TotalOccurrences {
			return candidates[i].TotalOccurrences > candidates[j].TotalOccurrences
		}
		if len(candidates[i].Token) != len(candidates[j].Token) {
			return len(candidates[i].Token) > len(candidates[j].Token)
		}
		return candidates[i].Token < candidates[j].Token
	})

	sharedCauses := make([]SharedRootCauseGroup, 0, 3)
	selectedSets := make([]map[string]struct{}, 0, 3)
	for _, cand := range candidates {
		if isDuplicateOrSubsumedCause(cand.SignatureIDs, selectedSets) {
			continue
		}
		set := make(map[string]struct{}, len(cand.SignatureIDs))
		for _, id := range cand.SignatureIDs {
			set[id] = struct{}{}
		}
		selectedSets = append(selectedSets, set)
		sharedCauses = append(sharedCauses, cand)
		if len(sharedCauses) >= 3 {
			break
		}
	}
	return sharedCauses
}

func isDuplicateOrSubsumedCause(sigIDs []string, selectedSets []map[string]struct{}) bool {
	if len(sigIDs) == 0 {
		return true
	}
	for _, existing := range selectedSets {
		overlap := 0
		for _, id := range sigIDs {
			if _, ok := existing[id]; ok {
				overlap++
			}
		}
		// Skip identical sets, subsets, or clusters sharing >= 80% of their signatures with a higher-ranked group.
		if overlap == len(sigIDs) || (overlap*5 >= len(sigIDs)*4 && overlap*5 >= len(existing)*4) {
			return true
		}
	}
	return false
}

func failureRowMatchesSearch(r RecurringFailureRow, qLow string) bool {
	if strings.Contains(strings.ToLower(r.NormalizedMessage), qLow) ||
		strings.Contains(strings.ToLower(r.ShortSummary), qLow) ||
		strings.Contains(strings.ToLower(r.Category), qLow) {
		return true
	}
	if r.ErrorClass != nil && strings.Contains(strings.ToLower(*r.ErrorClass), qLow) {
		return true
	}
	if r.TopFrame != nil && strings.Contains(strings.ToLower(*r.TopFrame), qLow) {
		return true
	}
	for _, repo := range r.Repositories {
		if strings.Contains(strings.ToLower(repo), qLow) {
			return true
		}
	}
	for _, ln := range r.Lanes {
		if strings.Contains(strings.ToLower(ln), qLow) {
			return true
		}
	}
	return false
}

func failureRowFromCursor(cur failuresCursor) RecurringFailureRow {
	return RecurringFailureRow{
		SignatureID:       cur.SignatureID,
		OccurrenceCount:   cur.Occ,
		RatePer1k:         cur.RatePer1k,
		DeltaRatePer1k:    cur.DeltaRate,
		RatePer1k14d:      cur.Rate14d,
		LastSeenAt:        cur.LastSeenAt,
		NormalizedMessage: cur.NormMsg,
	}
}

func failureRowAfterCursor(r RecurringFailureRow, cur failuresCursor, sortBy string) bool {
	return cmpFailureRow(r, failureRowFromCursor(cur), sortBy) > 0
}

func failureRowBeforeCursor(r RecurringFailureRow, cur failuresCursor, sortBy string) bool {
	return cmpFailureRow(r, failureRowFromCursor(cur), sortBy) < 0
}

func redactOptionalFrame(frame *string) *string {
	if frame == nil {
		return nil
	}
	r := verdicts.RedactString(*frame)
	return &r
}
