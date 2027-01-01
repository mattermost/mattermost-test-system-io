package kpi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	for d, set := range gs.byDay {
		acc.groupByDay[d] = len(set)
	}
	for repo, set := range gs.byRepo {
		if ra := repoAccums[repo]; ra != nil {
			ra.groups = len(set)
		}
	}
	testGroupCount := make(map[uuid.UUID]int, len(gs.testWindow))
	for tid, set := range gs.testWindow {
		testGroupCount[tid] = len(set)
	}

	testList, err := s.loadStateTestIDs(ctx, tx, acc.historyTestIDs, fam.MemberIDs, f)
	if err != nil {
		return FailureDetailResponse{}, false, err
	}
	execRows, err := s.loadDailyTestExecutions(ctx, tx, testList, historyFrom, f.CurToDate, f)
	if err != nil {
		return FailureDetailResponse{}, false, err
	}

	runsByDay, testWinRuns, testWinFails, repoTestWinRuns := aggregateDetailExecs(execRows, curFromDay, curToDay)
	winRunsByDay := collectRunsForTestsWindow(acc.windowTestIDs, groupExecRunsByTestDay(execRows), curFromDay, curToDay)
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

	return FailureDetailResponse{
		Filters:              f,
		RequestedSignatureID: sigID.String(),
		CanonicalSignatureID: fam.CanonicalID.String(),
		MergedIntoID:         fam.RequestedMergedIntoID,
		MergedSignatureIDs:   fam.MergedSignatureIDs,
		Fingerprint:          fam.Fingerprint,
		AlgoVersion:          fam.AlgoVersion,
		ErrorClass:           fam.ErrorClass,
		NormalizedMessage:    fam.NormalizedMessage,
		TopFrame:             fam.TopFrame,
		SampleMessage:        fam.SampleMessage,
		State:                rates.state,
		QuietDays:            rates.quietDays,
		OccurrenceCount:      acc.windowOcc,
		RawAttemptCount:      acc.windowRaw,
		GroupCount:           acc.windowGroups,
		AffectedTestCount:    len(acc.windowTestIDs),
		AffectedTestRuns:     rates.affectedRunsWin,
		RatePer1k:            rates.rateWin,
		Occurrences14d:       acc.occ14d,
		AffectedRuns14d:      rates.affectedRuns14d,
		RatePer1k14d:         rates.rate14d,
		PriorOccurrences14d:  acc.priorOcc14d,
		PriorAffectedRuns14d: rates.priorAffectedRuns14d,
		PriorRatePer1k14d:    rates.priorRate14d,
		DeltaRatePer1k:       rates.deltaRate,
		Occurrences7d:        acc.occ7d,
		AffectedRuns7d:       rates.affectedRuns7d,
		LastSeenAt:           lastSeenPtr,
		FirstSeen:            firstSeen,
		LatestRunURL:         latestRunURL,
		LatestVerdict:        latestVerdict,
		DailySeries:          buildFailureDailySeries(f, acc, winRunsByDay),
		AffectedTests:        affectedTests,
		AffectedRepos:        buildAffectedRepos(repoAccums, repoTestWinRuns),
		PRNumbers:            sortedSetInts(acc.prs),
	}, shouldCache, nil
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
	occ14d         int
	priorOcc14d    int
	occ7d          int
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
	if dNum >= curToDay-(StateWindowDays-1) && dNum <= curToDay {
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

type repoAccum struct {
	app       string
	occ       int
	groups    int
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
				NormalizedMessage:     normMsg,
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
}

func newFailureGroupStats() *failureGroupStats {
	return &failureGroupStats{
		window:       map[uuid.UUID]struct{}{},
		byDay:        map[int64]map[uuid.UUID]struct{}{},
		byRepo:       map[string]map[uuid.UUID]struct{}{},
		testWindow:   map[uuid.UUID]map[uuid.UUID]struct{}{},
		testLastSeen: map[uuid.UUID]time.Time{},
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
		SELECT g.report_group_id, g.signature_id, g.repository, g.metric_date, g.last_seen_at, g.affected_test_ids
		  FROM kpi_group_signature_rollups g
		 WHERE `+where, b.args...)
	if err != nil {
		return nil, fmt.Errorf("load failure group stats: %w", err)
	}
	defer rows.Close()

	curFromDay, curToDay := utcDayNum(f.CurFromDate), utcDayNum(f.CurToDate)
	for rows.Next() {
		var gid, sigID uuid.UUID
		var repo string
		var date, lastSeen time.Time
		var testIDs []uuid.UUID
		if err := rows.Scan(&gid, &sigID, &repo, &date, &lastSeen, &testIDs); err != nil {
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
		}
	}
	return out, rows.Err()
}

func (s *Store) loadStateTestIDs(
	ctx context.Context,
	q dbQuerier,
	historyTestIDs map[uuid.UUID]struct{},
	memberIDs []uuid.UUID,
	f FilterParams,
) ([]uuid.UUID, error) {
	if len(historyTestIDs) > 0 {
		return mapKeysUUID(historyTestIDs), nil
	}
	rows, err := s.loadDailySignatureMetrics(ctx, q, memberIDs, time.Time{}, f.CurToDate, f)
	if err != nil {
		return nil, err
	}
	testIDs := map[uuid.UUID]struct{}{}
	for _, row := range rows {
		for _, tid := range row.AffectedTestIDs {
			testIDs[tid] = struct{}{}
		}
	}
	return mapKeysUUID(testIDs), nil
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

func ratePer1kPtr(occurrences, affectedRuns int) *float64 {
	if affectedRuns <= 0 {
		return nil
	}
	v := float64(occurrences) * 1000.0 / float64(affectedRuns)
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

func redactOptionalFrame(frame *string) *string {
	if frame == nil {
		return nil
	}
	r := verdicts.RedactString(*frame)
	return &r
}
