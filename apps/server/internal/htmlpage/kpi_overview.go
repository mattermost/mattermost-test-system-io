package htmlpage

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

// KPIRepoScorecardRow summarizes one repository's compatible health metrics on All Repos view.
type KPIRepoScorecardRow struct {
	Repository      string
	DisplayName     string
	Href            string
	PRsHref         string
	FlakyHref       string
	RunnersSummary  string
	IsOrchestrated  bool
	MainRunPassText string
	MainRunClass    string
	MainTestSub     string
	ZeroRetryText   string
	PRFalseRedText  string
	PRFalseRedSub   string
	FlakyText       string
	PRDurationText  string
	PRDurationSub   string
	TimeoutsText    string
	TimeoutsClass   string
}

// KPILaneBreakdownRow combines main pass, PR false-red, and PR duration per lane inside a repo tab.
type KPILaneBreakdownRow struct {
	Lane           string
	Href           string
	PRsHref        string
	Stage          string
	RunsCount      int
	RunPassText    string
	RunPassClass   string
	TestPassText   string
	ZeroRetryText  string
	PRDurationText string
	PRFalseRedText string
}

// KPIMainPassCard holds KPI 1 card data (single-repo view).
type KPIMainPassCard struct {
	ShowCard           bool
	HasData            bool
	HealthLabel        string
	HealthClass        string
	PrimaryRate        string
	PrimaryDelta       string
	DeltaClass         string
	PrimaryMeta        string
	FirstAttemptPassed int
	TotalTests         int
	LaneRate           string
	LanePassed         int
	LaneTotal          int
	HasStrict          bool
	StrictRate         string
	StrictPassed       int
	StrictTotal        int
}

// KPIPRFalseRedCard holds KPI 2 card data (single-repo view).
type KPIPRFalseRedCard struct {
	ShowCard             bool
	HasData              bool
	HealthLabel          string
	HealthClass          string
	HeadlineRate         string
	Delta                string
	DeltaClass           string
	SettledFalseRedLanes int
	SettledRedLanes      int
	UnsettledRedLanes    int
	SettledNote          string
	PRsHref              string
}

// KPIFlakyCard holds KPI 3 card data (single-repo view).
type KPIFlakyCard struct {
	HasData      bool
	HealthLabel  string
	HealthClass  string
	Count        int
	Delta        string
	DeltaClass   string
	BaselineNote string
	RuleNote     string
	FlakyHref    string
}

// KPIDurationCard holds KPI 5 + run completion card data (orchestrated repos).
type KPIDurationCard struct {
	ShowCard       bool
	HasData        bool
	P50            string
	P50Delta       string
	P50DeltaClass  string
	P90            string
	SampleCount    int
	SampleText     string
	TimedOutRuns   int
	CompletedRuns  int
	CompletionRate string
}

// KPIRecurringFailureRow holds one row in the recurring failures table.
type KPIRecurringFailureRow struct {
	SignatureID        string
	Href               string
	Title              string
	NormalizedMessage  string
	TopFrame           string
	StateLabel         string
	StateClass         string
	OccurrenceCount    int
	GroupCount         int
	AffectedTestCount  int
	MetaSummary        string
	DeltaRate14d       string
	DeltaClass         string
	LastSeenISO        string
	LastSeenRel        string
	ReposSummary       string
	LatestVerdictLabel string
}

// KPIOverviewPage is the V2 view model for GET /kpi.
// Author names and verdicts.error_context are intentionally omitted.
type KPIOverviewPage struct {
	Title             string
	Site              SiteInfo
	Filters           KPIFilterBar
	OverviewHref      string
	PRsHref           string
	FlakyHref         string
	IsAllRepos        bool
	ActiveRepoLabel   string
	PulseSummary      string
	HasScorecard      bool
	RepoScorecard     []KPIRepoScorecardRow
	HasLaneRows       bool
	LaneCountText     string
	LaneRows          []KPILaneBreakdownRow
	MainPass          KPIMainPassCard
	PRFalseRed        KPIPRFalseRedCard
	Flaky             KPIFlakyCard
	E2EDuration       KPIDurationCard
	HasWeekly         bool
	WeeklyBars        []KPIChartBar
	WeeklyChartW      int
	ShowAll           bool
	ActiveOnlyHref    string
	ShowAllHref       string
	ActiveTotalCount  int
	AllTotalCount     int
	DormantCount      int
	HasFailures       bool
	Failures          []KPIRecurringFailureRow
	Total             int
	TotalPatternsText string
	Page              int
	TotalPages        int
	RowStart          int
	ShowEnd           int
	ShowPagination    bool
	HasPrev           bool
	HasNext           bool
	PrevHref          string
	NextHref          string
	TriageVerdicts    KPITriageOverviewSummary
}

// KPITriageOverviewSummary holds compact PR AI-triage unblock/block counts for GET /kpi.
type KPITriageOverviewSummary struct {
	HasVerdicts           bool
	UnblockedPRCount      int
	UnblockedVerdictCount int
	BlockedPRCount        int
	BlockedVerdictCount   int
	OtherVerdictCount     int
	TotalTriagedPRCount   int
	TotalVerdicts         int
	UnblockReasonsText    string
	BlockReasonsText      string
	ViewAllHref           string
	UnblockedHref         string
	BlockedHref           string
}

