package kpi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
)

// Metric identifiers for KPI target configuration and grading.
const (
	MetricMainPassRate     = "main_pass_rate"
	MetricFirstTryTestRate = "first_try_test_rate"
	MetricPRFalseRedRate   = "pr_false_red_rate"
	MetricFlakyTestRate    = "flaky_test_rate"
	MetricPRRunTimeP50Ms   = "pr_run_time_p50_ms"
)

// Target comparison directions.
const (
	DirectionGTE = "gte"
	DirectionLTE = "lte"
)

// Target measurement units.
const (
	UnitPercent = "percent"
	UnitMs      = "ms"
)

// DefaultTargetLabel is the default UI/API provenance label for Section 2.3 targets.
const DefaultTargetLabel = "Proposed target"

// TargetSpec defines a threshold target for a single KPI metric, optionally scoped to a repository.
type TargetSpec struct {
	Metric        string    `json:"metric"`
	Repository    string    `json:"repository"`
	Direction     string    `json:"direction"`
	Threshold     float64   `json:"threshold"`
	Unit          string    `json:"unit"`
	MinSampleSize int       `json:"min_sample_size"`
	Label         string    `json:"label"`
	EffectiveFrom time.Time `json:"effective_from"`
}

type targetSpecWire struct {
	Metric        string  `json:"metric"`
	Repository    string  `json:"repository"`
	Direction     string  `json:"direction"`
	Threshold     float64 `json:"threshold"`
	Unit          string  `json:"unit"`
	MinSampleSize int     `json:"min_sample_size"`
	Label         string  `json:"label"`
	EffectiveFrom string  `json:"effective_from"`
}

// MarshalJSON formats EffectiveFrom as a YYYY-MM-DD UTC date string.
func (t TargetSpec) MarshalJSON() ([]byte, error) {
	eff := ""
	if !t.EffectiveFrom.IsZero() {
		eff = t.EffectiveFrom.UTC().Format("2006-01-02")
	}
	return json.Marshal(targetSpecWire{
		Metric:        t.Metric,
		Repository:    t.Repository,
		Direction:     t.Direction,
		Threshold:     t.Threshold,
		Unit:          t.Unit,
		MinSampleSize: t.MinSampleSize,
		Label:         t.Label,
		EffectiveFrom: eff,
	})
}

// UnmarshalJSON parses EffectiveFrom from YYYY-MM-DD (or RFC3339 fallback).
func (t *TargetSpec) UnmarshalJSON(data []byte) error {
	var w targetSpecWire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	var eff time.Time
	if raw := strings.TrimSpace(w.EffectiveFrom); raw != "" {
		parsed, err := time.Parse("2006-01-02", raw)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, raw)
			if err != nil {
				return fmt.Errorf("parse effective_from %q: %w", w.EffectiveFrom, err)
			}
		}
		eff = utcDate(parsed)
	}
	*t = TargetSpec{
		Metric:        w.Metric,
		Repository:    w.Repository,
		Direction:     w.Direction,
		Threshold:     w.Threshold,
		Unit:          w.Unit,
		MinSampleSize: w.MinSampleSize,
		Label:         w.Label,
		EffectiveFrom: eff,
	}
	return nil
}

