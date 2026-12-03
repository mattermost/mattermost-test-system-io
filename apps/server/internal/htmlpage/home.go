package htmlpage

import (
	"context"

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
	data, err := reports.LoadHomePageDataWithRule(ctx, pool, limit, offset, repository, branchFilter, rule)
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
	totalPages, _ := computeTotalPages(data.Total, data.Limit)
	showEnd := data.Offset + len(staticRuns)
	rowStart := data.Offset + 1
	if len(staticRuns) == 0 {
		rowStart = 0
		showEnd = 0
	}
	return HomePage{
		Site:                 site,
		LiveRuns:             liveRuns,
		StaticRuns:           staticRuns,
		Repositories:         repositories,
		SelectedRepository:   repository,
		BranchFilterOptions:  branchOptions,
		SelectedBranchFilter: branchFilter,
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
	live, err := reports.LoadHomeLiveRunsWithRule(ctx, pool, repository, branchFilter, rule)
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