// ApplyPRTriageOverview attaches AI-triage PR verdict summary metrics and deep-links to KPIOverviewPage.
func ApplyPRTriageOverview(page *KPIOverviewPage, tr kpi.PRTriageVerdictsResponse) {
	if page == nil {
		return
	}
	base := page.PRsHref
	s := KPITriageOverviewSummary{
		HasVerdicts:           tr.TotalVerdicts > 0,
		UnblockedPRCount:      tr.UnblockedPRCount,
		UnblockedVerdictCount: tr.UnblockedVerdictCount,
		BlockedPRCount:        tr.BlockedPRCount,
		BlockedVerdictCount:   tr.BlockedVerdictCount,
		OtherVerdictCount:     tr.OtherVerdictCount,
		TotalTriagedPRCount:   tr.TotalTriagedPRCount,
		TotalVerdicts:         tr.TotalVerdicts,
		UnblockReasonsText:    formatReasonCountList(tr.UnblockReasons, 3),
		BlockReasonsText:      formatReasonCountList(tr.BlockReasons, 3),
		ViewAllHref:           base + "#ai-triage",
		UnblockedHref:         appendQueryParam(base, "triage", kpiTriageUnblocked) + "#ai-triage",
		BlockedHref:           appendQueryParam(base, "triage", kpiTriageBlocked) + "#ai-triage",
	}
	page.TriageVerdicts = s
}

func formatReasonCountList(items []kpi.TriageReasonCount, maxItems int) string {
	if len(items) == 0 {
		return ""
	}
	limit := len(items)
	if maxItems > 0 && limit > maxItems {
		limit = maxItems
	}
	parts := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		parts = append(parts, fmt.Sprintf("%s (%d)", items[i].Reason, items[i].Count))
	}
	return strings.Join(parts, ", ")
}

func appendQueryParam(rawURL, key, val string) string {
	if val == "" {
		return rawURL
	}
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	return rawURL + sep + url.QueryEscape(key) + "=" + url.QueryEscape(val)
}

// BuildKPIOverviewPage maps KPI summary and failures into KPIOverviewPage defaulting to Active-only.
func BuildKPIOverviewPage(
	site SiteInfo,
	opts kpi.FilterOptions,
	summary kpi.SummaryResponse,
	failures kpi.FailuresResponse,
	now time.Time,
) KPIOverviewPage {
	return BuildKPIOverviewPageWithShow(site, opts, summary, failures, now, false)
}

// BuildKPIOverviewPageWithShow maps KPI summary and failures into KPIOverviewPage with explicit ShowAll toggle.
func BuildKPIOverviewPageWithShow(
	site SiteInfo,
	opts kpi.FilterOptions,
	summary kpi.SummaryResponse,
	failures kpi.FailuresResponse,
	now time.Time,
	showAll bool,
) KPIOverviewPage {
	mode := ""
	if showAll {
		mode = kpiShowAll
	}
	return BuildKPIOverviewPageWithShowMode(site, opts, summary, failures, now, mode)
}

