package htmlpage

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const kpiDefaultTriageLimit = 20

var kpiPRSortOptions = []KPIFilterOption{
	{Value: kpi.SortCreatedDesc, Label: "Newest first"},
	{Value: kpi.SortAgeDesc, Label: "Oldest first"},
	{Value: kpi.SortPRDesc, Label: "PR # high to low"},
	{Value: kpi.SortLaneAsc, Label: "Lane A–Z"},
	{Value: kpi.SortReasonAsc, Label: "Cause"},
}

// KPIReasonMixSegment represents one attribution category in the reason mix bar.
type KPIReasonMixSegment struct {
	Key        string
	Label      string
	Tooltip    string
	Count      int
	SharePct   string
	WidthPct   int
	ColorClass string
}

// KPIRedPRRow represents one red PR E2E lane in the "Red PR runs" queue.
// Author names are intentionally omitted; red statuses use "E2E red" (never "blocked").
type KPIRedPRRow struct {
	ReportGroupID   string
	PRNumber        int
	Repository      string
	RepoShort       string
	RepoHref        string
	Lane            string
	LaneHref        string
	Platform        string
	ShortSHA        string
	GitHubPRURL     string
	GitHubCommitURL string
	StatusLabel     string
	StatusClass     string
	CauseLabel      string
	CauseClass      string
	AgeText         string
	CreatedISO      string
	FailedSummary   string
	RunURL          string
}

// KPITriageReasonChip shows one rule/source reason and count for unblocked or blocked verdicts.
type KPITriageReasonChip struct {
	Label string
	Count int
}

// KPITriageVerdictView holds one PR AI-triage verdict row rendered on /kpi/prs#ai-triage.
type KPITriageVerdictView struct {
	OutcomeLabel       string
	OutcomeClass       string
	RawLabel           string
	ShowRawLabel       bool
	Reason             string
	DecidedBy          string
	ConfidenceText     string
	Model              string
	Reused             bool
	PRNumber           int
	Repository         string
	RepoShort          string
	Lane               string
	LaneHref           string
	ShortSHA           string
	GitHubPRURL        string
	GitHubCommitURL    string
	RunURL             string
	TestTitle          string
	ErrorText          string
	SignatureHref      string
	Summary            string
	TriageURL          string
	SummaryHref        string
	HasWorkflowSummary bool
	CreatedISO         string
	CreatedRel         string
}

// KPITriagePRSection holds the AI-triage PR summary (unblocked vs blocked) and verdict rows.
type KPITriagePRSection struct {
	HasAny                bool
	HeaderSubtitle        string
	UnblockedRunsText     string
	BlockedRunsText       string
	UnblockedPRCount      int
	UnblockedVerdictCount int
	BlockedPRCount        int
	BlockedVerdictCount   int
	OtherVerdictCount     int
	TotalTriagedPRCount   int
	TotalVerdicts         int
	ReusedCount           int
	UnblockReasons        []KPITriageReasonChip
	BlockReasons          []KPITriageReasonChip
	FilterMode            string // "" | "unblocked" | "blocked"
	AllHref               string
	UnblockedHref         string
	BlockedHref           string
	Verdicts              []KPITriageVerdictView
	Page                  int
	Total                 int
	TotalPages            int
	RowStart              int
	ShowEnd               int
	ShowPagination        bool
	HasPrev               bool
	HasNext               bool
	PrevHref              string
	NextHref              string
}

// KPIPRsPage is the V2 view model for GET /kpi/prs.
type KPIPRsPage struct {
	Title                string
	Site                 SiteInfo
	Filters              KPIFilterBar
	OverviewHref         string
	PRsHref              string
	FlakyHref            string
	ShowRepoBadge        bool
	HasRateData          bool
	HealthLabel          string
	HealthClass          string
	HeadlineRate         string
	Delta                string
	DeltaClass           string
	SettledFalseRedLanes int
	SettledRedLanes      int
	UnsettledRedLanes    int
	SettledNote          string
	ReasonMixTotal       int
	ReasonMixTotalText   string
	ReasonMix            []KPIReasonMixSegment
	Triage               KPITriagePRSection
	HasLanes             bool
	Lanes                []KPIRedPRRow
	Total                int
	TotalLanesText       string
	Page                 int
	TotalPages           int
	RowStart             int
	ShowEnd              int
	ShowPagination       bool
	HasPrev              bool
	HasNext              bool
	PrevHref             string
	NextHref             string
}

