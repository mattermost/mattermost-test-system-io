package kpi

import (
	"context"
	"errors"
	"fmt"
)

// FilterOptions holds distinct filter dropdown values loaded from pre-aggregated
// kpi_daily_lane_metrics.
type FilterOptions struct {
	Repos     []string `json:"repos"`
	Lanes     []string `json:"lanes"`
	Platforms []string `json:"platforms"`
}

// LoadFilterOptions returns available filter values for KPI UI dropdowns
// strictly from pre-aggregated rollup tables within the requested window.
func (s *Store) LoadFilterOptions(ctx context.Context, f FilterParams) (FilterOptions, error) {
	if s == nil || s.Pool == nil {
		return FilterOptions{}, errors.New("kpi store pool is nil")
	}
	return cachedQuery(ctx, s, filterCacheKey("filteropts", f, ""), func(ctx context.Context) (FilterOptions, error) {
		return s.loadFilterOptionsUncached(ctx, f)
	})
}

func (s *Store) loadFilterOptionsUncached(ctx context.Context, f FilterParams) (FilterOptions, error) {

	opts := FilterOptions{
		Repos:     []string{},
		Lanes:     []string{},
		Platforms: []string{},
	}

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

	laneBuilder := &sqlFilterBuilder{}
	lFrom := laneBuilder.add(f.CurFromDate)
	lTo := laneBuilder.add(f.CurToDate)
	laneWhere := fmt.Sprintf("m.metric_date BETWEEN %s AND %s AND m.is_all_platforms = true AND m.lane <> ''", lFrom, lTo)
	laneWhere += laneBuilder.appendCommonFilters("m", FilterParams{App: f.App, Repo: f.Repo}, false)
	lanes, err := s.queryDistinctStrings(ctx,
		`SELECT DISTINCT m.lane FROM kpi_daily_lane_metrics m WHERE `+laneWhere+` ORDER BY m.lane ASC`,
		laneBuilder.args...)
	if err != nil {
		return FilterOptions{}, err
	}
	opts.Lanes = lanes

	platBuilder := &sqlFilterBuilder{}
	pFrom := platBuilder.add(f.CurFromDate)
	pTo := platBuilder.add(f.CurToDate)
	platWhere := fmt.Sprintf("m.metric_date BETWEEN %s AND %s AND m.is_all_platforms = false AND m.platform <> ''", pFrom, pTo)
	platWhere += platBuilder.appendCommonFilters("m", FilterParams{App: f.App, Repo: f.Repo, Lane: f.Lane}, false)
	platforms, err := s.queryDistinctStrings(ctx,
		`SELECT DISTINCT m.platform FROM kpi_daily_lane_metrics m WHERE `+platWhere+` ORDER BY m.platform ASC`,
		platBuilder.args...)
	if err != nil {
		return FilterOptions{}, err
	}
	opts.Platforms = platforms

	return opts, nil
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
