package kpi

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// FilterOptionsScope identifies which KPI view is requesting dropdown filter options,
// scoping lanes and platforms strictly to what applies to that KPI.
type FilterOptionsScope string

// FilterScopeAll and sibling FilterScope* constants scope dropdown options to the active KPI view.
const (
	FilterScopeAll      FilterOptionsScope = ""
	FilterScopeMain     FilterOptionsScope = "main"
	FilterScopePR       FilterOptionsScope = "pr"
	FilterScopeRunTime  FilterOptionsScope = "run_time"
	FilterScopeTriage   FilterOptionsScope = "triage"
	FilterScopeFlaky    FilterOptionsScope = "flaky"
	FilterScopeFailures FilterOptionsScope = "failures"
)

// FilterOptions holds distinct filter dropdown values loaded from pre-aggregated
// kpi_daily_lane_metrics (and the tiny apps config table).
type FilterOptions struct {
	Apps      []string `json:"apps"`
	Repos     []string `json:"repos"`
	Stages    []string `json:"stages"`
	Lanes     []string `json:"lanes"`
	Platforms []string `json:"platforms"`

	loadFailed bool // the page was served with empty options, so it must not be cached
}

func emptyFilterOptions() FilterOptions {
	return FilterOptions{
		Apps:      []string{},
		Repos:     []string{},
		Stages:    []string{"pr", "main", "release", "nightly", "manual", "other"},
		Lanes:     []string{},
		Platforms: []string{},
	}
}

// loadFilterOptionsOrEmpty keeps the page up when the dropdown values cannot be loaded.
func (s *Store) loadFilterOptionsOrEmpty(ctx context.Context, f FilterParams, scope FilterOptionsScope) FilterOptions {
	opts, err := s.loadFilterOptionsScopedUncached(ctx, f, scope)
	if err != nil {
		slog.Default().Warn("kpi filter options load failed", slog.String("scope", string(scope)), slog.String("error", err.Error()))
		opts = emptyFilterOptions()
		opts.loadFailed = true
	}
	return opts
}

func (s *Store) loadFilterOptionsScopedUncached(ctx context.Context, f FilterParams, scope FilterOptionsScope) (FilterOptions, error) {
	opts := emptyFilterOptions()

	apps, err := s.queryDistinctStrings(ctx, `
		SELECT DISTINCT v FROM (
			SELECT app AS v
			  FROM kpi_daily_lane_metrics
			 WHERE metric_date BETWEEN $1 AND $2
			   AND is_all_platforms = true
			   AND app <> ''
			UNION
			SELECT app AS v
			  FROM apps
			 WHERE app <> ''
		) t
		ORDER BY v ASC`, f.CurFromDate, f.CurToDate)
	if err != nil {
		return FilterOptions{}, err
	}
	opts.Apps = apps

	repoBuilder := &sqlFilterBuilder{}
	rFrom := repoBuilder.add(f.CurFromDate)
	rTo := repoBuilder.add(f.CurToDate)
	repoWhere := fmt.Sprintf("m.metric_date BETWEEN %s AND %s AND m.is_all_platforms = true AND m.repository <> ''", rFrom, rTo)
	repoWhere += repoBuilder.appendCommonFilters("m", FilterParams{App: f.App}, false)
	repos, err := s.queryDistinctStrings(ctx,
		`SELECT DISTINCT m.repository FROM kpi_daily_lane_metrics m WHERE `+repoWhere+` ORDER BY m.repository ASC`,
		repoBuilder.args...)
	if err != nil {
		return FilterOptions{}, err
	}
	opts.Repos = repos

	lanes, err := s.queryScopedLanes(ctx, f, scope)
	if err != nil {
		return FilterOptions{}, err
	}
	opts.Lanes = lanes

	platforms, err := s.queryScopedPlatforms(ctx, f, scope)
	if err != nil {
		return FilterOptions{}, err
	}
	opts.Platforms = platforms

	return opts, nil
}