const (
	kpiTriageUnblocked = "unblocked"
	kpiTriageBlocked   = "blocked"
)

func parseKPITriageFilter(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case kpiTriageUnblocked, verdictLabelCleared:
		return kpiTriageUnblocked
	case kpiTriageBlocked, verdictLabelKeptRed:
		return kpiTriageBlocked
	default:
		return ""
	}
}

// BuildKPIPRsPage maps kpi.PRRedResponse into KPIPRsPage.
func BuildKPIPRsPage(
	site SiteInfo,
	opts kpi.FilterOptions,
	data kpi.PRRedResponse,
	now time.Time,
) KPIPRsPage {
	return BuildKPIPRsPageWithTriage(site, opts, data, kpi.PRTriageVerdictsResponse{}, "", now)
}

// BuildKPIPRsPageWithTriage maps kpi.PRRedResponse and AI-triage verdicts into KPIPRsPage.
func BuildKPIPRsPageWithTriage(
	site SiteInfo,
	opts kpi.FilterOptions,
	data kpi.PRRedResponse,
	triageData kpi.PRTriageVerdictsResponse,
	triageFilter string,
	now time.Time,
) KPIPRsPage {
	filterBar := buildKPIFilterBar(data.Filters, opts, "/kpi/prs", kpi.SortCreatedDesc, kpiPRSortOptions)
	overviewHref := kpiHref("/kpi", filterBar.State, 1, "", false)
	prsHref := kpiHref("/kpi/prs", filterBar.State, 1, "", false)
	flakyHref := kpiFlakyHref(filterBar.State)

	settledHours := data.SettledAfterHours
	if settledHours <= 0 {
		settledHours = 24
	}
	headlineRate := kpiNotAvailable
	hasRateData := false
	var healthLabel, healthClass string
	reasonTotal := data.ReasonMix.Total
	if reasonTotal == 0 {
		reasonTotal = data.ReasonMix.WentGreenOnRerun + data.ReasonMix.FailingElsewhere + data.ReasonMix.Other
	}
	if data.FalseRedRate != nil {
		headlineRate = fmt.Sprintf("%.1f%%", *data.FalseRedRate)
		hasRateData = true
		healthLabel, healthClass = healthBadgeLowerGood(data.FalseRedRate, 5, 15)
	}

	deltaText, deltaClass := formatPRFalseRedDelta(data.DeltaPP, data.SettledRedLanes, data.PriorSettledRedLanes)
	settledNote := fmt.Sprintf("Excludes runs <%dh old and failures resolved on a new commit.", settledHours)

	reasonSegments := []KPIReasonMixSegment{
		buildReasonSegment(kpi.ReasonWentGreenOnRerun, "Flaky rerun", "Same PR & commit later passed on CI rerun without new commits", data.ReasonMix.WentGreenOnRerun, reasonTotal, "kpi-mix-rerun"),
		buildReasonSegment(kpi.ReasonFailingElsewhere, "Shared / main issue", "Every failing error signature on this run also failed on main or ≥3 other PRs within ±24h", data.ReasonMix.FailingElsewhere, reasonTotal, "kpi-mix-elsewhere"),
		buildReasonSegment(kpi.ReasonOther, "PR-specific", "Failure only seen on this PR (not shared by main or ≥3 other PRs within ±24h)", data.ReasonMix.Other, reasonTotal, "kpi-mix-other"),
	}

	rows := make([]KPIRedPRRow, 0, len(data.Lanes))
	for _, lane := range data.Lanes {
		statusLabel := "E2E red"
		statusClass := "kpi-badge kpi-status-e2e-red"
		var causeLabel, causeClass string
		if !lane.StillRed && lane.WentGreenOnRerun {
			statusLabel = "Flaky rerun"
			statusClass = "kpi-badge kpi-reason-rerun"
		} else {
			if !lane.StillRed {
				statusLabel = kpiStatusNewerCommitGreen
				statusClass = kpiBadgeGood
			}
			causeLabel, causeClass = resolvePRCause(lane)
		}

		createdISO, _ := formatKPITimestamp(lane.CreatedAt, now)
		platform := ""
		if lane.Platform != nil {
			platform = *lane.Platform
		}
		runHref := safeRunHref(lane.RunURL)
		rows = append(rows, KPIRedPRRow{
			ReportGroupID:   lane.ReportGroupID,
			PRNumber:        lane.GHPRNumber,
			Repository:      lane.Repository,
			RepoShort:       friendlyRepoName(lane.Repository),
			RepoHref:        kpiScopeHref(filterBar.State, lane.Repository, ""),
			Lane:            lane.Lane,
			LaneHref:        kpiScopeHref(filterBar.State, lane.Repository, lane.Lane),
			Platform:        platform,
			ShortSHA:        shortSHA(lane.CommitSHA),
			GitHubPRURL:     githubPRURL(lane.Repository, lane.GHPRNumber),
			GitHubCommitURL: githubCommitURL(lane.Repository, lane.CommitSHA),
			StatusLabel:     statusLabel,
			StatusClass:     statusClass,
			CauseLabel:      causeLabel,
			CauseClass:      causeClass,
			AgeText:         formatSecondsDuration(lane.AgeSeconds),
			CreatedISO:      createdISO,
			FailedSummary:   pluralize(lane.TestsFailed, "test", "tests") + " · " + pluralize(lane.FailedSignatureCount, "error", "errors"),
			RunURL:          runHref,
		})
	}

	pag := buildKPIPagination(filterBar.State, data.Pagination.Page, data.Pagination.Limit, data.Pagination.Total, data.Pagination.TotalPages)
	triageSection := buildKPITriagePRSection(filterBar.State, triageData, triageFilter, now)
	if pag.HasPrev {
		pag.PrevHref = withTriageQueryParams(pag.PrevHref, triageFilter, triageSection.Page)
	}
	if pag.HasNext {
		pag.NextHref = withTriageQueryParams(pag.NextHref, triageFilter, triageSection.Page)
	}
	totalLanesText := pluralize(data.Pagination.Total, "red PR run", "red PR runs")
	if data.Pagination.Total > 0 {
		totalLanesText = fmt.Sprintf("%s total · %d still red", totalLanesText, data.StillRedLanes)
	}

	return KPIPRsPage{
		Title:                "PR E2E · KPIs · Test System IO",
		Site:                 site,
		Filters:              filterBar,
		OverviewHref:         overviewHref,
		PRsHref:              prsHref,
		FlakyHref:            flakyHref,
		ShowRepoBadge:        !filterBar.IsSingleRepo,
		HasRateData:          hasRateData,
		HealthLabel:          healthLabel,
		HealthClass:          healthClass,
		HeadlineRate:         headlineRate,
		Delta:                deltaText,
		DeltaClass:           deltaClass,
		SettledFalseRedLanes: data.SettledFalseRedLanes,
		SettledRedLanes:      data.SettledRedLanes,
		UnsettledRedLanes:    data.UnsettledRedLanes,
		SettledNote:          settledNote,
		ReasonMixTotal:       reasonTotal,
		ReasonMixTotalText:   pluralize(reasonTotal, "red run", "red runs"),
		ReasonMix:            reasonSegments,
		Triage:               triageSection,
		HasLanes:             len(rows) > 0,
		Lanes:                rows,
		Total:                data.Pagination.Total,
		TotalLanesText:       totalLanesText,
		Page:                 pag.Page,
		TotalPages:           pag.TotalPages,
		RowStart:             pag.RowStart,
		ShowEnd:              pag.ShowEnd,
		ShowPagination:       pag.ShowPagination,
		HasPrev:              pag.HasPrev,
		HasNext:              pag.HasNext,
		PrevHref:             pag.PrevHref,
		NextHref:             pag.NextHref,
	}
}