// BuildKPIOverviewPageWithShowMode maps KPI summary and failures into KPIOverviewPage while preserving explicit show mode ("", "all", "active").
func BuildKPIOverviewPageWithShowMode(
	site SiteInfo,
	opts kpi.FilterOptions,
	summary kpi.SummaryResponse,
	failures kpi.FailuresResponse,
	now time.Time,
	showMode string,
) KPIOverviewPage {
	showAll := showMode == kpiShowAll
	filterParams := failures.Filters
	if filterParams.Window == "" {
		filterParams = summary.Filters
	}
	filterBar := buildKPIFilterBarWithShowMode(filterParams, opts, "/kpi", kpi.SortOccurrencesDesc, kpiOverviewSortOptions, showMode)

	overviewHref := kpiHref("/kpi", filterBar.State, 1, "", false)
	prsHref := kpiHref("/kpi/prs", filterBar.State, 1, "", false)
	flakyHref := kpiFlakyHref(filterBar.State)
	activeOnlyHref := kpiOverviewHref(filterBar.State, false)
	showAllHref := kpiOverviewHref(filterBar.State, true)

	isAllRepos := !filterBar.IsSingleRepo && filterBar.State.Lane == ""
	activeRepoLabel := ""
	switch {
	case filterBar.State.Repo != "":
		activeRepoLabel = friendlyRepoName(filterBar.State.Repo)
	case filterBar.State.App != "":
		activeRepoLabel = filterBar.State.App
	case filterBar.State.Lane != "":
		activeRepoLabel = filterBar.State.Lane
	}
	pulseScopeLabel := activeRepoLabel
	if filterBar.State.Lane != "" && activeRepoLabel != "" && activeRepoLabel != filterBar.State.Lane {
		pulseScopeLabel = activeRepoLabel + " · " + filterBar.State.Lane
	}

	scorecard := buildRepoScorecard(opts, summary, filterBar.State)
	var laneRows []KPILaneBreakdownRow
	if filterBar.State.Lane == "" {
		laneRows = buildLaneBreakdown(summary, filterBar.State)
	}

	mainCard := buildMainPassCard(summary.MainPassRate)
	prCard := buildPRFalseRedCard(summary.PRFalseRed, prsHref)
	flakyCard := buildFlakyCard(summary, flakyHref)
	durCard := buildDurationCard(summary)

	recSum := failures.Summary
	if recSum.TotalSignatures == 0 && summary.RecurringFailures != nil {
		recSum = *summary.RecurringFailures
	}
	activeTotal := recSum.ActiveCount + recSum.ResurfacedCount
	dormantTotal := recSum.QuietCount + recSum.NotEnoughRunsCount
	if activeTotal == 0 && recSum.TotalSignatures > 0 {
		activeState := filterBar.State
		activeState.ShowActive = true
		activeOnlyHref = kpiOverviewHref(activeState, false)
	}

	if filterBar.State.Lane != "" {
		if mainCard.HasData && !prCard.HasData && prCard.UnsettledRedLanes == 0 {
			prCard.ShowCard = false
		}
		if !mainCard.HasData && (prCard.HasData || prCard.UnsettledRedLanes > 0 || durCard.HasData) {
			mainCard.ShowCard = false
		}
	}

	minWeeklyActive := 1
	if filterBar.State.Lane != "" {
		minWeeklyActive = 2
	}
	weeklyBars, chartW := buildWeeklyChartBars(summary.WeeklySeries, minWeeklyActive)

	rowState := filterBar.State
	if failures.Pagination.Page > 0 {
		rowState.Page = failures.Pagination.Page
	}
	failureRows := buildFailureTableRows(failures.Failures, rowState, now)
	pag := buildKPIPagination(filterBar.State, failures.Pagination.Page, failures.Pagination.Limit, failures.Pagination.Total, failures.Pagination.TotalPages)

	pulse := buildOverviewPulse(isAllRepos, pulseScopeLabel, filterBar.State.Window, scorecard, mainCard, flakyCard, activeTotal)

	return KPIOverviewPage{
		Title:             "KPIs · Test System IO",
		Site:              site,
		Filters:           filterBar,
		OverviewHref:      overviewHref,
		PRsHref:           prsHref,
		FlakyHref:         flakyHref,
		IsAllRepos:        isAllRepos,
		ActiveRepoLabel:   activeRepoLabel,
		PulseSummary:      pulse,
		HasScorecard:      len(scorecard) > 0,
		RepoScorecard:     scorecard,
		HasLaneRows:       len(laneRows) > 0,
		LaneCountText:     pluralize(len(laneRows), "active lane", "active lanes"),
		LaneRows:          laneRows,
		MainPass:          mainCard,
		PRFalseRed:        prCard,
		Flaky:             flakyCard,
		E2EDuration:       durCard,
		HasWeekly:         !isAllRepos && len(weeklyBars) > 0,
		WeeklyBars:        weeklyBars,
		WeeklyChartW:      chartW,
		ShowAll:           showAll,
		ActiveOnlyHref:    activeOnlyHref,
		ShowAllHref:       showAllHref,
		ActiveTotalCount:  activeTotal,
		AllTotalCount:     recSum.TotalSignatures,
		DormantCount:      dormantTotal,
		HasFailures:       len(failureRows) > 0,
		Failures:          failureRows,
		Total:             failures.Pagination.Total,
		TotalPatternsText: pluralize(failures.Pagination.Total, "failure pattern", "failure patterns"),
		Page:              pag.Page,
		TotalPages:        pag.TotalPages,
		RowStart:          pag.RowStart,
		ShowEnd:           pag.ShowEnd,
		ShowPagination:    pag.ShowPagination,
		HasPrev:           pag.HasPrev,
		HasNext:           pag.HasNext,
		PrevHref:          pag.PrevHref,
		NextHref:          pag.NextHref,
	}
}

func buildMainPassCard(mp kpi.MainPassRate) KPIMainPassCard {
	tl := mp.TestLevel
	ll := mp.LaneLevel
	mainRate := formatPct(ll.PassRate)
	mainDelta := formatDeltaPP(ll.DeltaPP)
	mainDeltaClass := deltaClassHigherGood(ll.DeltaPP)
	mainHealthLabel, mainHealthClass := healthBadgeHigherGood(ll.PassRate, 90, 75)
	if ll.TotalLanes > 0 && ll.TotalLanes < 3 {
		mainHealthLabel = kpiLabelLowSample
		mainHealthClass = kpiBadgeNeutral
	}
	if ll.TotalLanes == 0 && tl.TotalTests > 0 {
		mainRate = formatPct(tl.PassRate)
		mainDelta = formatDeltaPP(tl.DeltaPP)
		mainDeltaClass = deltaClassHigherGood(tl.DeltaPP)
		mainHealthLabel, mainHealthClass = healthBadgeHigherGood(tl.PassRate, 95, 85)
		if tl.TotalTests < 10 {
			mainHealthLabel = kpiLabelLowSample
			mainHealthClass = kpiBadgeNeutral
		}
	}
	mainMeta := fmt.Sprintf(
		"%d of %s green · %s first-try tests (%d/%d)",
		ll.PassedLanes,
		pluralize(ll.TotalLanes, "run", "runs"),
		formatPct(tl.PassRate),
		tl.FirstAttemptPassed,
		tl.TotalTests,
	)
	return KPIMainPassCard{
		ShowCard:           true,
		HasData:            tl.TotalTests > 0 || ll.TotalLanes > 0,
		HealthLabel:        mainHealthLabel,
		HealthClass:        mainHealthClass,
		PrimaryRate:        mainRate,
		PrimaryDelta:       mainDelta,
		DeltaClass:         mainDeltaClass,
		PrimaryMeta:        mainMeta,
		FirstAttemptPassed: tl.FirstAttemptPassed,
		TotalTests:         tl.TotalTests,
		LaneRate:           formatPct(ll.PassRate),
		LanePassed:         ll.PassedLanes,
		LaneTotal:          ll.TotalLanes,
		HasStrict:          ll.StrictTotalLanes > 0,
		StrictRate:         formatPct(ll.StrictPassRate),
		StrictPassed:       ll.StrictPassedLanes,
		StrictTotal:        ll.StrictTotalLanes,
	}
}

