package kpi

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	settledAfterHours    = 24
	rateQualifierAtLeast = "at least"
)

type e2eLaneEntry struct {
	repo string
	lane string
}

func parseConfiguredE2ELanes(raw []string) []e2eLaneEntry {
	if len(raw) == 0 {
		return nil
	}
	seen := map[e2eLaneEntry]struct{}{}
	wildcards := map[string]struct{}{}
	deduped := make([]e2eLaneEntry, 0, len(raw))
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		var entry e2eLaneEntry
		if idx := strings.Index(trimmed, ":"); idx >= 0 {
			entry.repo = strings.TrimSpace(trimmed[:idx])
			if entry.repo == "*" {
				entry.repo = ""
			}
			entry.lane = strings.TrimSpace(trimmed[idx+1:])
		} else {
			entry.lane = trimmed
		}
		if entry.lane == "" {
			continue
		}
		key := e2eLaneEntry{repo: strings.ToLower(entry.repo), lane: entry.lane}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if entry.repo == "" {
			wildcards[entry.lane] = struct{}{}
		}
		deduped = append(deduped, entry)
	}
	if len(deduped) == 0 {
		return nil
	}
	if len(wildcards) == 0 {
		return deduped
	}
	out := make([]e2eLaneEntry, 0, len(deduped))
	for _, entry := range deduped {
		if entry.repo != "" {
			if _, subsumed := wildcards[entry.lane]; subsumed {
				continue
			}
		}
		out = append(out, entry)
	}
	return out
}

func appendE2ELanesFilter(b *sqlFilterBuilder, alias string, override []e2eLaneEntry) string {
	if len(override) == 0 {
		return fmt.Sprintf(` AND EXISTS (
			SELECT 1
			  FROM kpi_e2e_lanes el
			 WHERE lower(el.repository) = lower(%s.repository)
			   AND el.lane = %s.lane
			   AND el.enabled = true
		)`, alias, alias)
	}
	repos := make([]string, len(override))
	lanes := make([]string, len(override))
	for i, e := range override {
		repos[i] = e.repo
		lanes[i] = e.lane
	}
	repoPH := b.add(repos)
	lanePH := b.add(lanes)
	return fmt.Sprintf(` AND EXISTS (
		SELECT 1
		  FROM UNNEST(%s::text[], %s::text[]) AS el(repo, lane)
		 WHERE (el.repo = '' OR lower(el.repo) = lower(%s.repository))
		   AND el.lane = %s.lane
	)`, repoPH, lanePH, alias, alias)
}

// AppendE2ELanesSQL appends the configured PR E2E lanes filter to args and returns its SQL predicate.
func AppendE2ELanesSQL(args *[]any, alias string, rawLanes []string) string {
	override := parseConfiguredE2ELanes(rawLanes)
	b := &sqlFilterBuilder{args: *args}
	sql := appendE2ELanesFilter(b, alias, override)
	*args = b.args
	return sql
}

// SettledFalseRedCutoff returns the UTC cutoff timestamp before which red PR runs are settled (>24h).
func SettledFalseRedCutoff(now time.Time) time.Time {
	return now.UTC().Add(-settledAfterHours * time.Hour)
}

func (s *Store) effectiveRefNow(f FilterParams) time.Time {
	if !f.To.IsZero() {
		return f.To.UTC()
	}
	return s.now()
}

type prRedCacheEntry struct {
	resp             PRRedResponse
	nextSettlementAt *time.Time
}

// QueryPRsRed computes GET /api/v1/kpi/prs/red strictly from pre-aggregated rollup tables.
func (s *Store) QueryPRsRed(ctx context.Context, f FilterParams) (PRRedResponse, error) {
	if s == nil || s.Pool == nil {
		return PRRedResponse{}, errors.New("kpi store pool is nil")
	}
	if err := validatePaginationParams(f); err != nil {
		return PRRedResponse{}, err
	}
	return s.queryPRsRedCached(ctx, f, func(ctx context.Context) (prRedCacheEntry, error) {
		return s.queryPRsRedUncached(ctx, f)
	})
}

func (s *Store) queryPRsRedCached(
	ctx context.Context,
	f FilterParams,
	compute func(context.Context) (prRedCacheEntry, error),
) (PRRedResponse, error) {
	key := filterCacheKey("prs_red", f, "")
	entry, err := cachedQuery(ctx, s, key, compute)
	if err != nil {
		return PRRedResponse{}, err
	}
	refNow := s.effectiveRefNow(f)
	if entry.nextSettlementAt != nil && !refNow.Before(*entry.nextSettlementAt) {
		if cache := s.getCache(); cache != nil {
			cache.deleteKey(key)
		}
		entry, err = cachedQuery(ctx, s, key, compute)
		if err != nil {
			return PRRedResponse{}, err
		}
	}
	return withCurrentLaneAges(entry.resp, refNow), nil
}

func withCurrentLaneAges(resp PRRedResponse, refNow time.Time) PRRedResponse {
	if len(resp.Lanes) == 0 {
		return resp
	}
	lanes := slices.Clone(resp.Lanes)
	for i := range lanes {
		age := int64(refNow.Sub(lanes[i].CreatedAt).Seconds())
		if age < 0 {
			age = 0
		}
		lanes[i].AgeSeconds = age
	}
	resp.Lanes = lanes
	return resp
}