func resolvePRCause(lane kpi.RedPRLaneRow) (label, cssClass string) {
	if lane.WentGreenOnRerun {
		return "Flaky rerun", "kpi-badge kpi-reason-rerun"
	}
	if lane.FailingOnMain && lane.Reason != kpi.ReasonFailingElsewhere {
		if lane.OtherPRsCount > 0 {
			return "Some errors on main + " + pluralize(lane.OtherPRsCount, "other PR", "other PRs"), kpiBadgeReasonOther
		}
		return "Some errors on main", kpiBadgeReasonOther
	}
	if lane.FailingOnMain && lane.OtherPRsCount > 0 {
		return "Failing on main + " + pluralize(lane.OtherPRsCount, "other PR", "other PRs"), kpiBadgeWarn
	}
	if lane.FailingOnMain {
		return "Failing on main", kpiBadgeWarn
	}
	if lane.Reason == kpi.ReasonFailingElsewhere || lane.OtherPRsCount >= 3 {
		return "Failing on " + pluralize(lane.OtherPRsCount, "other PR", "other PRs"), kpiBadgeWarn
	}
	if !lane.Settled {
		if lane.OtherPRsCount > 0 {
			return "Pending · seen on " + pluralize(lane.OtherPRsCount, "other PR", "other PRs"), kpiBadgeNeutral
		}
		return "Pending", kpiBadgeNeutral
	}
	if lane.OtherPRsCount > 0 {
		return "Seen on " + pluralize(lane.OtherPRsCount, "other PR", "other PRs"), kpiBadgeReasonOther
	}
	return "PR-specific", kpiBadgeReasonOther
}