func buildFlakyCard(summary kpi.SummaryResponse, flakyHref string) KPIFlakyCard {
	flakyHasData := summary.FlakyTests.LaneCoverage.TotalRuns > 0 || summary.FlakyTests.Count > 0
	var flakyHealthLabel, flakyHealthClass string
	if flakyHasData {
		cnt := float64(summary.FlakyTests.Count)
		flakyHealthLabel, flakyHealthClass = healthBadgeLowerGood(&cnt, 0, 5)
	}
	flakyBaselineNote := ""
	if flakyHasData && summary.FlakyTests.Delta == nil {
		flakyBaselineNote = " · no prior 14d baseline"
	} else if flakyHasData && summary.FlakyTests.Delta != nil {
		for _, a := range summary.FlakyTests.ByApp {
			if a.Count > 0 && a.Delta == nil {
				flakyBaselineNote = " · comparable apps only"
				break
			}
		}
	}
	return KPIFlakyCard{
		HasData:      flakyHasData,
		HealthLabel:  flakyHealthLabel,
		HealthClass:  flakyHealthClass,
		Count:        summary.FlakyTests.Count,
		Delta:        formatSignedIntDelta(summary.FlakyTests.Delta),
		DeltaClass:   deltaIntLowerGoodClass(summary.FlakyTests.Delta),
		BaselineNote: flakyBaselineNote,
		RuleNote:     "Last 14d · mixed pass/fail across ≥2 commits",
		FlakyHref:    flakyHref,
	}
}

func buildDurationCard(summary kpi.SummaryResponse) KPIDurationCard {
	dur := summary.E2EDuration
	card := KPIDurationCard{
		ShowCard:      dur.SampleCount > 0 || summary.LaneCoverage.OrchestratedRuns > 0,
		HasData:       dur.SampleCount > 0 && dur.P50Ms != nil,
		P50:           formatDurationMs(dur.P50Ms),
		P50Delta:      formatDeltaDurationMs(dur.DeltaP50Ms),
		P50DeltaClass: deltaClassLowerGood(dur.DeltaP50Ms),
		P90:           formatDurationMs(dur.P90Ms),
		SampleCount:   dur.SampleCount,
		SampleText:    pluralize(dur.SampleCount, "orchestrated PR run", "orchestrated PR runs"),
	}
	if summary.Triage != nil && summary.Triage.PRRunCompletion != nil && summary.Triage.PRRunCompletion.TotalRuns > 0 {
		rc := summary.Triage.PRRunCompletion
		card.TimedOutRuns = rc.TimedOutRuns
		card.CompletedRuns = rc.CompletedRuns
		card.CompletionRate = formatPct(rc.CompletionRate)
	}
	return card
}

func buildOverviewPulse(
	isAllRepos bool,
	scopeLabel, window string,
	scorecard []KPIRepoScorecardRow,
	mainCard KPIMainPassCard,
	flakyCard KPIFlakyCard,
	activePatterns int,
) string {
	if isAllRepos {
		if len(scorecard) == 0 {
			return fmt.Sprintf("Last %s: No test runs in this window.", window)
		}
		parts := make([]string, 0, len(scorecard))
		for _, r := range scorecard {
			parts = append(parts, fmt.Sprintf("%s %s", r.DisplayName, r.MainRunPassText))
		}
		return fmt.Sprintf("Last %s main pass rate: %s · %s.",
			window, strings.Join(parts, " · "), pluralize(activePatterns, "active failure pattern", "active failure patterns"))
	}
	flakyText := pluralize(flakyCard.Count, "flaky test", "flaky tests")
	if window != kpi.Window14d {
		flakyText += " (14d)"
	}
	patternsText := pluralize(activePatterns, "active failure pattern", "active failure patterns")
	if !mainCard.HasData {
		return fmt.Sprintf("%s (%s): %s · %s.", scopeLabel, window, flakyText, patternsText)
	}
	mainRateText := mainCard.PrimaryRate
	if mainCard.HealthLabel == kpiLabelLowSample {
		mainRateText += " (low sample)"
	}
	rateLabel := "Main pass rate"
	if mainCard.LaneTotal == 0 {
		rateLabel = "First-try test pass rate"
	}
	return fmt.Sprintf("%s (%s): %s %s · %s · %s.",
		scopeLabel, window, rateLabel, mainRateText, flakyText, patternsText)
}

type repoAccum struct {
	repo                                string
	app                                 string
	firstPass, testsTotal               int
	lanesPassed, lanesTotal             int
	strictPassed, strictTotal           int
	orchRuns, uploadRuns                int
	settledRed, settledFalse, unsettled int
	wentGreen, failingElsewhere, other  int
	prOrch, prUpload                    int
	durSamples                          int
	weightedP50                         float64
	maxP90                              float64
	exactP50, exactP90                  *float64
	durLaneCount                        int
}