var defaultTargetEffectiveFrom = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// DefaultTargets returns a fresh copy of the Section 2.3 proposed KPI targets.
func DefaultTargets() map[string]TargetSpec {
	return map[string]TargetSpec{
		MetricMainPassRate: {
			Metric:        MetricMainPassRate,
			Direction:     DirectionGTE,
			Threshold:     95.0,
			Unit:          UnitPercent,
			MinSampleSize: DefaultMinSampleSize,
			Label:         DefaultTargetLabel,
			EffectiveFrom: defaultTargetEffectiveFrom,
		},
		MetricFirstTryTestRate: {
			Metric:        MetricFirstTryTestRate,
			Direction:     DirectionGTE,
			Threshold:     99.0,
			Unit:          UnitPercent,
			MinSampleSize: DefaultMinSampleSize,
			Label:         DefaultTargetLabel,
			EffectiveFrom: defaultTargetEffectiveFrom,
		},
		MetricPRFalseRedRate: {
			Metric:        MetricPRFalseRedRate,
			Direction:     DirectionLTE,
			Threshold:     5.0,
			Unit:          UnitPercent,
			MinSampleSize: DefaultMinSampleSize,
			Label:         DefaultTargetLabel,
			EffectiveFrom: defaultTargetEffectiveFrom,
		},
		MetricFlakyTestRate: {
			Metric:        MetricFlakyTestRate,
			Direction:     DirectionLTE,
			Threshold:     1.5,
			Unit:          UnitPercent,
			MinSampleSize: DefaultMinSampleSize,
			Label:         DefaultTargetLabel,
			EffectiveFrom: defaultTargetEffectiveFrom,
		},
		MetricPRRunTimeP50Ms: {
			Metric:        MetricPRRunTimeP50Ms,
			Direction:     DirectionLTE,
			Threshold:     900_000.0, // 15 minutes
			Unit:          UnitMs,
			MinSampleSize: DefaultMinSampleSize,
			Label:         DefaultTargetLabel,
			EffectiveFrom: defaultTargetEffectiveFrom,
		},
	}
}

// ResolveTargets loads effective KPI targets from kpi_targets for repo at asOf,
// giving per-repository overrides precedence over global defaults (repository = ”)
// and falling back to DefaultTargets() for any metric without a matching DB row.
func (s *Store) ResolveTargets(ctx context.Context, repo string, asOf time.Time) (map[string]TargetSpec, error) {
	if s == nil || s.Pool == nil {
		return nil, errors.New("kpi store pool is nil")
	}
	normRepo := authapi.NormalizeRepository(repo)
	if normRepo != "" && !IsValidRepoSlug(normRepo) {
		normRepo = ""
	}
	if asOf.IsZero() {
		asOf = s.now()
	}
	asOfDate := utcDate(asOf)
	key := fmt.Sprintf("targets:%q:%s", strings.ToLower(normRepo), asOfDate.Format("2006-01-02"))
	compute := func(ctx context.Context) (map[string]TargetSpec, error) {
		return s.queryTargetsUncached(ctx, normRepo, asOfDate)
	}
	var (
		res map[string]TargetSpec
		err error
	)
	if held, _ := ctx.Value(bulkheadHeldKey{store: s}).(bool); held {
		res, err = cachedQueryNoBulkhead(ctx, s, key, compute)
	} else {
		if ctx.Err() == nil {
			if cache := s.getCache(); cache != nil {
				if raw, ok := cache.getCached(key); ok {
					return maps.Clone(raw.(map[string]TargetSpec)), nil
				}
			}
		}
		var raw any
		raw, err = s.withBulkhead(ctx, func(bCtx context.Context) (any, error) {
			return cachedQueryNoBulkhead(bCtx, s, key, compute)
		})
		if err == nil {
			res = raw.(map[string]TargetSpec)
		}
	}
	if err != nil {
		return nil, err
	}
	return maps.Clone(res), nil
}