func withTriageQueryParams(rawURL, triageFilter string, triagePage int) string {
	if triageFilter != "" {
		rawURL = appendQueryParam(rawURL, "triage", triageFilter)
	}
	if triagePage > 1 {
		rawURL = appendQueryParam(rawURL, "triage_page", strconv.Itoa(triagePage))
	}
	return rawURL
}

func buildKPITriagePRSection(
	state KPIFilterState,
	data kpi.PRTriageVerdictsResponse,
	triageFilter string,
	now time.Time,
) KPITriagePRSection {
	mapReasons := func(in []kpi.TriageReasonCount) []KPITriageReasonChip {
		if len(in) == 0 {
			return nil
		}
		out := make([]KPITriageReasonChip, 0, len(in))
		for _, r := range in {
			out = append(out, KPITriageReasonChip{Label: r.Reason, Count: r.Count})
		}
		return out
	}

	views := buildKPITriageVerdictViews(state, data.Verdicts, now)
	headerSub := "No AI-triage verdicts recorded for PR runs in this window"
	if data.TotalVerdicts > 0 {
		headerSub = pluralize(data.TotalTriagedPRCount, "PR", "PRs") + " triaged · " + pluralize(data.TotalVerdicts, "verdict", "verdicts")
		if data.ReusedCount > 0 {
			headerSub += fmt.Sprintf(" · %d reused", data.ReusedCount)
		}
	}

	page := data.Pagination.Page
	if page < 1 {
		page = 1
	}
	limit := data.Pagination.Limit
	if limit <= 0 {
		limit = kpiDefaultTriageLimit
	}
	total := data.Pagination.Total
	if total == 0 && len(data.Verdicts) > 0 {
		switch triageFilter {
		case kpiTriageUnblocked:
			total = data.UnblockedVerdictCount
		case kpiTriageBlocked:
			total = data.BlockedVerdictCount
		default:
			total = data.TotalVerdicts
		}
		if total == 0 {
			total = len(data.Verdicts)
		}
	}
	totalPages, rowStart, showEnd := paginateRange(page, limit, total)
	if data.Pagination.TotalPages > 0 {
		totalPages = data.Pagination.TotalPages
	}
	triageBaseHref := kpiHref("/kpi/prs", state, state.Page, state.Sort, true)
	triageHref := func(targetPage int) string {
		return withTriageQueryParams(triageBaseHref, triageFilter, targetPage)
	}
	hasPrev := total > 0 && page > 1
	hasNext := total > 0 && page < totalPages
	prevHref := ""
	if hasPrev {
		prevTarget := page - 1
		if prevTarget > totalPages && totalPages > 0 {
			prevTarget = totalPages
		}
		prevHref = triageHref(prevTarget)
	}
	nextHref := ""
	if hasNext {
		nextHref = triageHref(page + 1)
	}

	return KPITriagePRSection{
		HasAny:                data.TotalVerdicts > 0,
		HeaderSubtitle:        headerSub,
		UnblockedRunsText:     pluralize(data.UnblockedVerdictCount, "run", "runs"),
		BlockedRunsText:       pluralize(data.BlockedVerdictCount, "run", "runs"),
		UnblockedPRCount:      data.UnblockedPRCount,
		UnblockedVerdictCount: data.UnblockedVerdictCount,
		BlockedPRCount:        data.BlockedPRCount,
		BlockedVerdictCount:   data.BlockedVerdictCount,
		OtherVerdictCount:     data.OtherVerdictCount,
		TotalTriagedPRCount:   data.TotalTriagedPRCount,
		TotalVerdicts:         data.TotalVerdicts,
		ReusedCount:           data.ReusedCount,
		UnblockReasons:        mapReasons(data.UnblockReasons),
		BlockReasons:          mapReasons(data.BlockReasons),
		FilterMode:            triageFilter,
		AllHref:               triageBaseHref,
		UnblockedHref:         appendQueryParam(triageBaseHref, "triage", kpiTriageUnblocked),
		BlockedHref:           appendQueryParam(triageBaseHref, "triage", kpiTriageBlocked),
		Verdicts:              views,
		Page:                  page,
		Total:                 total,
		TotalPages:            totalPages,
		RowStart:              rowStart,
		ShowEnd:               showEnd,
		ShowPagination:        total > 0,
		HasPrev:               hasPrev,
		HasNext:               hasNext,
		PrevHref:              prevHref,
		NextHref:              nextHref,
	}
}