func buildRepoScorecard(opts kpi.FilterOptions, summary kpi.SummaryResponse, base KPIFilterState) []KPIRepoScorecardRow {
	byRepo := map[string]*repoAccum{}
	ensure := func(repo, app string) *repoAccum {
		a, ok := byRepo[repo]
		if !ok {
			a = &repoAccum{repo: repo, app: app}
			byRepo[repo] = a
		} else if a.app == "" && app != "" {
			a.app = app
		}
		return a
	}

	for _, r := range opts.Repos {
		if r != "" {
			ensure(r, "")
		}
	}
	for _, m := range summary.MainPassRate.ByLane {
		a := ensure(m.Repository, m.App)
		a.firstPass += m.FirstAttemptPassed
		a.testsTotal += m.TestsTotal
		a.lanesPassed += m.LanesPassed
		a.lanesTotal += m.LanesTotal
		a.strictPassed += m.StrictLanesPassed
		a.strictTotal += m.StrictLanesTotal
		a.orchRuns += m.OrchestratedRuns
		a.uploadRuns += m.UploadOnlyRuns
	}
	if summary.PRFalseRed != nil {
		for _, p := range summary.PRFalseRed.ByLane {
			a := ensure(p.Repository, p.App)
			a.settledRed += p.SettledRedLanes
			a.settledFalse += p.SettledFalseRedLanes
			a.unsettled += p.UnsettledRedLanes
			a.wentGreen += p.WentGreenOnRerun
			a.failingElsewhere += p.FailingElsewhere
			a.other += p.Other
			a.prOrch += p.OrchestratedRuns
			a.prUpload += p.UploadOnlyRuns
		}
	}
	durReposWithSamples := 0
	for _, d := range summary.E2EDuration.ByLane {
		a := ensure(d.Repository, d.App)
		a.prOrch += d.OrchestratedRuns
		a.prUpload += d.UploadOnlyRuns
		if d.SampleCount > 0 && d.P50Ms != nil {
			if a.durSamples == 0 {
				durReposWithSamples++
			}
			a.durSamples += d.SampleCount
			a.durLaneCount++
			a.weightedP50 += *d.P50Ms * float64(d.SampleCount)
			a.exactP50 = d.P50Ms
			if d.P90Ms != nil {
				a.exactP90 = d.P90Ms
				if *d.P90Ms > a.maxP90 {
					a.maxP90 = *d.P90Ms
				}
			}
		}
	}

	flakyByApp := map[string]kpi.AppFlakyCount{}
	for _, fa := range summary.FlakyTests.ByApp {
		flakyByApp[fa.App] = fa
	}

	repos := make([]string, 0, len(byRepo))
	for r := range byRepo {
		repos = append(repos, r)
	}
	sort.Strings(repos)

	out := make([]KPIRepoScorecardRow, 0, len(repos))
	for _, repo := range repos {
		a := byRepo[repo]
		if a.lanesTotal == 0 && a.testsTotal == 0 && a.settledRed == 0 && a.unsettled == 0 && a.durSamples == 0 && a.prOrch == 0 && a.prUpload == 0 {
			continue
		}
		out = append(out, formatRepoScorecardRow(a, durReposWithSamples, summary, flakyByApp, base))
	}
	return out
}

