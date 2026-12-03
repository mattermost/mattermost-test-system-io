package htmlpage

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/reports"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// HomePage is the home page view model.
type HomePage struct {
	Site                 SiteInfo
	LiveRuns             []HomeRunRow
	StaticRuns           []HomeRunRow
	Repositories         []reports.RepositoryOption
	SelectedRepository   string
	BranchFilterOptions  []reports.BranchFilterOption
	SelectedBranchFilter string
	SelectedEvent        string
	SelectedStatus       string
	SelectedCause        string
	SelectedLane         string
	SelectedWindow       string
	SelectedSettled      bool
	HasActiveFilters     bool
	Notices              []string
	Total                int
	Limit                int
	Offset               int
	Page                 int
	TotalPages           int
	RowStart             int
	ShowEnd              int
	Title                string
}

// BuildHomePage builds the home page view model using legacy rules.
func BuildHomePage(ctx context.Context, pool *pgxpool.Pool, site SiteInfo, limit, offset int, repository, branchFilter string) (HomePage, error) {
	return BuildHomePageWithRule(ctx, pool, site, limit, offset, repository, branchFilter, teststatus.RuleLegacy)
}

// BuildHomePageWithRule builds the home page view model using rule.
func BuildHomePageWithRule(ctx context.Context, pool *pgxpool.Pool, site SiteInfo, limit, offset int, repository, branchFilter string, rule teststatus.Rule) (HomePage, error) {
	return BuildHomePageWithRuleFiltered(ctx, pool, site, limit, offset, repository, branchFilter, reports.RunFilterParams{}, rule)
}

// BuildHomePageWithRuleFiltered builds the home page view model using rule and run filters.
func BuildHomePageWithRuleFiltered(ctx context.Context, pool *pgxpool.Pool, site SiteInfo, limit, offset int, repository, branchFilter string, runFilters reports.RunFilterParams, rule teststatus.Rule) (HomePage, error) {
	if limit <= 0 {
		limit = 50
	}
	repositories, err := reports.LoadReportRepositories(ctx, pool)
	if err != nil {
		return HomePage{}, err
	}
	branchOptions, err := reports.LoadBranchFilterOptions(ctx, pool, repository)
	if err != nil {
		return HomePage{}, err
	}
	branchFilter = reports.ResolveBranchFilter(branchFilter, branchOptions)
	data, err := reports.LoadHomePageDataWithRuleFiltered(ctx, pool, limit, offset, repository, branchFilter, runFilters, rule)
	if err != nil {
		return HomePage{}, err
	}

	liveRuns := make([]HomeRunRow, 0, len(data.Live))
	for i, r := range data.Live {
		row := mapLiveRun(r, rule)
		row.RowNum = i + 1
		liveRuns = append(liveRuns, row)
	}

	staticRuns := make([]HomeRunRow, 0, len(data.Static))
	for i, r := range data.Static {
		row := mapStaticRun(r, rule)
		row.RowNum = data.Offset + i + 1
		staticRuns = append(staticRuns, row)
	}

	currentPage := 1
	if data.Limit > 0 {
		currentPage = data.Offset/data.Limit + 1
	}
	totalPages, capped := computeTotalPages(data.Total, data.Limit)
	var notices []string
	if capped {
		notices = append(notices, fmt.Sprintf("Pagination is capped at %d pages; refine filters to browse older runs.", maxHTMLPage))
	}
	showEnd := data.Offset + len(staticRuns)
	rowStart := data.Offset + 1
	if len(staticRuns) == 0 {
		rowStart = 0
		showEnd = 0
	}
	hasActiveFilters := repository != "" || branchFilter != "" || runFilters.Active()
	return HomePage{
		Site:                 site,
		LiveRuns:             liveRuns,
		StaticRuns:           staticRuns,
		Repositories:         repositories,
		SelectedRepository:   repository,
		BranchFilterOptions:  branchOptions,
		SelectedBranchFilter: branchFilter,
		SelectedEvent:        runFilters.Event,
		SelectedStatus:       runFilters.Status,
		SelectedCause:        runFilters.Cause,
		SelectedLane:         runFilters.Lane,
		SelectedWindow:       runFilters.Window,
		SelectedSettled:      runFilters.Settled,
		HasActiveFilters:     hasActiveFilters,
		Notices:              notices,
		Total:                data.Total,
		Limit:                data.Limit,
		Offset:               data.Offset,
		Page:                 currentPage,
		TotalPages:           totalPages,
		RowStart:             rowStart,
		ShowEnd:              showEnd,
		Title:                "Test System IO",
	}, nil
}

// BuildHomeLiveRows builds live row models using legacy rules.
func BuildHomeLiveRows(ctx context.Context, pool *pgxpool.Pool, repository, branchFilter string) ([]HomeRunRow, error) {
	return BuildHomeLiveRowsWithRule(ctx, pool, repository, branchFilter, teststatus.RuleLegacy)
}

// BuildHomeLiveRowsWithRule builds live row models using rule.
func BuildHomeLiveRowsWithRule(ctx context.Context, pool *pgxpool.Pool, repository, branchFilter string, rule teststatus.Rule) ([]HomeRunRow, error) {
	return BuildHomeLiveRowsWithRuleFiltered(ctx, pool, repository, branchFilter, reports.RunFilterParams{}, rule)
}

// BuildHomeLiveRowsWithRuleFiltered builds live row models using rule and run filters.
func BuildHomeLiveRowsWithRuleFiltered(ctx context.Context, pool *pgxpool.Pool, repository, branchFilter string, runFilters reports.RunFilterParams, rule teststatus.Rule) ([]HomeRunRow, error) {
	live, err := reports.LoadHomeLiveRunsWithRuleFiltered(ctx, pool, repository, branchFilter, runFilters, rule)
	if err != nil {
		return nil, err
	}
	runs := make([]HomeRunRow, 0, len(live))
	for i, r := range live {
		row := mapLiveRun(r, rule)
		row.RowNum = i + 1
		runs = append(runs, row)
	}
	return runs, nil
}

func computeTotalPages(total, limit int) (totalPages int, capped bool) {
	if total <= 0 || limit <= 0 {
		return 1, false
	}
	totalPages = (total + limit - 1) / limit
	if totalPages > maxHTMLPage {
		return maxHTMLPage, true
	}
	return totalPages, false
}