func humanizeDecidedBy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ai":
		return "AI"
	case "rules+ai":
		return "Rules + AI"
	case "rules":
		return "Rules"
	default:
		return raw
	}
}

func buildKPITriageVerdictViews(
	state KPIFilterState,
	verdicts []kpi.PRTriageVerdictRow,
	now time.Time,
) []KPITriageVerdictView {
	views := make([]KPITriageVerdictView, 0, len(verdicts))
	for _, v := range verdicts {
		outcomeLabel, outcomeClass := humanizeVerdictLabel(v.Label), "kpi-badge kpi-verdict-badge"
		switch v.Outcome {
		case kpiTriageUnblocked:
			outcomeLabel = "Unblocked"
			outcomeClass = kpiBadgeGood
		case kpiTriageBlocked:
			outcomeLabel = "Blocked"
			outcomeClass = kpiBadgeBad
		}
		reason := strings.TrimSpace(v.Rule)
		confText := ""
		if v.Confidence != nil {
			confText = fmt.Sprintf("%.0f%%", *v.Confidence*100)
		}
		var errClassPtr *string
		if v.ErrorClass != "" {
			ec := v.ErrorClass
			errClassPtr = &ec
		}
		errText := strings.TrimSpace(v.ErrorMessage)
		if errText != "" {
			_, _, errText = classifyAndSummarizeFailure(errClassPtr, errText)
		} else if errClassPtr != nil {
			errText = *errClassPtr
		}
		sigHref := ""
		if v.SignatureID != "" {
			sigHref = kpiHref("/kpi/failures/"+url.PathEscape(v.SignatureID), state, 1, "", false)
		}
		triageURL := v.TriageURL
		createdISO, createdRel := formatKPITimestamp(v.CreatedAt, now)
		views = append(views, KPITriageVerdictView{
			OutcomeLabel:       outcomeLabel,
			OutcomeClass:       outcomeClass,
			RawLabel:           v.Label,
			ShowRawLabel:       v.Label != verdictLabelCleared && v.Label != verdictLabelKeptRed,
			Reason:             reason,
			DecidedBy:          humanizeDecidedBy(v.DecidedBy),
			ConfidenceText:     confText,
			Model:              v.Model,
			Reused:             v.Reused,
			PRNumber:           v.PRNumber,
			Repository:         v.Repository,
			RepoShort:          friendlyRepoName(v.Repository),
			Lane:               v.Lane,
			LaneHref:           kpiScopeHref(state, v.Repository, v.Lane),
			ShortSHA:           shortSHA(v.CommitSHA),
			GitHubPRURL:        githubPRURL(v.Repository, v.PRNumber),
			GitHubCommitURL:    githubCommitURL(v.Repository, v.CommitSHA),
			RunURL:             safeRunHref(v.RunURL),
			TestTitle:          v.TestTitle,
			ErrorText:          errText,
			SignatureHref:      sigHref,
			Summary:            v.Summary,
			TriageURL:          safeExternalURL(&triageURL),
			SummaryHref:        kpiTriageDetailHref(v.ReportGroupID),
			HasWorkflowSummary: v.HasWorkflowSummary,
			CreatedISO:         createdISO,
			CreatedRel:         createdRel,
		})
	}
	return views
}

func buildReasonSegment(key, label, tooltip string, count, total int, colorClass string) KPIReasonMixSegment {
	share := 0.0
	width := 0
	if total > 0 {
		share = float64(count) * 100.0 / float64(total)
		width = int(share + 0.5)
		if count > 0 && width < 2 {
			width = 2
		}
	}
	return KPIReasonMixSegment{
		Key:        key,
		Label:      label,
		Tooltip:    tooltip,
		Count:      count,
		SharePct:   fmt.Sprintf("%.1f%%", share),
		WidthPct:   width,
		ColorClass: colorClass,
	}
}