func formatRepoScorecardRow(
	a *repoAccum,
	durReposWithSamples int,
	summary kpi.SummaryResponse,
	flakyByApp map[string]kpi.AppFlakyCount,
	base KPIFilterState,
) KPIRepoScorecardRow {
	rState := KPIFilterState{Repo: a.repo, Window: base.Window, Limit: base.Limit, ActionPath: "/kpi"}
	prsHref := kpiHref("/kpi/prs", rState, 1, "", false)
	flakyHref := kpiFlakyHref(rState)
	isOrch := a.orchRuns+a.prOrch > 0
	mode := "Results upload"
	if isOrch {
		mode = "Orchestrated"
	}

	mainRunText, mainRunClass, mainTestSub := kpiNotAvailable, "kpi-badge kpi-badge-muted", ""
	if a.lanesTotal > 0 {
		pct := float64(a.lanesPassed) * 100.0 / float64(a.lanesTotal)
		mainRunText = fmt.Sprintf("%.1f%% (%d/%d)", pct, a.lanesPassed, a.lanesTotal)
		_, mainRunClass = healthBadgeHigherGood(&pct, 90, 75)
		if a.lanesTotal < 3 {
			mainRunClass = kpiBadgeNeutral
		}
	}
	if a.testsTotal > 0 {
		testPct := float64(a.firstPass) * 100.0 / float64(a.testsTotal)
		mainTestSub = fmt.Sprintf("%.1f%% tests (%d/%d)", testPct, a.firstPass, a.testsTotal)
	}

	zeroRetryText := kpiDash
	if a.strictTotal > 0 {
		strictPct := float64(a.strictPassed) * 100.0 / float64(a.strictTotal)
		zeroRetryText = fmt.Sprintf("%.0f%% (%d/%d)", strictPct, a.strictPassed, a.strictTotal)
	}

	prText, prSub := formatRepoPRFalseRedCell(a)

	flakyText := "0"
	if appName := resolveRepoApp(a.repo, a.app); appName != "" {
		if fa, ok := flakyByApp[appName]; ok {
			flakyText = strconv.Itoa(fa.Count)
			if fa.Delta != nil {
				flakyText += " (" + formatSignedIntDelta(fa.Delta) + ")"
			}
		}
	}

	durText, durSub := formatRepoDurationCell(a, durReposWithSamples, summary.E2EDuration)

	timeoutsText, timeoutsClass := kpiDash, "kpi-muted-text"
	if isOrch && summary.Triage != nil && summary.Triage.RunCompletion.TotalRuns > 0 {
		if summary.Triage.RunCompletion.TimedOutByRepo != nil {
			to := summary.Triage.RunCompletion.TimedOutByRepo[a.repo]
			timeoutsText = pluralize(to, "timeout", "timeouts")
			if to > 0 {
				timeoutsClass = "kpi-badge kpi-reason-elsewhere"
			} else {
				timeoutsClass = "kpi-badge kpi-state-quiet"
			}
		}
	}

	return KPIRepoScorecardRow{
		Repository:      a.repo,
		DisplayName:     friendlyRepoName(a.repo),
		Href:            kpiHref("/kpi", rState, 1, "", false),
		PRsHref:         prsHref,
		FlakyHref:       flakyHref,
		RunnersSummary:  mode,
		IsOrchestrated:  isOrch,
		MainRunPassText: mainRunText,
		MainRunClass:    mainRunClass,
		MainTestSub:     mainTestSub,
		ZeroRetryText:   zeroRetryText,
		PRFalseRedText:  prText,
		PRFalseRedSub:   prSub,
		FlakyText:       flakyText,
		PRDurationText:  durText,
		PRDurationSub:   durSub,
		TimeoutsText:    timeoutsText,
		TimeoutsClass:   timeoutsClass,
	}
}

func formatRepoPRFalseRedCell(a *repoAccum) (text, sub string) {
	if a.settledRed > 0 {
		pct := float64(a.settledFalse) * 100.0 / float64(a.settledRed)
		text = fmt.Sprintf("%.1f%% (%d/%d)", pct, a.settledFalse, a.settledRed)
		switch {
		case a.wentGreen > 0:
			sub = "passed rerun"
		case a.failingElsewhere > 0:
			sub = "failing elsewhere"
		default:
			sub = "none passed rerun"
		}
	} else {
		text = "0 >24h runs"
	}
	if a.unsettled > 0 {
		if sub != "" {
			sub += " · "
		}
		sub += fmt.Sprintf("%d <24h", a.unsettled)
	}
	return text, sub
}

func formatRepoDurationCell(a *repoAccum, durReposWithSamples int, globalDur kpi.E2EDurationSummary) (text, sub string) {
	if exact, ok := globalDur.ByRepo[a.repo]; ok && exact.SampleCount > 0 && exact.P50Ms != nil {
		text = formatDurationMs(exact.P50Ms)
		sub = fmt.Sprintf("p90: %s (%d)", formatDurationMs(exact.P90Ms), exact.SampleCount)
		return text, sub
	}
	if a.durSamples > 0 && durReposWithSamples == 1 && globalDur.P50Ms != nil {
		text = formatDurationMs(globalDur.P50Ms)
		sub = fmt.Sprintf("p90: %s (%d)", formatDurationMs(globalDur.P90Ms), a.durSamples)
		return text, sub
	}
	if a.durLaneCount == 1 && a.exactP50 != nil {
		text = formatDurationMs(a.exactP50)
		sub = fmt.Sprintf("p90: %s (%d)", formatDurationMs(a.exactP90), a.durSamples)
		return text, sub
	}
	return kpiDash, ""
}

func resolveRepoApp(repo, app string) string {
	if app != "" {
		return app
	}
	switch repo {
	case repoMattermostWeb:
		return "mattermost"
	case repoMattermostMobile:
		return "mobile"
	case repoMattermostDesktop:
		return "desktop"
	default:
		return ""
	}
}