func (s *Store) queryTargetsUncached(ctx context.Context, normRepo string, asOfDate time.Time) (map[string]TargetSpec, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT DISTINCT ON (metric)
		       metric, repository, direction, threshold, unit, min_sample_size, label, effective_from
		  FROM kpi_targets
		 WHERE effective_from <= $1
		   AND threshold <> 'NaN'::double precision
		   AND threshold > '-Infinity'::double precision
		   AND threshold < 'Infinity'::double precision
		   AND (
		       repository = ''
		       OR lower(repository) = lower($2)
		       OR ($2 <> '' AND position('/' in $2) = 0 AND lower(split_part(repository, '/', 2)) = lower($2))
		   )
		 ORDER BY
		       metric,
		       (repository <> '') DESC,
		       (lower(repository) = lower($2)) DESC,
		       effective_from DESC,
		       updated_at DESC,
		       id DESC
	`, asOfDate, normRepo)
	if err != nil {
		return nil, fmt.Errorf("query kpi_targets: %w", err)
	}
	defer rows.Close()

	var loaded []TargetSpec
	for rows.Next() {
		var t TargetSpec
		if err := rows.Scan(
			&t.Metric, &t.Repository, &t.Direction, &t.Threshold,
			&t.Unit, &t.MinSampleSize, &t.Label, &t.EffectiveFrom,
		); err != nil {
			return nil, fmt.Errorf("scan kpi_target: %w", err)
		}
		if math.IsNaN(t.Threshold) || math.IsInf(t.Threshold, 0) {
			continue
		}
		t.EffectiveFrom = utcDate(t.EffectiveFrom)
		loaded = append(loaded, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return mergeTargets(loaded, normRepo, asOfDate), nil
}

// mergeTargets resolves candidate target rows for repo as of asOf over DefaultTargets().
// Per-repository overrides take precedence over global defaults (Repository == ""), and
// later EffectiveFrom dates (<= asOfDate) override earlier ones.
func mergeTargets(rows []TargetSpec, repo string, asOf time.Time) map[string]TargetSpec {
	out := DefaultTargets()
	normRepo := authapi.NormalizeRepository(repo)
	if normRepo != "" && !IsValidRepoSlug(normRepo) {
		normRepo = ""
	}
	asOfDate := utcDate(asOf)

	type winner struct {
		spec TargetSpec
		rank int // 2 = exact repo, 1 = short repo match, 0 = global
	}
	best := make(map[string]winner, len(out))

	for _, row := range rows {
		if math.IsNaN(row.Threshold) || math.IsInf(row.Threshold, 0) {
			continue
		}
		eff := utcDate(row.EffectiveFrom)
		if eff.After(asOfDate) {
			continue
		}
		var rank int
		switch {
		case row.Repository == "":
			rank = 0
		case normRepo != "" && strings.EqualFold(row.Repository, normRepo):
			rank = 2
		case normRepo != "" && !strings.Contains(normRepo, "/") && strings.EqualFold(shortRepoSlug(row.Repository), normRepo):
			rank = 1
		default:
			continue
		}
		row.EffectiveFrom = eff
		if row.Label == "" {
			row.Label = DefaultTargetLabel
		}
		cur, exists := best[row.Metric]
		if !exists || rank > cur.rank || (rank == cur.rank && !eff.Before(cur.spec.EffectiveFrom)) {
			best[row.Metric] = winner{spec: row, rank: rank}
		}
	}

	for metric, w := range best {
		out[metric] = w.spec
	}
	return out
}

func shortRepoSlug(repo string) string {
	if _, after, ok := strings.Cut(repo, "/"); ok {
		return after
	}
	return repo
}

const (
	repoMattermost       = "mattermost/mattermost"
	repoMattermostMobile = "mattermost/mattermost-mobile"
	repoDesktop          = "mattermost/desktop"
	slugMattermost       = "mattermost"
	slugMattermostMobile = "mattermost-mobile"
)

// RepoDisplayName returns the human-friendly repository display label.
func RepoDisplayName(repo string) string {
	switch strings.ToLower(strings.TrimSpace(repo)) {
	case repoMattermost, slugMattermost:
		return "Web & Server"
	case repoMattermostMobile, slugMattermostMobile, "mobile":
		return "Mobile"
	case repoDesktop, "desktop":
		return "Desktop"
	default:
		if s := shortRepoSlug(strings.TrimSpace(repo)); s != "" {
			return s
		}
		return repo
	}
}

// ResolveCanonicalRepo resolves an owner/repo or short slug (e.g., "mobile", "mattermost", "desktop")
// against apps and kpi_daily_lane_metrics. Returns ErrNotFound when no matching repository exists.
func ResolveCanonicalRepo(ctx context.Context, q dbQuerier, repoSlug string) (string, error) {
	if q == nil {
		return "", errors.New("resolve canonical repo: nil querier")
	}
	norm := authapi.NormalizeRepository(repoSlug)
	if !IsValidRepoSlug(norm) {
		return "", ErrNotFound
	}
	// Handle friendly short alias "mobile" -> "mattermost/mattermost-mobile" when present.
	candidates := []string{norm}
	aliasRepo := ""
	if strings.EqualFold(norm, "mobile") {
		candidates = append(candidates, repoMattermostMobile, slugMattermostMobile)
		aliasRepo = repoMattermostMobile
	}

	var canonical string
	err := q.QueryRow(ctx, `
		WITH matches AS (
			SELECT repository, 1 AS prio
			  FROM apps
			 WHERE lower(repository) = ANY($1)
			    OR (position('/' in repository) > 0 AND lower(split_part(repository, '/', 2)) = ANY($1))
			    OR lower(app) = ANY($1)
			UNION ALL
			SELECT repository, 2 AS prio
			  FROM kpi_daily_lane_metrics
			 WHERE is_all_platforms = true
			   AND (
			       lower(repository) = ANY($1)
			       OR (position('/' in repository) > 0 AND lower(split_part(repository, '/', 2)) = ANY($1))
			       OR lower(app) = ANY($1)
			   )
			UNION ALL
			SELECT repository, 3 AS prio
			  FROM kpi_group_rollups
			 WHERE is_all_platforms = true
			   AND (
			       lower(repository) = ANY($1)
			       OR (position('/' in repository) > 0 AND lower(split_part(repository, '/', 2)) = ANY($1))
			       OR lower(app) = ANY($1)
			   )
		)
		SELECT repository
		  FROM matches
		 ORDER BY prio ASC, (lower(repository) = $2) DESC, ($3 <> '' AND lower(repository) = $3) DESC, repository ASC
		 LIMIT 1
	`, lowerSlice(candidates), strings.ToLower(norm), strings.ToLower(aliasRepo)).Scan(&canonical)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("resolve canonical repo: %w", err)
	}
	return canonical, nil
}

// ValidateRepoFilter verifies f.Repo against known canonical repositories in Postgres,
// resetting f.Repo to "" and appending a fallback notice when unrecognized.
// Transient DB errors are not cached and leave f.Repo intact.
func (s *Store) ValidateRepoFilter(ctx context.Context, f *FilterParams, notices *[]string) {
	if s == nil || s.Pool == nil {
		return
	}
	s.validateRepoFilter(ctx, s.Pool, f, notices)
}

func (s *Store) validateRepoFilter(ctx context.Context, q dbQuerier, f *FilterParams, notices *[]string) {
	if s == nil || q == nil || f == nil || f.Repo == "" {
		return
	}
	raw := f.Repo
	if !IsValidRepoSlug(raw) {
		AppendNoticeUnique(notices, "invalid repo parameter; cleared")
		f.Repo = ""
		return
	}
	canon, err := cachedQuery(ctx, s, "canon-repo:"+strings.ToLower(strings.TrimSpace(raw)), func(ctx context.Context) (string, error) {
		c, rErr := ResolveCanonicalRepo(ctx, q, raw)
		if rErr != nil {
			if errors.Is(rErr, ErrNotFound) {
				return "", nil
			}
			return "", rErr
		}
		return c, nil
	})
	if err != nil {
		return
	}
	if canon == "" {
		AppendNoticeUnique(notices, fmt.Sprintf("unknown repo %q; cleared", raw))
		f.Repo = ""
		return
	}
	f.Repo = canon
}

func lowerSlice(in []string) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = strings.ToLower(v)
	}
	return out
}

func utcDate(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}