func (s *Store) queryScopedLanes(ctx context.Context, f FilterParams, scope FilterOptionsScope) ([]string, error) {
	if scope == FilterScopeTriage {
		b := &sqlFilterBuilder{}
		fromPH := b.add(f.CurFromDate)
		toPH := b.add(f.CurToDate)
		where := fmt.Sprintf(
			"v.superseded_at IS NULL AND gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.metric_date BETWEEN %s AND %s AND gr.lane <> ''",
			fromPH, toPH,
		)
		noLaneFilter := f
		noLaneFilter.Lane = ""
		where += b.appendCommonFilters("gr", noLaneFilter, false)
		where += appendPlatformScope(b, "gr", f.Platform)
		return s.queryDistinctStrings(ctx, `
			SELECT DISTINCT gr.lane
			  FROM verdicts v
			  JOIN report_groups rg ON rg.id = v.report_group_id
			  JOIN kpi_group_rollups gr ON gr.report_group_id = rg.id
			 WHERE `+where+`
			 ORDER BY gr.lane ASC`,
			b.args...)
	}

	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var where strings.Builder
	fmt.Fprintf(&where, "m.metric_date BETWEEN %s AND %s AND m.lane <> ''", fromPH, toPH)
	if f.Platform != "" {
		platPH := b.add(f.Platform)
		fmt.Fprintf(&where, " AND m.is_all_platforms = false AND lower(m.platform) = lower(%s)", platPH)
	} else {
		where.WriteString(" AND m.is_all_platforms = true")
	}
	if f.App != "" {
		where.WriteString(" AND m.app = " + b.add(f.App))
	}
	if f.Repo != "" {
		where.WriteString(appendRepoClauseAlias(b, "m", f.Repo))
	}
	where.WriteString(s.appendLaneScopePredicate(b, "m", f, scope))
	return s.queryDistinctStrings(ctx,
		`SELECT DISTINCT m.lane FROM kpi_daily_lane_metrics m WHERE `+where.String()+` ORDER BY m.lane ASC`,
		b.args...)
}

func (s *Store) queryScopedPlatforms(ctx context.Context, f FilterParams, scope FilterOptionsScope) ([]string, error) {
	if scope == FilterScopeTriage {
		return []string{}, nil
	}
	// Only expose platform options when scoped to a repo/app (or when a platform is already active),
	// and only when that scope actually has multi-platform (>= 2) data.
	if f.Repo == "" && f.App == "" && f.Platform == "" {
		return []string{}, nil
	}
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var where strings.Builder
	fmt.Fprintf(&where, "m.metric_date BETWEEN %s AND %s AND m.is_all_platforms = false AND m.platform <> ''", fromPH, toPH)
	if f.App != "" {
		where.WriteString(" AND m.app = " + b.add(f.App))
	}
	if f.Repo != "" {
		where.WriteString(appendRepoClauseAlias(b, "m", f.Repo))
	}
	where.WriteString(s.appendLaneScopePredicate(b, "m", f, scope))
	platforms, err := s.queryDistinctStrings(ctx,
		`SELECT DISTINCT m.platform FROM kpi_daily_lane_metrics m WHERE `+where.String()+` ORDER BY m.platform ASC`,
		b.args...)
	if err != nil {
		return nil, err
	}
	if len(platforms) < 2 {
		return []string{}, nil
	}
	return platforms, nil
}

func (s *Store) appendLaneScopePredicate(b *sqlFilterBuilder, alias string, f FilterParams, scope FilterOptionsScope) string {
	switch scope {
	case FilterScopeMain:
		return fmt.Sprintf(" AND %s.stage = 'main' AND (%s.attempt1_lanes_total > 0 OR %s.total_runs > 0)", alias, alias, alias)
	case FilterScopePR:
		override := parseConfiguredE2ELanes(s.E2ELanes)
		return fmt.Sprintf(" AND %s.stage = 'pr' AND %s.total_runs > 0", alias, alias) + appendE2ELanesFilter(b, alias, override)
	case FilterScopeRunTime:
		return fmt.Sprintf(" AND %s.stage = 'pr' AND (%s.orchestrated_runs > 0 OR %s.duration_count > 0)", alias, alias, alias)
	default:
		if f.Stage != "" {
			return fmt.Sprintf(" AND %s.stage = %s", alias, b.add(f.Stage))
		}
		return ""
	}
}

func appendRepoClauseAlias(b *sqlFilterBuilder, alias, repo string) string {
	ph := b.add(repo)
	if strings.Contains(repo, "/") {
		return fmt.Sprintf(" AND %s.repository = %s", alias, ph)
	}
	return fmt.Sprintf(" AND (%s.repository = %s OR split_part(%s.repository, '/', 2) = %s)", alias, ph, alias, ph)
}

func (s *Store) queryDistinctStrings(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var val string
		if err := rows.Scan(&val); err != nil {
			return nil, err
		}
		if val != "" {
			out = append(out, val)
		}
	}
	return out, rows.Err()
}