func buildLaneBreakdown(summary kpi.SummaryResponse, state KPIFilterState) []KPILaneBreakdownRow {
	type laneKey struct{ repo, lane string }
	type laneAcc struct {
		repo, lane string
		hasMain    bool
		hasPR      bool
		runsCount  int
		mainRow    *kpi.MainLaneRow
		durRow     *kpi.DurationLaneRow
		prRow      *kpi.PRFalseRedLaneRow
	}
	byKey := map[laneKey]*laneAcc{}
	getAcc := func(repo, lane string) *laneAcc {
		k := laneKey{repo: repo, lane: lane}
		a, ok := byKey[k]
		if !ok {
			a = &laneAcc{repo: repo, lane: lane}
			byKey[k] = a
		}
		return a
	}

	for i := range summary.MainPassRate.ByLane {
		m := &summary.MainPassRate.ByLane[i]
		a := getAcc(m.Repository, m.Lane)
		a.hasMain = true
		a.mainRow = m
		a.runsCount += m.LanesTotal
	}
	for i := range summary.E2EDuration.ByLane {
		d := &summary.E2EDuration.ByLane[i]
		a := getAcc(d.Repository, d.Lane)
		a.hasPR = true
		a.durRow = d
		a.runsCount += d.OrchestratedRuns + d.UploadOnlyRuns
	}
	if summary.PRFalseRed != nil {
		for i := range summary.PRFalseRed.ByLane {
			p := &summary.PRFalseRed.ByLane[i]
			a := getAcc(p.Repository, p.Lane)
			a.hasPR = true
			a.prRow = p
		}
	}

	keys := make([]laneKey, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].lane != keys[j].lane {
			return keys[i].lane < keys[j].lane
		}
		return keys[i].repo < keys[j].repo
	})

	out := make([]KPILaneBreakdownRow, 0, len(keys))
	for _, k := range keys {
		a := byKey[k]
		stage := "main"
		if a.hasMain && a.hasPR {
			stage = "main + pr"
		} else if a.hasPR {
			stage = "pr"
		}
		runPassText, runPassClass, testPassText, zeroRetryText := kpiDash, "", kpiDash, kpiDash
		if a.mainRow != nil && a.mainRow.LanesTotal > 0 {
			pct := float64(a.mainRow.LanesPassed) * 100.0 / float64(a.mainRow.LanesTotal)
			runPassText = fmt.Sprintf("%.1f%% (%d/%d)", pct, a.mainRow.LanesPassed, a.mainRow.LanesTotal)
			_, runPassClass = healthBadgeHigherGood(&pct, 90, 75)
			if a.mainRow.LanesTotal < 3 {
				runPassClass = kpiBadgeNeutral
			}
			if a.mainRow.TestsTotal > 0 {
				testPassText = fmt.Sprintf("%s (%d/%d)", formatPct(a.mainRow.TestPassRate), a.mainRow.FirstAttemptPassed, a.mainRow.TestsTotal)
			}
			if a.mainRow.StrictLanesTotal > 0 {
				zeroRetryText = fmt.Sprintf("%s (%d/%d)", formatPct(a.mainRow.StrictPassRate), a.mainRow.StrictLanesPassed, a.mainRow.StrictLanesTotal)
			}
		}
		prDurText := kpiDash
		if a.durRow != nil && a.durRow.SampleCount > 0 && a.durRow.P50Ms != nil {
			prDurText = fmt.Sprintf("%s (p90: %s · %d)", formatDurationMs(a.durRow.P50Ms), formatDurationMs(a.durRow.P90Ms), a.durRow.SampleCount)
		}
		prRedText := kpiDash
		prsHref := ""
		lState := state
		lState.Repo = a.repo
		lState.Lane = a.lane
		if a.prRow != nil && (a.prRow.SettledRedLanes > 0 || a.prRow.UnsettledRedLanes > 0) {
			prsHref = kpiHref("/kpi/prs", lState, 1, "", false)
			if a.prRow.SettledRedLanes > 0 {
				prRedText = fmt.Sprintf("%d/%d >24h red", a.prRow.SettledFalseRedLanes, a.prRow.SettledRedLanes)
			} else {
				prRedText = fmt.Sprintf("%d <24h", a.prRow.UnsettledRedLanes)
			}
		}

		out = append(out, KPILaneBreakdownRow{
			Lane:           a.lane,
			Href:           kpiHref("/kpi", lState, 1, "", false),
			PRsHref:        prsHref,
			Stage:          stage,
			RunsCount:      a.runsCount,
			RunPassText:    runPassText,
			RunPassClass:   runPassClass,
			TestPassText:   testPassText,
			ZeroRetryText:  zeroRetryText,
			PRDurationText: prDurText,
			PRFalseRedText: prRedText,
		})
	}
	return out
}

func buildFailureTableRows(rows []kpi.RecurringFailureRow, state KPIFilterState, now time.Time) []KPIRecurringFailureRow {
	out := make([]KPIRecurringFailureRow, 0, len(rows))
	for _, r := range rows {
		stateLabel, stateClass := mapFailureStateBadge(r.State, r.QuietDays)
		lastISO, lastRel := formatKPITimestamp(r.LastSeenAt, now)
		topFrame := ""
		if r.TopFrame != nil {
			topFrame = *r.TopFrame
		}
		verdictLabel := ""
		if r.LatestVerdictLabel != nil {
			verdictLabel = humanizeVerdictLabel(*r.LatestVerdictLabel)
		}
		reposSummary := ""
		if len(r.Repositories) == 1 {
			reposSummary = friendlyRepoName(r.Repositories[0])
		} else if len(r.Repositories) > 1 {
			reposSummary = fmt.Sprintf("%s (+%d)", friendlyRepoName(r.Repositories[0]), len(r.Repositories)-1)
		}
		title := shortSignatureLabel(r.ErrorClass, r.NormalizedMessage)
		normMsg := r.NormalizedMessage
		// Avoid showing "Error" title right above "Error: exact same sentence".
		if r.ErrorClass != nil && strings.HasPrefix(strings.TrimSpace(normMsg), strings.TrimSpace(*r.ErrorClass)+":") {
			title = normMsg
			normMsg = ""
		} else if strings.EqualFold(strings.TrimSpace(title), strings.TrimSpace(normMsg)) {
			normMsg = ""
		}

		deltaText, deltaClass := formatFailureDelta14d(r.DeltaRatePer1k, r.Occurrences14d, r.AffectedRuns14d, r.PriorOccurrences14d, r.PriorAffectedRuns14d)
		out = append(out, KPIRecurringFailureRow{
			SignatureID:        r.SignatureID,
			Href:               kpiHref("/kpi/failures/"+url.PathEscape(r.SignatureID), state, state.Page, state.Sort, true),
			Title:              title,
			NormalizedMessage:  normMsg,
			TopFrame:           topFrame,
			StateLabel:         stateLabel,
			StateClass:         stateClass,
			OccurrenceCount:    r.OccurrenceCount,
			GroupCount:         r.GroupCount,
			AffectedTestCount:  r.AffectedTestCount,
			MetaSummary:        pluralize(r.AffectedTestCount, "test", "tests") + " · " + pluralize(r.GroupCount, "CI run", "CI runs"),
			DeltaRate14d:       deltaText,
			DeltaClass:         deltaClass,
			LastSeenISO:        lastISO,
			LastSeenRel:        lastRel,
			ReposSummary:       reposSummary,
			LatestVerdictLabel: verdictLabel,
		})
	}
	return out
}