func (s *Store) queryPRsRedUncached(ctx context.Context, f FilterParams) (prRedCacheEntry, error) {

	refNow := s.effectiveRefNow(f)
	settledCutoff := SettledFalseRedCutoff(refNow)

	var notes []string
	if f.Stage != "" && f.Stage != "pr" {
		notes = append(notes, fmt.Sprintf("stage=%q filter ignored for KPI 2: pr_false_red always evaluates PR lanes (gh_pr_number > 0)", f.Stage))
	}

	configuredLanes, err := s.queryConfiguredE2ELanes(ctx, f)
	if err != nil {
		return prRedCacheEntry{}, err
	}

	// One repeatable-read snapshot for every rollup read, so a refresh committing mid-request
	// cannot make the headline counts and the lane list disagree.
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return prRedCacheEntry{}, fmt.Errorf("begin prs-red read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cov, err := s.queryPRLaneCoverage(ctx, tx, f, notes)
	if err != nil {
		return prRedCacheEntry{}, err
	}

	curAgg, err := s.queryPRRedTotals(ctx, tx, f, f.CurFromDate, f.CurToDate, settledCutoff)
	if err != nil {
		return prRedCacheEntry{}, err
	}

	priorFalseRed, priorSettledRed, err := s.queryPRFalseRedRateForDates(ctx, tx, f, f.PriorFromDate, f.PriorToDate, settledCutoff)
	if err != nil {
		return prRedCacheEntry{}, err
	}

	lanes, err := s.queryRedPRLaneRows(ctx, tx, f, refNow, settledCutoff)
	if err != nil {
		return prRedCacheEntry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return prRedCacheEntry{}, fmt.Errorf("commit prs-red read tx: %w", err)
	}

	curRate := pctPtr(curAgg.settledFalseRed, curAgg.settledRed)
	priorRate := pctPtr(priorFalseRed, priorSettledRed)

	total := curAgg.settledRed + curAgg.unsettledRed
	totalPages := 0
	if total > 0 {
		totalPages = int(math.Ceil(float64(total) / float64(f.Limit)))
	}

	var nextSettlementAt *time.Time
	if curAgg.oldestUnsettledAt != nil {
		t := curAgg.oldestUnsettledAt.Add(settledAfterHours * time.Hour)
		nextSettlementAt = &t
	}

	return prRedCacheEntry{
		nextSettlementAt: nextSettlementAt,
		resp: PRRedResponse{
			Filters:                   f,
			WindowDays:                f.WindowDays,
			SettledAfterHours:         settledAfterHours,
			IsLowerBound:              true,
			RateQualifier:             rateQualifierAtLeast,
			FalseRedRate:              curRate,
			PriorFalseRedRate:         priorRate,
			DeltaPP:                   diffFloatPtr(curRate, priorRate),
			SettledRedLanes:           curAgg.settledRed,
			SettledFalseRedLanes:      curAgg.settledFalseRed,
			PriorSettledRedLanes:      priorSettledRed,
			PriorSettledFalseRedLanes: priorFalseRed,
			UnsettledRedLanes:         curAgg.unsettledRed,
			StillRedLanes:             curAgg.stillRed,
			ReasonMix:                 curAgg.reasonMix,
			ConfiguredE2ELanes:        configuredLanes,
			LaneCoverage:              cov,
			Pagination: Pagination{
				Page:       f.Page,
				Limit:      f.Limit,
				Total:      total,
				TotalPages: totalPages,
			},
			Lanes: lanes,
		},
	}, nil
}

func (s *Store) queryPRFalseRedSummary(ctx context.Context, q dbQuerier, f FilterParams, extraNotes []string) (PRFalseRedSummary, error) {
	refNow := s.effectiveRefNow(f)
	settledCutoff := SettledFalseRedCutoff(refNow)

	cov, err := s.queryPRLaneCoverage(ctx, q, f, extraNotes)
	if err != nil {
		return PRFalseRedSummary{}, err
	}

	override := parseConfiguredE2ELanes(s.E2ELanes)
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	cutoffPH := b.add(settledCutoff)

	var where strings.Builder
	fmt.Fprintf(&where, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s", fromPH, toPH)
	where.WriteString(appendE2ELanesFilter(b, "gr", override))
	where.WriteString(b.appendCommonFilters("gr", f, false))
	where.WriteString(appendPlatformScope(b, "gr", f.Platform))

	rows, err := q.Query(ctx, `
		WITH red_lanes AS (
			SELECT
				gr.app,
				gr.repository,
				gr.lane,
				gr.has_orchestration,
				(gr.group_created_at < `+cutoffPH+`) AS settled,
				`+rerunGreenExpr("gr")+` AS went_green_on_rerun,
				`+allSigsFailingElsewhereExpr("gr")+` AS all_signatures_failing_elsewhere
			  FROM kpi_group_rollups gr
			 WHERE `+where.String()+`
		)
		SELECT
			MAX(app) AS app,
			repository,
			lane,
			COUNT(*) FILTER (WHERE settled)::integer AS settled_red_lanes,
			COUNT(*) FILTER (WHERE settled AND went_green_on_rerun)::integer AS settled_false_red_lanes,
			COUNT(*) FILTER (WHERE NOT settled)::integer AS unsettled_red_lanes,
			COUNT(*) FILTER (WHERE settled AND went_green_on_rerun)::integer AS went_green_on_rerun,
			COUNT(*) FILTER (WHERE settled AND NOT went_green_on_rerun AND all_signatures_failing_elsewhere)::integer AS failing_elsewhere,
			COUNT(*) FILTER (WHERE settled AND NOT went_green_on_rerun AND NOT all_signatures_failing_elsewhere)::integer AS other,
			COUNT(*) FILTER (WHERE has_orchestration)::integer AS orchestrated_runs,
			COUNT(*) FILTER (WHERE NOT has_orchestration)::integer AS upload_only_runs
		  FROM red_lanes
		 GROUP BY repository, lane
		 ORDER BY lane ASC, app ASC, repository ASC
	`, b.args...)
	if err != nil {
		return PRFalseRedSummary{}, fmt.Errorf("query pr false-red summary: %w", err)
	}
	defer rows.Close()

	byLane := []PRFalseRedLaneRow{}
	var settledRed, settledFalseRed, unsettledRed int
	var mix PRFalseRedReasonMix
	for rows.Next() {
		var r PRFalseRedLaneRow
		if err := rows.Scan(
			&r.App, &r.Repository, &r.Lane,
			&r.SettledRedLanes, &r.SettledFalseRedLanes, &r.UnsettledRedLanes,
			&r.WentGreenOnRerun, &r.FailingElsewhere, &r.Other,
			&r.OrchestratedRuns, &r.UploadOnlyRuns,
		); err != nil {
			return PRFalseRedSummary{}, fmt.Errorf("scan pr false-red summary row: %w", err)
		}
		r.FalseRedRate = pctPtr(r.SettledFalseRedLanes, r.SettledRedLanes)
		settledRed += r.SettledRedLanes
		settledFalseRed += r.SettledFalseRedLanes
		unsettledRed += r.UnsettledRedLanes
		mix.WentGreenOnRerun += r.WentGreenOnRerun
		mix.FailingElsewhere += r.FailingElsewhere
		mix.Other += r.Other
		mix.Total += r.SettledRedLanes
		byLane = append(byLane, r)
	}
	if err := rows.Err(); err != nil {
		return PRFalseRedSummary{}, err
	}

	priorFalseRed, priorSettledRed, err := s.queryPRFalseRedRateForDates(ctx, q, f, f.PriorFromDate, f.PriorToDate, settledCutoff)
	if err != nil {
		return PRFalseRedSummary{}, err
	}

	curRate := pctPtr(settledFalseRed, settledRed)
	priorRate := pctPtr(priorFalseRed, priorSettledRed)

	return PRFalseRedSummary{
		IsLowerBound:              true,
		RateQualifier:             rateQualifierAtLeast,
		SettledAfterHours:         settledAfterHours,
		FalseRedRate:              curRate,
		PriorFalseRedRate:         priorRate,
		DeltaPP:                   diffFloatPtr(curRate, priorRate),
		SettledRedLanes:           settledRed,
		SettledFalseRedLanes:      settledFalseRed,
		PriorSettledRedLanes:      priorSettledRed,
		PriorSettledFalseRedLanes: priorFalseRed,
		UnsettledRedLanes:         unsettledRed,
		ReasonMix:                 mix,
		ByLane:                    byLane,
		LaneCoverage:              cov,
	}, nil
}

type prRedTotals struct {
	settledRed        int
	settledFalseRed   int
	unsettledRed      int
	stillRed          int
	oldestUnsettledAt *time.Time
	reasonMix         PRFalseRedReasonMix
}

func (s *Store) queryPRRedTotals(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	fromDate, toDate, settledCutoff time.Time,
) (prRedTotals, error) {
	override := parseConfiguredE2ELanes(s.E2ELanes)
	b := &sqlFilterBuilder{}
	fromPH := b.add(fromDate)
	toPH := b.add(toDate)
	cutoffPH := b.add(settledCutoff)

	var where strings.Builder
	fmt.Fprintf(&where, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s", fromPH, toPH)
	where.WriteString(appendE2ELanesFilter(b, "gr", override))
	where.WriteString(b.appendCommonFilters("gr", f, false))
	where.WriteString(appendPlatformScope(b, "gr", f.Platform))

	var t prRedTotals
	err := q.QueryRow(ctx, `
		WITH red_lanes AS (
			SELECT
				gr.group_created_at,
				(gr.group_created_at < `+cutoffPH+`) AS settled,
				`+rerunGreenExpr("gr")+` AS went_green_on_rerun,
				`+allSigsFailingElsewhereExpr("gr")+` AS all_signatures_failing_elsewhere,
				`+notGreenLaterExpr("gr")+` AS no_green_later
			  FROM kpi_group_rollups gr
			 WHERE `+where.String()+`
		)
		SELECT
			COUNT(*) FILTER (WHERE settled)::integer,
			COUNT(*) FILTER (WHERE settled AND went_green_on_rerun)::integer,
			COUNT(*) FILTER (WHERE NOT settled)::integer,
			COUNT(*) FILTER (WHERE NOT went_green_on_rerun AND no_green_later)::integer,
			COUNT(*) FILTER (WHERE settled AND went_green_on_rerun)::integer,
			COUNT(*) FILTER (WHERE settled AND NOT went_green_on_rerun AND all_signatures_failing_elsewhere)::integer,
			COUNT(*) FILTER (WHERE settled AND NOT went_green_on_rerun AND NOT all_signatures_failing_elsewhere)::integer,
			MIN(group_created_at) FILTER (WHERE NOT settled)
		  FROM red_lanes
	`, b.args...).Scan(
		&t.settledRed,
		&t.settledFalseRed,
		&t.unsettledRed,
		&t.stillRed,
		&t.reasonMix.WentGreenOnRerun,
		&t.reasonMix.FailingElsewhere,
		&t.reasonMix.Other,
		&t.oldestUnsettledAt,
	)
	if err != nil {
		return prRedTotals{}, fmt.Errorf("query pr red totals: %w", err)
	}
	t.reasonMix.Total = t.settledRed
	return t, nil
}

func (s *Store) queryPRFalseRedRateForDates(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	fromDate, toDate, settledCutoff time.Time,
) (falseRed, settledRed int, err error) {
	override := parseConfiguredE2ELanes(s.E2ELanes)
	b := &sqlFilterBuilder{}
	fromPH := b.add(fromDate)
	toPH := b.add(toDate)
	cutoffPH := b.add(settledCutoff)

	var where strings.Builder
	fmt.Fprintf(&where, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s AND gr.group_created_at < %s", fromPH, toPH, cutoffPH)
	where.WriteString(appendE2ELanesFilter(b, "gr", override))
	where.WriteString(b.appendCommonFilters("gr", f, false))
	where.WriteString(appendPlatformScope(b, "gr", f.Platform))

	err = q.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE `+rerunGreenExpr("gr")+`)::integer,
			COUNT(*)::integer
		  FROM kpi_group_rollups gr
		 WHERE `+where.String(),
		b.args...,
	).Scan(&falseRed, &settledRed)
	if err != nil {
		return 0, 0, fmt.Errorf("query pr false-red rate: %w", err)
	}
	return falseRed, settledRed, nil
}

func (s *Store) queryRedPRLaneRows(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	refNow, settledCutoff time.Time,
) ([]RedPRLaneRow, error) {
	override := parseConfiguredE2ELanes(s.E2ELanes)
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	cutoffPH := b.add(settledCutoff)

	var where strings.Builder
	fmt.Fprintf(&where, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s", fromPH, toPH)
	where.WriteString(appendE2ELanesFilter(b, "gr", override))
	where.WriteString(b.appendCommonFilters("gr", f, false))
	where.WriteString(appendPlatformScope(b, "gr", f.Platform))

	if err := validatePaginationParams(f); err != nil {
		return nil, err
	}
	orderBy := prRedOrderByClause(f.Sort)
	limitPH := b.add(f.Limit)
	offsetPH := b.add((f.Page - 1) * f.Limit)

	// When not sorting by computed reason, paginate kpi_group_rollups before running the
	// LATERAL signature checks so at most `f.Limit` rows pay that subquery cost.
	fromGrClause := `FROM kpi_group_rollups gr
			  JOIN report_groups rg ON rg.id = gr.report_group_id`
	outerWhere := where.String()
	outerOrderLimit := "ORDER BY " + orderBy + "\n\t\t LIMIT " + limitPH + " OFFSET " + offsetPH
	ctePrefix := "WITH "
	if f.Sort != SortReasonAsc {
		ctePrefix = `WITH paged_gr AS (
			SELECT gr.*
			  FROM kpi_group_rollups gr
			 WHERE ` + where.String() + `
			 ORDER BY ` + orderBy + `
			 LIMIT ` + limitPH + ` OFFSET ` + offsetPH + `
		),
		`
		fromGrClause = `FROM paged_gr gr
			  JOIN report_groups rg ON rg.id = gr.report_group_id`
		outerWhere = "true"
		outerOrderLimit = "ORDER BY " + orderBy
	}

	rows, err := q.Query(ctx, ctePrefix+`base AS (
			SELECT
				gr.report_group_id,
				gr.repository,
				gr.app,
				gr.lane,
				COALESCE(rg.branch, '') AS branch,
				COALESCE(rg.run_group, '') AS run_group,
				gr.gh_pr_number,
				gr.commit_sha,
				gr.gh_run_id,
				gr.gh_run_attempt,
				NULLIF(gr.platform, '') AS platform,
				gr.framework,
				gr.has_orchestration,
				gr.orch_status,
				gr.group_created_at,
				(gr.group_created_at < `+cutoffPH+`) AS settled,
				`+notGreenLaterExpr("gr")+` AS no_green_later,
				`+rerunGreenExpr("gr")+` AS went_green_on_rerun,
				sa.failing_on_main,
				sa.other_prs_count,
				sa.all_signatures_failing_elsewhere,
				sa.failed_signature_count,
				gr.tests_failed
			  `+fromGrClause+`
			  LEFT JOIN LATERAL (
			      WITH lane_sigs AS (
			          SELECT DISTINCT gs.signature_id
			            FROM kpi_group_signature_rollups gs
			           WHERE gs.report_group_id = gr.report_group_id
			             AND gs.has_failed_test = true
			             AND (gr.is_all_platforms OR gs.platform = gr.platform)
			      ),
			      sig_checks AS (
			          SELECT
			              ls.signature_id,
			              EXISTS (
			                  SELECT 1
			                    FROM kpi_group_signature_rollups gs2
			                    JOIN kpi_group_rollups gr2
			                      ON gr2.report_group_id = gs2.report_group_id
			                     AND gr2.is_all_platforms = true
			                   WHERE gs2.has_failed_test = true
			                     AND gs2.repository = gr.repository
			                     AND gs2.signature_id = ls.signature_id
			                     AND gs2.stage = 'main'
			                     AND gs2.metric_date >= ((gr.group_created_at - interval '24 hours') AT TIME ZONE 'UTC')::date - 1
			                     AND gs2.metric_date <= ((gr.group_created_at + interval '24 hours') AT TIME ZONE 'UTC')::date + 1
			                     AND gr2.group_created_at BETWEEN gr.group_created_at - interval '24 hours'
			                                                  AND gr.group_created_at + interval '24 hours'
			              ) AS on_main_24h,
			              (
			                  SELECT COUNT(DISTINCT gs2.gh_pr_number)::integer
			                    FROM kpi_group_signature_rollups gs2
			                    JOIN kpi_group_rollups gr2
			                      ON gr2.report_group_id = gs2.report_group_id
			                     AND gr2.is_all_platforms = true
			                   WHERE gs2.has_failed_test = true
			                     AND gs2.repository = gr.repository
			                     AND gs2.signature_id = ls.signature_id
			                     AND gs2.gh_pr_number IS NOT NULL
			                     AND gs2.gh_pr_number > 0
			                     AND gs2.gh_pr_number <> gr.gh_pr_number
			                     AND gs2.metric_date >= ((gr.group_created_at - interval '24 hours') AT TIME ZONE 'UTC')::date - 1
			                     AND gs2.metric_date <= ((gr.group_created_at + interval '24 hours') AT TIME ZONE 'UTC')::date + 1
			                     AND gr2.group_created_at BETWEEN gr.group_created_at - interval '24 hours'
			                                                  AND gr.group_created_at + interval '24 hours'
			              ) AS other_prs_24h
			            FROM lane_sigs ls
			      )
			      SELECT
			          COUNT(*)::integer AS failed_signature_count,
			          COALESCE(BOOL_OR(sc.on_main_24h), false) AS failing_on_main,
			          (
			              SELECT COUNT(DISTINCT gs2.gh_pr_number)::integer
			                FROM lane_sigs ls
			                JOIN kpi_group_signature_rollups gs2
			                  ON gs2.has_failed_test = true
			                 AND gs2.repository = gr.repository
			                 AND gs2.signature_id = ls.signature_id
			                 AND gs2.gh_pr_number IS NOT NULL
			                 AND gs2.gh_pr_number > 0
			                 AND gs2.gh_pr_number <> gr.gh_pr_number
			                 AND gs2.metric_date >= ((gr.group_created_at - interval '24 hours') AT TIME ZONE 'UTC')::date - 1
			                 AND gs2.metric_date <= ((gr.group_created_at + interval '24 hours') AT TIME ZONE 'UTC')::date + 1
			                JOIN kpi_group_rollups gr2
			                  ON gr2.report_group_id = gs2.report_group_id
			                 AND gr2.is_all_platforms = true
			               WHERE gr2.group_created_at BETWEEN gr.group_created_at - interval '24 hours'
			                                            AND gr.group_created_at + interval '24 hours'
			          ) AS other_prs_count,
			          COALESCE(COUNT(*) > 0 AND BOOL_AND(sc.on_main_24h OR sc.other_prs_24h >= 3), false) AS all_signatures_failing_elsewhere
			        FROM sig_checks sc
			  ) sa ON true
			 WHERE `+outerWhere+`
		),
		ranked AS (
			SELECT
				b.*,
				(NOT b.went_green_on_rerun AND b.no_green_later) AS still_red,
				CASE
					WHEN b.went_green_on_rerun THEN '`+ReasonWentGreenOnRerun+`'
					WHEN b.all_signatures_failing_elsewhere THEN '`+ReasonFailingElsewhere+`'
					ELSE '`+ReasonOther+`'
				END AS reason
			  FROM base b
		)
		SELECT
			report_group_id::text,
			repository,
			app,
			lane,
			branch,
			run_group,
			gh_pr_number,
			commit_sha,
			gh_run_id,
			gh_run_attempt,
			platform,
			framework,
			has_orchestration,
			orch_status,
			group_created_at,
			settled,
			still_red,
			went_green_on_rerun,
			failing_on_main,
			other_prs_count,
			all_signatures_failing_elsewhere,
			failed_signature_count,
			tests_failed,
			reason
		  FROM ranked
		 `+outerOrderLimit,
		b.args...,
	)
	if err != nil {
		return nil, fmt.Errorf("query red pr lane rows: %w", err)
	}
	defer rows.Close()

	out := []RedPRLaneRow{}
	for rows.Next() {
		var r RedPRLaneRow
		var rawBranch, runGroup string
		if err := rows.Scan(
			&r.ReportGroupID, &r.Repository, &r.App, &r.Lane,
			&rawBranch, &runGroup,
			&r.GHPRNumber, &r.CommitSHA, &r.GHRunID, &r.GHRunAttempt,
			&r.Platform, &r.Framework, &r.HasOrchestration, &r.OrchStatus,
			&r.CreatedAt, &r.Settled, &r.StillRed, &r.WentGreenOnRerun,
			&r.FailingOnMain, &r.OtherPRsCount, &r.AllSignaturesFailingElsewhere,
			&r.FailedSignatureCount, &r.TestsFailed, &r.Reason,
		); err != nil {
			return nil, fmt.Errorf("scan red pr lane row: %w", err)
		}
		r.Branch = stripBranchRefPrefix(rawBranch)
		age := int64(refNow.Sub(r.CreatedAt).Seconds())
		if age < 0 {
			age = 0
		}
		r.AgeSeconds = age
		r.Cause = reasonToCause(r.Reason)
		r.RunURL = buildRunURL(r.Repository, rawBranch, r.CommitSHA, r.Lane, runGroup, r.GHRunID, r.GHRunAttempt)
		out = append(out, r)
	}
	return out, rows.Err()
}

func loadAppsMap(ctx context.Context, pool *pgxpool.Pool) (exact map[string]string, lower map[string]string, err error) {
	rows, err := pool.Query(ctx, `SELECT repository, app FROM apps ORDER BY repository ASC`)
	if err != nil {
		return nil, nil, fmt.Errorf("query apps: %w", err)
	}
	defer rows.Close()

	exact = map[string]string{}
	lower = map[string]string{}
	for rows.Next() {
		var repo, app string
		if err := rows.Scan(&repo, &app); err != nil {
			return nil, nil, fmt.Errorf("scan app: %w", err)
		}
		exact[repo] = app
		lower[strings.ToLower(repo)] = app
	}
	return exact, lower, rows.Err()
}

func resolveRepoApp(repo string, exact, lower map[string]string) string {
	if app, ok := exact[repo]; ok && app != "" {
		return app
	}
	if app, ok := lower[strings.ToLower(repo)]; ok && app != "" {
		return app
	}
	if parts := strings.SplitN(repo, "/", 3); len(parts) >= 2 && parts[1] != "" {
		return parts[1]
	}
	return repo
}

func (s *Store) queryConfiguredE2ELanes(ctx context.Context, f FilterParams) ([]ConfiguredE2ELane, error) {
	if override := parseConfiguredE2ELanes(s.E2ELanes); len(override) > 0 {
		var exactApps, lowerApps map[string]string
		if f.App != "" {
			hasRepoScoped := false
			for _, e := range override {
				if e.repo != "" {
					hasRepoScoped = true
					break
				}
			}
			if hasRepoScoped {
				var err error
				exactApps, lowerApps, err = loadAppsMap(ctx, s.Pool)
				if err != nil {
					return nil, err
				}
			}
		}

		out := make([]ConfiguredE2ELane, 0, len(override))
		for _, e := range override {
			repo := e.repo
			if repo == "" {
				repo = "*"
			}
			if f.App != "" && repo != "*" && resolveRepoApp(repo, exactApps, lowerApps) != f.App {
				continue
			}
			if f.Repo != "" && repo != "*" {
				if strings.Contains(f.Repo, "/") {
					if !strings.EqualFold(repo, f.Repo) {
						continue
					}
				} else {
					parts := strings.SplitN(repo, "/", 2)
					if !strings.EqualFold(repo, f.Repo) && (len(parts) < 2 || !strings.EqualFold(parts[1], f.Repo)) {
						continue
					}
				}
			}
			if f.Lane != "" && e.lane != f.Lane {
				continue
			}
			out = append(out, ConfiguredE2ELane{Repository: repo, Lane: e.lane})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Repository != out[j].Repository {
				return out[i].Repository < out[j].Repository
			}
			return out[i].Lane < out[j].Lane
		})
		return out, nil
	}

	b := &sqlFilterBuilder{}
	var where strings.Builder
	where.WriteString("el.enabled = true")
	if f.App != "" {
		appPH := b.add(f.App)
		fmt.Fprintf(&where, " AND COALESCE(a.app, NULLIF(split_part(el.repository, '/', 2), ''), el.repository) = %s", appPH)
	}
	if f.Repo != "" {
		repoPH := b.add(f.Repo)
		if strings.Contains(f.Repo, "/") {
			fmt.Fprintf(&where, " AND lower(el.repository) = lower(%s)", repoPH)
		} else {
			fmt.Fprintf(&where, " AND (lower(el.repository) = lower(%s) OR lower(split_part(el.repository, '/', 2)) = lower(%s))", repoPH, repoPH)
		}
	}
	if f.Lane != "" {
		lanePH := b.add(f.Lane)
		fmt.Fprintf(&where, " AND el.lane = %s", lanePH)
	}

	rows, err := s.Pool.Query(ctx, `
		SELECT el.repository, el.lane
		  FROM kpi_e2e_lanes el
		  LEFT JOIN LATERAL (
		      SELECT ap.app
		        FROM apps ap
		       WHERE lower(ap.repository) = lower(el.repository)
		       ORDER BY (ap.repository = el.repository) DESC
		       LIMIT 1
		  ) a ON true
		 WHERE `+where.String()+`
		 ORDER BY el.repository ASC, el.lane ASC
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("query configured e2e lanes: %w", err)
	}
	defer rows.Close()

	out := []ConfiguredE2ELane{}
	for rows.Next() {
		var item ConfiguredE2ELane
		if err := rows.Scan(&item.Repository, &item.Lane); err != nil {
			return nil, fmt.Errorf("scan configured e2e lane: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) queryPRLaneCoverage(ctx context.Context, q dbQuerier, f FilterParams, extraNotes []string) (LaneCoverage, error) {
	override := parseConfiguredE2ELanes(s.E2ELanes)
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)

	var where strings.Builder
	fmt.Fprintf(&where, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.metric_date >= %s AND gr.metric_date <= %s", fromPH, toPH)
	where.WriteString(appendE2ELanesFilter(b, "gr", override))
	where.WriteString(b.appendCommonFilters("gr", f, false))
	where.WriteString(appendPlatformScope(b, "gr", f.Platform))

	rows, err := q.Query(ctx, `
		SELECT gr.repository, gr.lane,
		       COUNT(*)::integer,
		       COUNT(*) FILTER (WHERE gr.has_orchestration)::integer,
		       COUNT(*) FILTER (WHERE NOT gr.has_orchestration)::integer
		  FROM kpi_group_rollups gr
		 WHERE `+where.String()+`
		 GROUP BY gr.repository, gr.lane
		 ORDER BY gr.lane ASC, gr.repository ASC
	`, b.args...)
	if err != nil {
		return LaneCoverage{}, fmt.Errorf("query pr lane coverage: %w", err)
	}
	defer rows.Close()

	cov := LaneCoverage{
		CoveredLanes:        []string{},
		UploadOnlyLaneNames: []string{},
		Notes:               []string{},
	}
	for rows.Next() {
		var repo, lane string
		var totalRuns, orchRuns, uploadRuns int
		if err := rows.Scan(&repo, &lane, &totalRuns, &orchRuns, &uploadRuns); err != nil {
			return LaneCoverage{}, fmt.Errorf("scan pr lane coverage: %w", err)
		}
		cov.TotalLanes++
		cov.TotalRuns += totalRuns
		cov.OrchestratedRuns += orchRuns
		cov.UploadOnlyRuns += uploadRuns
		cov.CoveredLanes = append(cov.CoveredLanes, lane)
		if orchRuns > 0 {
			cov.OrchestratedLanes++
			cov.StrictSupportedLanes++
		} else {
			cov.UploadOnlyLanes++
			cov.UploadOnlyLaneNames = append(cov.UploadOnlyLaneNames, lane)
		}
	}
	if err := rows.Err(); err != nil {
		return LaneCoverage{}, err
	}

	cov.CoveredLanes = sortStringsDedup(cov.CoveredLanes)
	cov.UploadOnlyLaneNames = sortStringsDedup(cov.UploadOnlyLaneNames)
	cov.Notes = append(cov.Notes, extraNotes...)
	cov.Notes = append(cov.Notes, "lower bound ('at least'): excludes lanes <= 24h old until settled and excludes failures fixed by pushing a new commit")
	if cov.UploadOnlyRuns > 0 {
		cov.Notes = append(cov.Notes, "upload-only runs use test_stats_json failed counts; orchestration lease history unavailable")
	}
	return cov, nil
}

// CauseSQLPredicate returns a parameterized-free SQL predicate matching cause on kpi_group_rollups alias.
func CauseSQLPredicate(alias, cause string) string {
	switch cause {
	case CauseFlakyRerun, ReasonWentGreenOnRerun:
		return rerunGreenExpr(alias)
	case CauseSharedOrMain, ReasonFailingElsewhere:
		return fmt.Sprintf("(NOT %s AND %s)", rerunGreenExpr(alias), allSigsFailingElsewhereExpr(alias))
	case CausePRSpecific, ReasonOther:
		return fmt.Sprintf("(NOT %s AND NOT %s)", rerunGreenExpr(alias), allSigsFailingElsewhereExpr(alias))
	default:
		return ""
	}
}

func reasonToCause(reason string) string {
	switch reason {
	case ReasonWentGreenOnRerun:
		return CauseFlakyRerun
	case ReasonFailingElsewhere:
		return CauseSharedOrMain
	default:
		return CausePRSpecific
	}
}

func rerunGreenExpr(alias string) string {
	return fmt.Sprintf(`EXISTS (
		SELECT 1
		  FROM kpi_group_rollups r2
		 WHERE r2.repository = %s.repository
		   AND r2.commit_sha = %s.commit_sha
		   AND r2.lane = %s.lane
		   AND r2.is_all_platforms = %s.is_all_platforms
		   AND r2.platform = %s.platform
		   AND r2.gh_pr_number IS NOT NULL
		   AND r2.gh_pr_number > 0
		   AND r2.gh_pr_number = %s.gh_pr_number
		   AND r2.is_completed = true
		   AND r2.is_red = false
		   AND (NOT r2.has_orchestration OR r2.orch_status = 'completed')
		   AND (
		       (r2.tests_passed + r2.tests_flaky) > 0
		       OR (r2.has_orchestration AND r2.orch_status = 'completed' AND r2.tests_total = 0)
		       OR (NOT r2.has_orchestration AND r2.tests_total = 0 AND r2.stats_total > 0)
		   )
		   AND (
		       (r2.gh_run_id <> '' AND r2.gh_run_id = %s.gh_run_id AND (
		           r2.gh_run_attempt_num > %s.gh_run_attempt_num
		           OR (r2.gh_run_attempt_num = 0 AND %s.gh_run_attempt_num = 0 AND r2.group_created_at > %s.group_created_at)
		       ))
		       OR (
		           (r2.gh_run_id = '' OR %s.gh_run_id = '' OR r2.gh_run_id <> %s.gh_run_id)
		           AND r2.group_created_at > %s.group_created_at
		       )
		   )
	)`, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias)
}

func notGreenLaterExpr(alias string) string {
	return fmt.Sprintf(`NOT EXISTS (
			SELECT 1
			  FROM kpi_group_rollups r3
			 WHERE r3.repository = %s.repository
			   AND r3.gh_pr_number = %s.gh_pr_number
			   AND r3.lane = %s.lane
			   AND r3.is_all_platforms = %s.is_all_platforms
			   AND r3.platform = %s.platform
			   AND r3.is_completed = true
			   AND r3.is_red = false
			   AND (NOT r3.has_orchestration OR r3.orch_status = 'completed')
			   AND (
			       (r3.tests_passed + r3.tests_flaky) > 0
			       OR (r3.has_orchestration AND r3.orch_status = 'completed' AND r3.tests_total = 0)
			       OR (NOT r3.has_orchestration AND r3.tests_total = 0 AND r3.stats_total > 0)
			   )
			   AND r3.group_created_at > %s.group_created_at
		)`, alias, alias, alias, alias, alias, alias)
}

func allSigsFailingElsewhereExpr(alias string) string {
	return fmt.Sprintf(`COALESCE((
		WITH lane_sigs AS (
			SELECT DISTINCT gs.signature_id
			  FROM kpi_group_signature_rollups gs
			 WHERE gs.report_group_id = %s.report_group_id
			   AND gs.has_failed_test = true
			   AND (%s.is_all_platforms OR gs.platform = %s.platform)
		)
		SELECT
			COUNT(*) > 0
			AND BOOL_AND(
				EXISTS (
					SELECT 1
					  FROM kpi_group_signature_rollups gs2
					  JOIN kpi_group_rollups gr2
					    ON gr2.report_group_id = gs2.report_group_id
					   AND gr2.is_all_platforms = true
					 WHERE gs2.has_failed_test = true
					   AND gs2.repository = %s.repository
					   AND gs2.signature_id = ls.signature_id
					   AND gs2.stage = 'main'
					   AND gs2.metric_date >= ((%s.group_created_at - interval '24 hours') AT TIME ZONE 'UTC')::date - 1
					   AND gs2.metric_date <= ((%s.group_created_at + interval '24 hours') AT TIME ZONE 'UTC')::date + 1
					   AND gr2.group_created_at BETWEEN %s.group_created_at - interval '24 hours'
					                                AND %s.group_created_at + interval '24 hours'
				)
				OR (
					SELECT COUNT(DISTINCT gs2.gh_pr_number)
					  FROM kpi_group_signature_rollups gs2
					  JOIN kpi_group_rollups gr2
					    ON gr2.report_group_id = gs2.report_group_id
					   AND gr2.is_all_platforms = true
					 WHERE gs2.has_failed_test = true
					   AND gs2.repository = %s.repository
					   AND gs2.signature_id = ls.signature_id
					   AND gs2.gh_pr_number IS NOT NULL
					   AND gs2.gh_pr_number > 0
					   AND gs2.gh_pr_number <> %s.gh_pr_number
					   AND gs2.metric_date >= ((%s.group_created_at - interval '24 hours') AT TIME ZONE 'UTC')::date - 1
					   AND gs2.metric_date <= ((%s.group_created_at + interval '24 hours') AT TIME ZONE 'UTC')::date + 1
					   AND gr2.group_created_at BETWEEN %s.group_created_at - interval '24 hours'
					                                AND %s.group_created_at + interval '24 hours'
				) >= 3
			)
		  FROM lane_sigs ls
	), false)`, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias, alias)
}

func prRedOrderByClause(sortBy string) string {
	switch sortBy {
	case SortAgeDesc:
		return "group_created_at ASC, report_group_id ASC"
	case SortPRDesc:
		return "gh_pr_number DESC, group_created_at DESC, report_group_id DESC"
	case SortLaneAsc:
		return "lane ASC, repository ASC, group_created_at DESC, report_group_id DESC"
	case SortReasonAsc:
		return "reason ASC, group_created_at DESC, report_group_id DESC"
	default: // SortCreatedDesc
		return "group_created_at DESC, report_group_id DESC"
	}
}

func stripBranchRefPrefix(b string) string {
	for _, p := range []string{"refs/heads/", "refs/tags/"} {
		if strings.HasPrefix(b, p) {
			return b[len(p):]
		}
	}
	return b
}

func buildRunURL(repository, branch, commitSHA, lane, runGroup, ghRunID, ghRunAttempt string) string {
	repoName := repository
	if i := strings.LastIndex(repository, "/"); i >= 0 && i < len(repository)-1 {
		repoName = repository[i+1:]
	}
	bSeg := strings.ReplaceAll(stripBranchRefPrefix(branch), "/", "~")
	sha := commitSHA
	if len(sha) > 7 {
		sha = sha[:7]
	}
	runName := lane
	if runGroup != "" {
		runName = runGroup
	}
	if repoName == "" || bSeg == "" || sha == "" || runName == "" {
		return "/"
	}
	u := "/reports/" +
		url.PathEscape(repoName) + "/" +
		url.PathEscape(bSeg) + "/" +
		url.PathEscape(sha) + "/" +
		url.PathEscape(runName)
	if ghRunID != "" {
		att := ghRunAttempt
		if att == "" {
			att = "1"
		}
		u += "?gh_run_id=" + url.QueryEscape(ghRunID) + "&gh_run_attempt=" + url.QueryEscape(att)
	}
	return u
}

// FalseRedHero captures the graded hero card for GET /api/v1/kpi/false-red.
type FalseRedHero struct {
	Grade                GradeResult `json:"grade"`
	FalseRedRate         *float64    `json:"false_red_rate"`
	PriorFalseRedRate    *float64    `json:"prior_false_red_rate"`
	ComparisonText       string      `json:"comparison_text"`
	DirectionLabel       string      `json:"direction_label"`
	TargetLabel          string      `json:"target_label"`
	SettledRedLanes      int         `json:"settled_red_lanes"`
	SettledFalseRedLanes int         `json:"settled_false_red_lanes"`
	UnsettledRedLanes    int         `json:"unsettled_red_lanes"`
	StillRedLanes        int         `json:"still_red_lanes"`
	Definition           string      `json:"definition"`
}

// FalseRedRepoRow breaks down settled false-red rates by repository.
type FalseRedRepoRow struct {
	Repository           string      `json:"repository"`
	DisplayName          string      `json:"display_name"`
	FalseRedRate         *float64    `json:"false_red_rate"`
	Grade                GradeResult `json:"grade"`
	SettledRedLanes      int         `json:"settled_red_lanes"`
	SettledFalseRedLanes int         `json:"settled_false_red_lanes"`
	UnsettledRedLanes    int         `json:"unsettled_red_lanes"`
	WentGreenOnRerun     int         `json:"went_green_on_rerun"`
	FailingElsewhere     int         `json:"failing_elsewhere"`
	Other                int         `json:"other"`
	ReportsHref          string      `json:"reports_href"`
}

// FalseRedAttributionCard represents one of the 3 attribution buckets with a /reports link.
type FalseRedAttributionCard struct {
	Cause       string  `json:"cause"`
	Reason      string  `json:"reason"`
	Label       string  `json:"label"`
	Description string  `json:"description"`
	Count       int     `json:"count"`
	Share       float64 `json:"share"`
	ReportsHref string  `json:"reports_href"`
}

// FalseRedTestSummary ranks tests behind settled false-red PR runs.
type FalseRedTestSummary struct {
	TestID     string `json:"test_id"`
	FullTitle  string `json:"full_title"`
	File       string `json:"file"`
	Repository string `json:"repository"`
	FalseReds  int    `json:"false_reds"`
	RunsCount  int    `json:"runs_count"`
}

// FalseRedResponse is the wire shape for GET /api/v1/kpi/false-red.
type FalseRedResponse struct {
	ComputedAt           time.Time                 `json:"computed_at"`
	Filters              FilterParams              `json:"filters"`
	FilterOptions        FilterOptions             `json:"filter_options"`
	CauseFilter          string                    `json:"cause_filter"`
	WindowDays           int                       `json:"window_days"`
	SettledAfterHours    int                       `json:"settled_after_hours"`
	IsLowerBound         bool                      `json:"is_lower_bound"`
	RateQualifier        string                    `json:"rate_qualifier"`
	SampleSize           int                       `json:"sample_size"`
	Notices              []string                  `json:"notices"`
	Hero                 FalseRedHero              `json:"hero"`
	ByRepo               []FalseRedRepoRow         `json:"by_repo"`
	Attribution          []FalseRedAttributionCard `json:"attribution"`
	ReasonMix            PRFalseRedReasonMix       `json:"reason_mix"`
	FalseReds            CursorPage[RedPRLaneRow]  `json:"false_reds"`
	TestsBehindFalseReds []FalseRedTestSummary     `json:"tests_behind_false_reds"`
	UnsettledRedLanes    int                       `json:"unsettled_red_lanes"`
	LaneCoverage         LaneCoverage              `json:"lane_coverage"`
}

type falseRedCursor struct {
	CreatedAt     time.Time `json:"c"`
	ReportGroupID string    `json:"g"`
	Dir           string    `json:"dir,omitempty"`
}

// QueryFalseRed computes GET /api/v1/kpi/false-red with graded hero, by_repo,
// 3-way attribution cards linked to /reports, keyset CursorPage, and tests behind false reds.
func (s *Store) QueryFalseRed(
	ctx context.Context,
	f FilterParams,
	causeFilter string,
	rawCursor string,
) (FalseRedResponse, error) {
	if s == nil || s.Pool == nil {
		return FalseRedResponse{}, errors.New("kpi store pool is nil")
	}
	if f.Limit <= 0 {
		f.Limit = DefaultKeysetLimit
	}
	if f.Limit > MaxKeysetLimit {
		f.Limit = MaxKeysetLimit
	}
	var notices []string
	causeFilter = SanitizeEnumParam("cause", causeFilter, "",
		[]string{CauseFlakyRerun, CauseSharedOrMain, CausePRSpecific},
		map[string]string{
			ReasonWentGreenOnRerun: CauseFlakyRerun,
			ReasonFailingElsewhere: CauseSharedOrMain,
			ReasonOther:            CausePRSpecific,
		}, &notices)

	cur, hasCur := DecodeCursorPermissive(rawCursor, func(c falseRedCursor) bool {
		_, err := uuid.Parse(c.ReportGroupID)
		return err == nil && !c.CreatedAt.IsZero() && isValidCursorDir(c.Dir)
	}, &notices)
	cursorKey := ""
	if hasCur {
		cursorKey = rawCursor
	}

	res, err := cachedQuery(ctx, s, filterCacheKey("false-red-v2", f, causeFilter+":"+cursorKey), func(ctx context.Context) (FalseRedResponse, error) {
		return s.queryFalseRedUncached(ctx, f, causeFilter, cur, hasCur)
	})
	if err != nil {
		return FalseRedResponse{}, err
	}
	res.Notices = notices
	return res, nil
}

func falseRedReportsHref(f FilterParams, repo, cause string) string {
	href := "/reports?event=pr&status=failed"
	if cause != "" {
		href += "&cause=" + url.QueryEscape(cause)
	}
	if repo != "" {
		href += "&repository=" + url.QueryEscape(repo)
	}
	if f.Lane != "" {
		href += "&lane=" + url.QueryEscape(f.Lane)
	}
	if f.Platform != "" {
		href += "&platform=" + url.QueryEscape(f.Platform)
	}
	if f.Window != "" {
		href += "&window=" + url.QueryEscape(f.Window)
	}
	return href + "&settled=1"
}

func (s *Store) queryFalseRedUncached(
	ctx context.Context,
	f FilterParams,
	causeFilter string,
	cur falseRedCursor,
	hasCur bool,
) (FalseRedResponse, error) {
	refNow := s.effectiveRefNow(f)
	settledCutoff := SettledFalseRedCutoff(refNow)
	targets := DefaultTargets()

	var notes []string
	if f.Stage != "" && f.Stage != "pr" {
		notes = append(notes, fmt.Sprintf("stage=%q filter ignored for KPI 2: pr_false_red always evaluates PR lanes (gh_pr_number > 0)", f.Stage))
	}
	// One repeatable-read snapshot for every rollup read, so a refresh committing mid-request
	// cannot make the hero and the list disagree.
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return FalseRedResponse{}, fmt.Errorf("begin false-red read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cov, err := s.queryPRLaneCoverage(ctx, tx, f, notes)
	if err != nil {
		return FalseRedResponse{}, err
	}
	curAgg, err := s.queryPRRedTotals(ctx, tx, f, f.CurFromDate, f.CurToDate, settledCutoff)
	if err != nil {
		return FalseRedResponse{}, err
	}
	priorFalseRed, priorSettledRed, err := s.queryPRFalseRedRateForDates(ctx, tx, f, f.PriorFromDate, f.PriorToDate, settledCutoff)
	if err != nil {
		return FalseRedResponse{}, err
	}
	byRepo, err := s.queryFalseRedByRepo(ctx, tx, f, settledCutoff)
	if err != nil {
		return FalseRedResponse{}, err
	}

	falseRedsPage, err := s.queryFalseRedKeysetRows(ctx, tx, f, causeFilter, cur, hasCur, refNow, settledCutoff)
	if err != nil {
		return FalseRedResponse{}, err
	}

	testsBehind, err := s.queryTestsBehindFalseReds(ctx, tx, f, settledCutoff)
	if err != nil {
		return FalseRedResponse{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return FalseRedResponse{}, fmt.Errorf("commit false-red read tx: %w", err)
	}

	curRate := pctPtr(curAgg.settledFalseRed, curAgg.settledRed)
	priorRate := pctPtr(priorFalseRed, priorSettledRed)
	target := targets[MetricPRFalseRedRate]
	grade := GradeWithCounts(MetricPRFalseRedRate, curRate, target, curAgg.settledFalseRed, curAgg.settledRed, curAgg.settledRed, priorRate, priorSettledRed, 0, "")

	mixTotal := curAgg.reasonMix.Total
	shareOf := func(n int) float64 {
		if mixTotal <= 0 {
			return 0
		}
		return float64(n) * 100.0 / float64(mixTotal)
	}
	attribution := []FalseRedAttributionCard{
		{
			Cause:       CauseFlakyRerun,
			Reason:      ReasonWentGreenOnRerun,
			Label:       "Flaky rerun",
			Description: "Same PR & commit passed on CI rerun without new commits",
			Count:       curAgg.reasonMix.WentGreenOnRerun,
			Share:       shareOf(curAgg.reasonMix.WentGreenOnRerun),
			ReportsHref: falseRedReportsHref(f, f.Repo, CauseFlakyRerun),
		},
		{
			Cause:       CauseSharedOrMain,
			Reason:      ReasonFailingElsewhere,
			Label:       "Shared / main issue",
			Description: "Every failing signature also failed on main or ≥3 other PRs within ±24h",
			Count:       curAgg.reasonMix.FailingElsewhere,
			Share:       shareOf(curAgg.reasonMix.FailingElsewhere),
			ReportsHref: falseRedReportsHref(f, f.Repo, CauseSharedOrMain),
		},
		{
			Cause:       CausePRSpecific,
			Reason:      ReasonOther,
			Label:       "PR-specific",
			Description: "Settled red lane that did not go green on rerun and does not meet the shared-failure rule",
			Count:       curAgg.reasonMix.Other,
			Share:       shareOf(curAgg.reasonMix.Other),
			ReportsHref: falseRedReportsHref(f, f.Repo, CausePRSpecific),
		},
	}

	filterOpts, optErr := s.loadFilterOptionsScopedUncached(ctx, f, FilterScopePR)
	if optErr != nil {
		filterOpts = emptyFilterOptions()
	}

	return FalseRedResponse{
		ComputedAt:        s.now(),
		Filters:           f,
		FilterOptions:     filterOpts,
		CauseFilter:       causeFilter,
		WindowDays:        f.WindowDays,
		SettledAfterHours: settledAfterHours,
		IsLowerBound:      true,
		RateQualifier:     rateQualifierAtLeast,
		SampleSize:        curAgg.settledRed,
		Notices:           []string{},
		Hero: FalseRedHero{
			Grade:                grade,
			FalseRedRate:         curRate,
			PriorFalseRedRate:    priorRate,
			ComparisonText:       FormatComparisonTextWithSamples(MetricPRFalseRedRate, curRate, curAgg.settledRed, priorRate, priorSettledRed),
			DirectionLabel:       DirectionLabelWithSamples(MetricPRFalseRedRate, curRate, curAgg.settledRed, priorRate, priorSettledRed),
			TargetLabel:          target.Label,
			SettledRedLanes:      curAgg.settledRed,
			SettledFalseRedLanes: curAgg.settledFalseRed,
			UnsettledRedLanes:    curAgg.unsettledRed,
			StillRedLanes:        curAgg.stillRed,
			Definition:           "Share of settled (>24h) red PR E2E lanes that went green on rerun of the same commit (lower bound).",
		},
		ByRepo:               byRepo,
		Attribution:          attribution,
		ReasonMix:            curAgg.reasonMix,
		FalseReds:            falseRedsPage,
		TestsBehindFalseReds: testsBehind,
		UnsettledRedLanes:    curAgg.unsettledRed,
		LaneCoverage:         cov,
	}, nil
}

func (s *Store) queryFalseRedByRepo(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	settledCutoff time.Time,
) ([]FalseRedRepoRow, error) {
	override := parseConfiguredE2ELanes(s.E2ELanes)
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	priorFromPH := b.add(f.PriorFromDate)
	priorToPH := b.add(f.PriorToDate)
	cutoffPH := b.add(settledCutoff)

	var where strings.Builder
	fmt.Fprintf(&where, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s", priorFromPH, toPH)
	where.WriteString(appendE2ELanesFilter(b, "gr", override))
	where.WriteString(b.appendCommonFilters("gr", f, false))
	where.WriteString(appendPlatformScope(b, "gr", f.Platform))

	rows, err := q.Query(ctx, `
		WITH red_lanes AS (
			SELECT
				gr.repository,
				gr.metric_date,
				(gr.group_created_at < `+cutoffPH+`) AS settled,
				`+rerunGreenExpr("gr")+` AS went_green_on_rerun,
				`+allSigsFailingElsewhereExpr("gr")+` AS all_signatures_failing_elsewhere
			  FROM kpi_group_rollups gr
			 WHERE `+where.String()+`
		)
		SELECT
			repository,
			COUNT(*) FILTER (WHERE metric_date >= `+fromPH+` AND settled)::integer AS settled_red,
			COUNT(*) FILTER (WHERE metric_date >= `+fromPH+` AND settled AND went_green_on_rerun)::integer AS settled_false_red,
			COUNT(*) FILTER (WHERE metric_date >= `+fromPH+` AND NOT settled)::integer AS unsettled_red,
			COUNT(*) FILTER (WHERE metric_date >= `+fromPH+` AND settled AND went_green_on_rerun)::integer AS went_green,
			COUNT(*) FILTER (WHERE metric_date >= `+fromPH+` AND settled AND NOT went_green_on_rerun AND all_signatures_failing_elsewhere)::integer AS failing_elsewhere,
			COUNT(*) FILTER (WHERE metric_date >= `+fromPH+` AND settled AND NOT went_green_on_rerun AND NOT all_signatures_failing_elsewhere)::integer AS other,
			COUNT(*) FILTER (WHERE metric_date <= `+priorToPH+` AND settled)::integer AS prior_settled_red,
			COUNT(*) FILTER (WHERE metric_date <= `+priorToPH+` AND settled AND went_green_on_rerun)::integer AS prior_settled_false_red
		  FROM red_lanes
		 GROUP BY repository
		 ORDER BY repository ASC
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("query false-red by repo: %w", err)
	}
	defer rows.Close()

	type scannedRepoRow struct {
		row                  FalseRedRepoRow
		priorSettledRed      int
		priorSettledFalseRed int
	}
	scanned := []scannedRepoRow{}
	for rows.Next() {
		var item scannedRepoRow
		if err := rows.Scan(
			&item.row.Repository,
			&item.row.SettledRedLanes, &item.row.SettledFalseRedLanes, &item.row.UnsettledRedLanes,
			&item.row.WentGreenOnRerun, &item.row.FailingElsewhere, &item.row.Other,
			&item.priorSettledRed, &item.priorSettledFalseRed,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan false-red by repo: %w", err)
		}
		if item.row.SettledRedLanes == 0 && item.row.UnsettledRedLanes == 0 {
			continue
		}
		scanned = append(scanned, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	targets := DefaultTargets()
	out := make([]FalseRedRepoRow, 0, len(scanned))
	for _, item := range scanned {
		r := item.row
		r.DisplayName = RepoDisplayName(r.Repository)
		r.FalseRedRate = pctPtr(r.SettledFalseRedLanes, r.SettledRedLanes)
		priorRate := pctPtr(item.priorSettledFalseRed, item.priorSettledRed)
		r.Grade = GradeWithCounts(MetricPRFalseRedRate, r.FalseRedRate, targets[MetricPRFalseRedRate], r.SettledFalseRedLanes, r.SettledRedLanes, r.SettledRedLanes, priorRate, item.priorSettledRed, 0, "")
		r.ReportsHref = falseRedReportsHref(f, r.Repository, "")
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) queryFalseRedKeysetRows(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	causeFilter string,
	cur falseRedCursor,
	hasCur bool,
	refNow, settledCutoff time.Time,
) (CursorPage[RedPRLaneRow], error) {
	override := parseConfiguredE2ELanes(s.E2ELanes)
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	cutoffPH := b.add(settledCutoff)

	var baseWhere strings.Builder
	fmt.Fprintf(&baseWhere, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s AND gr.group_created_at < %s", fromPH, toPH, cutoffPH)
	baseWhere.WriteString(appendE2ELanesFilter(b, "gr", override))
	baseWhere.WriteString(b.appendCommonFilters("gr", f, false))
	baseWhere.WriteString(appendPlatformScope(b, "gr", f.Platform))
	if causeFilter != "" {
		if pred := CauseSQLPredicate("gr", causeFilter); pred != "" {
			baseWhere.WriteString(" AND " + pred)
		}
	}

	var totalCount int
	baseArgsLen := len(b.args)
	if err := q.QueryRow(ctx, `SELECT COUNT(*)::integer FROM kpi_group_rollups gr WHERE `+baseWhere.String(), b.args...).Scan(&totalCount); err != nil {
		return CursorPage[RedPRLaneRow]{}, fmt.Errorf("count false-red keyset rows: %w", err)
	}

	var pageWhere strings.Builder
	pageWhere.WriteString(baseWhere.String())
	isPrev := hasCur && cur.Dir == cursorDirPrev
	if hasCur {
		curTimePH := b.add(cur.CreatedAt)
		curIDPH := b.add(cur.ReportGroupID)
		if isPrev {
			fmt.Fprintf(&pageWhere, " AND (gr.group_created_at > %s OR (gr.group_created_at = %s AND gr.report_group_id > %s::uuid))", curTimePH, curTimePH, curIDPH)
		} else {
			fmt.Fprintf(&pageWhere, " AND (gr.group_created_at < %s OR (gr.group_created_at = %s AND gr.report_group_id < %s::uuid))", curTimePH, curTimePH, curIDPH)
		}
	}
	limitPlusOnePH := b.add(f.Limit + 1)
	pagedCTE := `
		WITH paged_gr AS (
			SELECT gr.*
			  FROM kpi_group_rollups gr
			 WHERE ` + pageWhere.String() + `
			 ORDER BY gr.group_created_at DESC, gr.report_group_id DESC
			 LIMIT ` + limitPlusOnePH + `
		)`
	if isPrev {
		pagedCTE = `
		WITH paged_asc AS (
			SELECT gr.*
			  FROM kpi_group_rollups gr
			 WHERE ` + pageWhere.String() + `
			 ORDER BY gr.group_created_at ASC, gr.report_group_id ASC
			 LIMIT ` + limitPlusOnePH + `
		),
		paged_gr AS (
			SELECT * FROM paged_asc
		)`
	}

	rows, err := q.Query(ctx, pagedCTE+`
		SELECT
			gr.report_group_id::text,
			gr.repository,
			gr.app,
			gr.lane,
			COALESCE(rg.branch, '') AS branch,
			COALESCE(rg.run_group, '') AS run_group,
			gr.gh_pr_number,
			gr.commit_sha,
			gr.gh_run_id,
			gr.gh_run_attempt,
			NULLIF(gr.platform, '') AS platform,
			gr.framework,
			gr.has_orchestration,
			gr.orch_status,
			gr.group_created_at,
			(gr.group_created_at < `+cutoffPH+`) AS settled,
			(NOT `+rerunGreenExpr("gr")+` AND `+notGreenLaterExpr("gr")+`) AS still_red,
			`+rerunGreenExpr("gr")+` AS went_green_on_rerun,
			sa.failing_on_main,
			sa.other_prs_count,
			sa.all_signatures_failing_elsewhere,
			sa.failed_signature_count,
			gr.tests_failed,
			CASE
				WHEN `+rerunGreenExpr("gr")+` THEN '`+ReasonWentGreenOnRerun+`'
				WHEN sa.all_signatures_failing_elsewhere THEN '`+ReasonFailingElsewhere+`'
				ELSE '`+ReasonOther+`'
			END AS reason
		  FROM paged_gr gr
		  JOIN report_groups rg ON rg.id = gr.report_group_id
		  LEFT JOIN LATERAL (
		      WITH lane_sigs AS (
		          SELECT DISTINCT gs.signature_id
		            FROM kpi_group_signature_rollups gs
		           WHERE gs.report_group_id = gr.report_group_id
		             AND gs.has_failed_test = true
		             AND (gr.is_all_platforms OR gs.platform = gr.platform)
		      ),
		      sig_checks AS (
		          SELECT
		              ls.signature_id,
		              EXISTS (
		                  SELECT 1
		                    FROM kpi_group_signature_rollups gs2
		                    JOIN kpi_group_rollups gr2
		                      ON gr2.report_group_id = gs2.report_group_id
		                     AND gr2.is_all_platforms = true
		                   WHERE gs2.has_failed_test = true
		                     AND gs2.repository = gr.repository
		                     AND gs2.signature_id = ls.signature_id
		                     AND gs2.stage = 'main'
		                     AND gs2.metric_date >= ((gr.group_created_at - interval '24 hours') AT TIME ZONE 'UTC')::date - 1
		                     AND gs2.metric_date <= ((gr.group_created_at + interval '24 hours') AT TIME ZONE 'UTC')::date + 1
		                     AND gr2.group_created_at BETWEEN gr.group_created_at - interval '24 hours'
		                                                  AND gr.group_created_at + interval '24 hours'
		              ) AS on_main_24h,
		              (
		                  SELECT COUNT(DISTINCT gs2.gh_pr_number)::integer
		                    FROM kpi_group_signature_rollups gs2
		                    JOIN kpi_group_rollups gr2
		                      ON gr2.report_group_id = gs2.report_group_id
		                     AND gr2.is_all_platforms = true
		                   WHERE gs2.has_failed_test = true
		                     AND gs2.repository = gr.repository
		                     AND gs2.signature_id = ls.signature_id
		                     AND gs2.gh_pr_number IS NOT NULL
		                     AND gs2.gh_pr_number > 0
		                     AND gs2.gh_pr_number <> gr.gh_pr_number
		                     AND gs2.metric_date >= ((gr.group_created_at - interval '24 hours') AT TIME ZONE 'UTC')::date - 1
		                     AND gs2.metric_date <= ((gr.group_created_at + interval '24 hours') AT TIME ZONE 'UTC')::date + 1
		                     AND gr2.group_created_at BETWEEN gr.group_created_at - interval '24 hours'
		                                                  AND gr.group_created_at + interval '24 hours'
		              ) AS other_prs_24h
		            FROM lane_sigs ls
		      )
		      SELECT
		          COUNT(*)::integer AS failed_signature_count,
		          COALESCE(BOOL_OR(sc.on_main_24h), false) AS failing_on_main,
		          (
		              SELECT COUNT(DISTINCT gs2.gh_pr_number)::integer
		                FROM lane_sigs ls
		                JOIN kpi_group_signature_rollups gs2
		                  ON gs2.has_failed_test = true
		                 AND gs2.repository = gr.repository
		                 AND gs2.signature_id = ls.signature_id
		                 AND gs2.gh_pr_number IS NOT NULL
		                 AND gs2.gh_pr_number > 0
		                 AND gs2.gh_pr_number <> gr.gh_pr_number
		                 AND gs2.metric_date >= ((gr.group_created_at - interval '24 hours') AT TIME ZONE 'UTC')::date - 1
		                 AND gs2.metric_date <= ((gr.group_created_at + interval '24 hours') AT TIME ZONE 'UTC')::date + 1
		                JOIN kpi_group_rollups gr2
		                  ON gr2.report_group_id = gs2.report_group_id
		                 AND gr2.is_all_platforms = true
		               WHERE gr2.group_created_at BETWEEN gr.group_created_at - interval '24 hours'
		                                            AND gr.group_created_at + interval '24 hours'
		          ) AS other_prs_count,
		          COALESCE(COUNT(*) > 0 AND BOOL_AND(sc.on_main_24h OR sc.other_prs_24h >= 3), false) AS all_signatures_failing_elsewhere
		        FROM sig_checks sc
		  ) sa ON true
		 ORDER BY gr.group_created_at DESC, gr.report_group_id DESC
	`, b.args...)
	if err != nil {
		return CursorPage[RedPRLaneRow]{}, fmt.Errorf("query false-red keyset rows: %w", err)
	}
	defer rows.Close()

	items := []RedPRLaneRow{}
	for rows.Next() {
		var r RedPRLaneRow
		var rawBranch, runGroup string
		if err := rows.Scan(
			&r.ReportGroupID, &r.Repository, &r.App, &r.Lane,
			&rawBranch, &runGroup,
			&r.GHPRNumber, &r.CommitSHA, &r.GHRunID, &r.GHRunAttempt,
			&r.Platform, &r.Framework, &r.HasOrchestration, &r.OrchStatus,
			&r.CreatedAt, &r.Settled, &r.StillRed, &r.WentGreenOnRerun,
			&r.FailingOnMain, &r.OtherPRsCount, &r.AllSignaturesFailingElsewhere,
			&r.FailedSignatureCount, &r.TestsFailed, &r.Reason,
		); err != nil {
			return CursorPage[RedPRLaneRow]{}, fmt.Errorf("scan false-red keyset row: %w", err)
		}
		r.Branch = stripBranchRefPrefix(rawBranch)
		age := int64(refNow.Sub(r.CreatedAt).Seconds())
		if age < 0 {
			age = 0
		}
		r.AgeSeconds = age
		r.Cause = reasonToCause(r.Reason)
		r.RunURL = buildRunURL(r.Repository, rawBranch, r.CommitSHA, r.Lane, runGroup, r.GHRunID, r.GHRunAttempt)
		items = append(items, r)
	}
	if err := rows.Err(); err != nil {
		return CursorPage[RedPRLaneRow]{}, err
	}

	var hasNext, hasPrev bool
	if isPrev {
		if len(items) > f.Limit {
			hasPrev = true
			items = items[len(items)-f.Limit:]
		}
		if len(items) > 0 {
			last := items[len(items)-1]
			nextArgs := append(append([]any{}, b.args[:baseArgsLen]...), last.CreatedAt, last.ReportGroupID)
			n1 := fmt.Sprintf("$%d", baseArgsLen+1)
			n2 := fmt.Sprintf("$%d", baseArgsLen+2)
			if err := q.QueryRow(ctx,
				`SELECT EXISTS (SELECT 1 FROM kpi_group_rollups gr WHERE `+baseWhere.String()+
					` AND (gr.group_created_at < `+n1+` OR (gr.group_created_at = `+n1+` AND gr.report_group_id < `+n2+`::uuid)))`,
				nextArgs...,
			).Scan(&hasNext); err != nil {
				return CursorPage[RedPRLaneRow]{}, fmt.Errorf("false red next cursor check: %w", err)
			}
		}
	} else {
		hasNext = len(items) > f.Limit
		if hasNext {
			items = items[:f.Limit]
		}
		if hasCur && len(items) > 0 {
			first := items[0]
			prevArgs := append(append([]any{}, b.args[:baseArgsLen]...), first.CreatedAt, first.ReportGroupID)
			p1 := fmt.Sprintf("$%d", baseArgsLen+1)
			p2 := fmt.Sprintf("$%d", baseArgsLen+2)
			if err := q.QueryRow(ctx,
				`SELECT EXISTS (SELECT 1 FROM kpi_group_rollups gr WHERE `+baseWhere.String()+
					` AND (gr.group_created_at > `+p1+` OR (gr.group_created_at = `+p1+` AND gr.report_group_id > `+p2+`::uuid)))`,
				prevArgs...,
			).Scan(&hasPrev); err != nil {
				return CursorPage[RedPRLaneRow]{}, fmt.Errorf("false red prev cursor check: %w", err)
			}
		}
	}

	if len(items) > 0 {
		if err := s.enrichFalseRedGroupTests(ctx, q, items); err != nil {
			return CursorPage[RedPRLaneRow]{}, fmt.Errorf("enrich false red group tests: %w", err)
		}
	}

	var nextCur, prevCur *string
	if hasNext && len(items) > 0 {
		last := items[len(items)-1]
		if tok, err := EncodeCursor(falseRedCursor{CreatedAt: last.CreatedAt, ReportGroupID: last.ReportGroupID}); err == nil {
			nextCur = &tok
		} else {
			hasNext = false
		}
	}
	if hasPrev && len(items) > 0 {
		first := items[0]
		if tok, err := EncodeCursor(falseRedCursor{CreatedAt: first.CreatedAt, ReportGroupID: first.ReportGroupID, Dir: cursorDirPrev}); err == nil {
			prevCur = &tok
		}
	}

	return CursorPage[RedPRLaneRow]{
		Items:      items,
		NextCursor: nextCur,
		PrevCursor: prevCur,
		HasNext:    hasNext,
		TotalCount: totalCount,
	}, nil
}

func (s *Store) enrichFalseRedGroupTests(ctx context.Context, q dbQuerier, items []RedPRLaneRow) error {
	groupIDs := make([]uuid.UUID, 0, len(items))
	platforms := make([]string, 0, len(items))
	for _, item := range items {
		if id, err := uuid.Parse(item.ReportGroupID); err == nil {
			groupIDs = append(groupIDs, id)
			plat := ""
			if item.Platform != nil {
				plat = *item.Platform
			}
			platforms = append(platforms, plat)
		}
	}
	if len(groupIDs) == 0 {
		return nil
	}

	rows, err := q.Query(ctx, `
		WITH req AS (
			SELECT DISTINCT group_id, platform
			  FROM UNNEST($1::uuid[], $2::text[]) AS r(group_id, platform)
		),
		group_tests AS (
			SELECT DISTINCT req.group_id, req.platform, tid
			  FROM req
			  JOIN kpi_group_signature_rollups gs
			    ON gs.report_group_id = req.group_id
			 CROSS JOIN LATERAL UNNEST(gs.affected_test_ids) AS tid
			 WHERE gs.has_failed_test = true
			   AND (req.platform = '' OR gs.platform = req.platform)
		)
		SELECT gt.group_id::text, gt.platform, t.id::text, t.full_title, t.file
		  FROM group_tests gt
		  JOIN tests t ON t.id = gt.tid
		 ORDER BY t.full_title ASC
	`, groupIDs, platforms)
	if err != nil {
		return err
	}
	defer rows.Close()

	type groupPlatKey struct {
		gid  string
		plat string
	}
	byGroup := map[groupPlatKey][]FalseRedTestRef{}
	for rows.Next() {
		var gid, plat string
		var ref FalseRedTestRef
		if err := rows.Scan(&gid, &plat, &ref.TestID, &ref.FullTitle, &ref.File); err != nil {
			return err
		}
		k := groupPlatKey{gid: gid, plat: plat}
		if len(byGroup[k]) < 5 {
			byGroup[k] = append(byGroup[k], ref)
		}
	}
	for i := range items {
		plat := ""
		if items[i].Platform != nil {
			plat = *items[i].Platform
		}
		items[i].FlakyTests = byGroup[groupPlatKey{gid: items[i].ReportGroupID, plat: plat}]
	}
	return rows.Err()
}

func (s *Store) queryTestsBehindFalseReds(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	settledCutoff time.Time,
) ([]FalseRedTestSummary, error) {
	override := parseConfiguredE2ELanes(s.E2ELanes)
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	cutoffPH := b.add(settledCutoff)

	var where strings.Builder
	fmt.Fprintf(&where, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s AND gr.group_created_at < %s", fromPH, toPH, cutoffPH)
	where.WriteString(appendE2ELanesFilter(b, "gr", override))
	where.WriteString(b.appendCommonFilters("gr", f, false))
	where.WriteString(appendPlatformScope(b, "gr", f.Platform))

	rows, err := q.Query(ctx, `
		WITH false_red_groups AS (
			SELECT gr.report_group_id, gr.repository, gr.is_all_platforms, gr.platform
			  FROM kpi_group_rollups gr
			 WHERE `+where.String()+`
			   AND `+rerunGreenExpr("gr")+`
		),
		test_hits AS (
			SELECT
				tid AS test_id,
				COUNT(DISTINCT fr.report_group_id)::integer AS false_reds
			  FROM false_red_groups fr
			  JOIN kpi_group_signature_rollups gs
			    ON gs.report_group_id = fr.report_group_id
			   AND gs.has_failed_test = true
			   AND (fr.is_all_platforms OR gs.platform = fr.platform)
			 CROSS JOIN LATERAL UNNEST(gs.affected_test_ids) AS tid
			 GROUP BY tid
		)
		SELECT
			t.id::text,
			t.full_title,
			t.file,
			t.repository,
			th.false_reds,
			COALESCE((
				SELECT SUM(e.run_count)::integer
				  FROM kpi_daily_test_executions e
				 WHERE e.test_id = t.id
				   AND e.metric_date >= `+fromPH+`
				   AND e.metric_date <= `+toPH+`
			), 0)::integer AS runs_count
		  FROM test_hits th
		  JOIN tests t ON t.id = th.test_id
		 ORDER BY th.false_reds DESC, runs_count DESC, t.full_title ASC
		 LIMIT 10
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("query tests behind false reds: %w", err)
	}
	defer rows.Close()

	out := []FalseRedTestSummary{}
	for rows.Next() {
		var item FalseRedTestSummary
		if err := rows.Scan(&item.TestID, &item.FullTitle, &item.File, &item.Repository, &item.FalseReds, &item.RunsCount); err != nil {
			return nil, fmt.Errorf("scan test behind false reds: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func appendGroupIDParam(rawURL, groupID string) string {
	if rawURL == "" || rawURL == "/" || groupID == "" {
		return rawURL
	}
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	return rawURL + sep + "gid=" + url.QueryEscape(groupID)
}