func buildPRFalseRedCard(pr *kpi.PRFalseRedSummary, prsHref string) KPIPRFalseRedCard {
	card := KPIPRFalseRedCard{
		ShowCard:     true,
		HeadlineRate: kpiNotAvailable,
		DeltaClass:   kpiDeltaNeutral,
		SettledNote:  "Lower bound · runs >24h old; excludes failures fixed on a new commit.",
		PRsHref:      prsHref,
	}
	if pr == nil {
		return card
	}
	settledHours := pr.SettledAfterHours
	if settledHours <= 0 {
		settledHours = 24
	}
	card.SettledFalseRedLanes = pr.SettledFalseRedLanes
	card.SettledRedLanes = pr.SettledRedLanes
	card.UnsettledRedLanes = pr.UnsettledRedLanes
	card.Delta, card.DeltaClass = formatPRFalseRedDelta(pr.DeltaPP, pr.SettledRedLanes, pr.PriorSettledRedLanes)

	switch {
	case pr.FalseRedRate != nil:
		card.HasData = true
		card.HeadlineRate = fmt.Sprintf("%.1f%%", *pr.FalseRedRate)
		if pr.ReasonMix.Total > 0 && pr.ReasonMix.Other == pr.ReasonMix.Total {
			card.HealthLabel = "No reruns green"
			card.HealthClass = kpiBadgeNeutral
		} else {
			card.HealthLabel, card.HealthClass = healthBadgeLowerGood(pr.FalseRedRate, 5, 15)
		}
		card.SettledNote = fmt.Sprintf("Lower bound · runs >%dh old; excludes failures fixed on a new commit.", settledHours)
	case pr.UnsettledRedLanes > 0:
		card.SettledNote = fmt.Sprintf("%d recent red runs (<%dh old); excludes failures fixed on a new commit.", pr.UnsettledRedLanes, settledHours)
	default:
		card.SettledNote = fmt.Sprintf("No red PR runs >%dh old in window.", settledHours)
	}
	return card
}

func buildWeeklyChartBars(series []kpi.WeeklyPoint, minActiveWeeks int) (bars []KPIChartBar, chartWidth int) {
	if minActiveWeeks <= 0 {
		minActiveWeeks = 1
	}
	activeWeeks := 0
	for _, pt := range series {
		if pt.MainTestPassRate != nil || pt.MainLanePassRate != nil || pt.MainTestsTotal > 0 || pt.MainLanesTotal > 0 {
			activeWeeks++
		}
	}
	if activeWeeks < minActiveWeeks {
		return nil, 0
	}
	const (
		barW   = 28
		gap    = 12
		padX   = 36
		padR   = 12
		maxH   = 76
		baseY  = 86
		minBar = 4
	)
	bars = make([]KPIChartBar, 0, len(series))
	for i, pt := range series {
		h := minBar
		colorClass := "kpi-bar-empty"
		valText := kpiNotAvailable
		pctPtrVal := pt.MainLanePassRate
		if pctPtrVal == nil {
			pctPtrVal = pt.MainTestPassRate
		}
		if pctPtrVal != nil {
			pct := *pctPtrVal
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			h = int(pct/100.0*float64(maxH) + 0.5)
			if h < minBar {
				h = minBar
			}
			valText = fmt.Sprintf("%.1f%%", *pctPtrVal)
			switch {
			case pct >= 90:
				colorClass = "kpi-bar-good"
			case pct >= 75:
				colorClass = "kpi-bar-warn"
			default:
				colorClass = "kpi-bar-bad"
			}
		}
		x := padX + i*(barW+gap)
		y := baseY - h
		label := pt.WeekStart
		if len(label) >= 10 {
			label = label[5:10]
		}
		bars = append(bars, KPIChartBar{
			Label:      label,
			ValueText:  valText,
			Tooltip:    fmt.Sprintf("Week of %s: Main pass %s (%s tests)", pt.WeekStart, valText, formatPct(pt.MainTestPassRate)),
			X:          x,
			Y:          y,
			Width:      barW,
			Height:     h,
			ColorClass: colorClass,
		})
	}
	chartWidth = padX + padR + len(series)*barW + (len(series)-1)*gap
	if chartWidth < 240 {
		chartWidth = 240
	}
	return bars, chartWidth
}
