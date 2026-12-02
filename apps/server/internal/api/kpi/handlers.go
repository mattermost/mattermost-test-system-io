// Package kpi serves /api/v1/kpi* endpoints for pre-aggregated CI health metrics.
package kpi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const kpiQueryTimeout = 10 * time.Second

// Handlers bundles HTTP handlers for /api/v1/kpi*.
type Handlers struct {
	Store  *kpi.Store
	Logger *slog.Logger
}

// Overview serves GET /api/v1/kpi/overview.
func (h *Handlers) Overview(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, q := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow:    kpi.Window30d,
		DefaultSort:      kpi.SortLaneAsc,
		AllowedSorts:     []string{kpi.SortLaneAsc, kpi.SortPassRateAsc, kpi.SortPassRateDesc, kpi.SortDurationDesc, kpi.SortDurationAsc},
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
	})
	metric := q.Get("metric")

	resp, err := h.Store.QueryOverview(ctx, sq.Filters, metric)
	if err != nil {
		h.handleKPIError(w, r, "overview", sq.Filters, metric, err)
		return
	}
	resp.Notices = mergeNotices(sq.Notices, resp.Notices)
	h.logDegradedPanels(r, "overview", sq.Filters, resp.HighlightedMetric,
		panelErrEntry{"cards", resp.Cards.Error},
		panelErrEntry{"weekly_trends", resp.WeeklyTrends.Error},
		panelErrEntry{"mom_table", resp.MoMTable.Error},
		panelErrEntry{"scorecard", resp.Scorecard.Error},
		panelErrEntry{"top_failures", resp.TopFailures.Error},
		panelErrEntry{"top_flaky", resp.TopFlaky.Error},
		panelErrEntry{"triage_summary", resp.TriageSummary.Error},
	)
	WriteJSONWithETag(w, r, h.httpCacheTTL(), resp, resp.Degraded)
}

// MetricDetail serves GET /api/v1/kpi/metrics/{metric}.
func (h *Handlers) MetricDetail(w http.ResponseWriter, r *http.Request) {
	h.serveMetricDetail(w, r, strings.TrimSpace(chi.URLParam(r, "metric")))
}

// MetricDetailAlias returns a handler bound to a fixed metric slug (e.g. /api/v1/kpi/main-pass).
func (h *Handlers) MetricDetailAlias(metricSlug string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.serveMetricDetail(w, r, metricSlug)
	}
}

func (h *Handlers) serveMetricDetail(w http.ResponseWriter, r *http.Request, metricSlug string) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	canonMetric, _, ok := kpi.ResolveMetricSlug(metricSlug)
	if !ok {
		api.WriteError(w, r, api.ErrNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, _ := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow:    kpi.Window30d,
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
	})

	resp, err := h.Store.QueryMetricDetail(ctx, metricSlug, sq.Filters)
	if err != nil {
		h.handleKPIError(w, r, "metric_detail", sq.Filters, canonMetric, err)
		return
	}
	resp.Notices = mergeNotices(sq.Notices, resp.Notices)
	h.logDegradedPanels(r, "metric_detail", sq.Filters, canonMetric,
		panelErrEntry{"hero", resp.Hero.Error},
		panelErrEntry{"weekly_trend", resp.WeeklyTrend.Error},
		panelErrEntry{"failure_share_by_repo", resp.FailureShareByRepo.Error},
		panelErrEntry{"lanes", resp.Lanes.Error},
		panelErrEntry{"top_reasons", resp.TopReasons.Error},
		panelErrEntry{"failed_runs", resp.FailedRuns.Error},
	)
	WriteJSONWithETag(w, r, h.httpCacheTTL(), resp, resp.Degraded)
}

// RepoDetail serves GET /api/v1/kpi/repos/{repo} and GET /api/v1/kpi/repos/{owner}/{repo}.
func (h *Handlers) RepoDetail(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	owner := strings.TrimSpace(unescapePathParam(chi.URLParam(r, "owner")))
	repo := strings.TrimSpace(unescapePathParam(chi.URLParam(r, "repo")))
	if owner != "" && repo != "" {
		repo = owner + "/" + repo
	}
	if repo == "" {
		api.WriteError(w, r, api.ErrNotFound)
		return
	}
	sq, _ := kpi.ParseKPIEndpointQuery(rawQueryString(r), h.Store.NowTime(), kpi.AllowlistOptions{
		DefaultWindow:    kpi.Window30d,
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
	})
	if kpi.IsValidRepoSlug(repo) {
		sq.Filters.Repo = repo
	} else {
		sq.Filters.Repo = ""
	}

	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	resp, err := h.Store.QueryRepoDetail(ctx, repo, sq.Filters)
	if err != nil {
		h.handleKPIError(w, r, "repo_detail", sq.Filters, "", err)
		return
	}
	resp.Notices = mergeNotices(sq.Notices, resp.Notices)
	h.logDegradedPanels(r, "repo_detail", resp.Filters, "",
		panelErrEntry{"header", resp.Header.Error},
		panelErrEntry{"tiles", resp.Tiles.Error},
		panelErrEntry{"weekly_trends", resp.WeeklyTrends.Error},
		panelErrEntry{"platform_comparison", resp.PlatformComparison.Error},
		panelErrEntry{"lanes", resp.Lanes.Error},
		panelErrEntry{"top_failures", resp.TopFailures.Error},
		panelErrEntry{"top_flaky", resp.TopFlaky.Error},
	)
	WriteJSONWithETag(w, r, h.httpCacheTTL(), resp, resp.Degraded)
}

// Summary serves GET /api/v1/kpi/summary.
func (h *Handlers) Summary(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, _ := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow:    kpi.Window30d,
		DefaultSort:      kpi.SortLaneAsc,
		AllowedSorts:     []string{kpi.SortLaneAsc, kpi.SortPassRateAsc, kpi.SortPassRateDesc, kpi.SortDurationDesc, kpi.SortDurationAsc},
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
	})

	resp, err := h.Store.QuerySummary(ctx, sq.Filters)
	if err != nil {
		h.handleKPIError(w, r, "summary", sq.Filters, "", err)
		return
	}
	resp.Notices = sq.Notices
	h.writeCachedJSON(w, r, resp)
}

// Flaky serves GET /api/v1/kpi/flaky.
func (h *Handlers) Flaky(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, q := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow: kpi.Window14d,
		DefaultSort:   kpi.SortImpactDesc,
		AllowedSorts: []string{
			kpi.SortImpactDesc, kpi.SortFlakyCommitsDesc, kpi.SortFlakeRateDesc,
			kpi.SortTotalRunsDesc, kpi.SortLastFlakyDesc, kpi.SortNameAsc,
		},
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
		WithPagination:   true,
	})

	resp, err := h.Store.QueryFlakyIndex(ctx, sq.Filters, q.Get("state"), q.Get("q"), sq.Cursor)
	if err != nil {
		h.handleKPIError(w, r, "flaky", sq.Filters, kpi.MetricFlakyTestRate, err)
		return
	}
	resp.Notices = mergeNotices(sq.Notices, resp.Notices)
	h.writeCachedJSON(w, r, resp)
}

// TestDetail serves GET /api/v1/kpi/tests/{id}.
func (h *Handlers) TestDetail(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	testID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		api.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "invalid test id")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, _ := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow:    kpi.Window30d,
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
	})

	resp, err := h.Store.QueryTestDetail(ctx, testID, sq.Filters)
	if err != nil {
		h.handleKPIError(w, r, "test_detail", sq.Filters, kpi.MetricFlakyTestRate, err)
		return
	}
	resp.Notices = mergeNotices(sq.Notices, resp.Notices)
	h.writeCachedJSON(w, r, resp)
}

// Triage serves GET /api/v1/kpi/triage.
func (h *Handlers) Triage(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, q := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow:    kpi.Window30d,
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
		WithPagination:   true,
	})

	resp, err := h.Store.QueryTriageIndex(ctx, sq.Filters, q.Get("verdict"), sq.Cursor)
	if err != nil {
		h.handleKPIError(w, r, "triage", sq.Filters, "", err)
		return
	}
	resp.Notices = mergeNotices(sq.Notices, resp.Notices)
	h.writeCachedJSON(w, r, resp)
}

// TriageDetail serves GET /api/v1/kpi/triage/{id}.
func (h *Handlers) TriageDetail(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	groupID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		api.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "invalid triage group id")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	resp, err := h.Store.QueryTriageSummaryByGroup(ctx, groupID)
	if err != nil {
		h.handleKPIError(w, r, "triage_detail", kpi.FilterParams{}, "", err)
		return
	}
	h.writeCachedJSON(w, r, resp)
}

// FalseRed serves GET /api/v1/kpi/false-red.
func (h *Handlers) FalseRed(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, q := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow:    kpi.Window30d,
		DefaultSort:      kpi.SortCreatedDesc,
		AllowedSorts:     []string{kpi.SortCreatedDesc, kpi.SortAgeDesc, kpi.SortPRDesc, kpi.SortLaneAsc, kpi.SortReasonAsc},
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
		WithPagination:   true,
	})

	resp, err := h.Store.QueryFalseRed(ctx, sq.Filters, q.Get("cause"), sq.Cursor)
	if err != nil {
		h.handleKPIError(w, r, "false_red", sq.Filters, kpi.MetricPRFalseRedRate, err)
		return
	}
	resp.Notices = mergeNotices(sq.Notices, resp.Notices)
	h.writeCachedJSON(w, r, resp)
}

// PRsRed serves GET /api/v1/kpi/prs/red (backward-compatible legacy shape with permissive query fallback).
func (h *Handlers) PRsRed(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, q := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow:    kpi.Window30d,
		DefaultSort:      kpi.SortCreatedDesc,
		AllowedSorts:     []string{kpi.SortCreatedDesc, kpi.SortAgeDesc, kpi.SortPRDesc, kpi.SortLaneAsc, kpi.SortReasonAsc},
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
		WithPagination:   true,
	})
	sq.Filters.Page = parsePermissivePage(q.Get("page"), &sq.Notices)

	resp, err := h.Store.QueryPRsRed(ctx, sq.Filters)
	if err != nil {
		h.handleKPIError(w, r, "prs_red", sq.Filters, kpi.MetricPRFalseRedRate, err)
		return
	}
	resp.Notices = sq.Notices
	h.writeCachedJSON(w, r, resp)
}

// Failures serves GET /api/v1/kpi/failures.
func (h *Handlers) Failures(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, q := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow: kpi.Window30d,
		DefaultSort:   kpi.SortOccurrencesDesc,
		AllowedSorts: []string{
			kpi.SortOccurrencesDesc, kpi.SortCountDesc, kpi.SortRateDesc,
			kpi.SortTrendDesc, kpi.SortLastSeenDesc, kpi.SortNameAsc,
		},
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
		WithPagination:   true,
	})

	resp, err := h.Store.QueryFailuresIndex(
		ctx,
		sq.Filters,
		q.Get("state"),
		q.Get("error_type"),
		q.Get("token"),
		q.Get("q"),
		sq.Cursor,
	)
	if err != nil {
		h.handleKPIError(w, r, "failures", sq.Filters, "", err)
		return
	}
	resp.Notices = mergeNotices(sq.Notices, resp.Notices)
	h.writeCachedJSON(w, r, resp)
}

// FailureDetail serves GET /api/v1/kpi/failures/{id}.
func (h *Handlers) FailureDetail(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	sigID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		api.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "invalid signature id")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, _ := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow:    kpi.Window30d,
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
	})

	resp, err := h.Store.QueryFailureDetail(ctx, sigID, sq.Filters)
	if err != nil {
		h.handleKPIError(w, r, "failure_detail", sq.Filters, "", err)
		return
	}
	resp.Notices = mergeNotices(sq.Notices, resp.Notices)
	h.writeCachedJSON(w, r, resp)
}

// Search serves GET /api/v1/kpi/search.
func (h *Handlers) Search(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	raw := rawQueryString(r)
	q, rawNotices := kpi.ParseRawQueryPermissive(raw)
	limit := 5
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err != nil || n <= 0 {
			kpi.AppendNoticeUnique(&rawNotices, fmt.Sprintf("invalid limit %q; defaulted to 5", rawLimit))
		} else {
			limit = n
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	resp, err := h.Store.QuerySearch(ctx, q.Get("q"), limit)
	if err != nil {
		h.handleKPIError(w, r, "search", kpi.FilterParams{}, "", err)
		return
	}
	resp.Notices = mergeNotices(rawNotices, resp.Notices)
	h.writeCachedJSON(w, r, resp)
}

// TestState serves GET /api/v1/tests/{id}/state.
func (h *Handlers) TestState(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Store == nil || h.Store.Pool == nil {
		api.WriteError(w, r, api.ErrInternal)
		return
	}
	testID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		api.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "invalid test id")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	sq, _ := h.parseKPIQuery(ctx, r, kpi.AllowlistOptions{
		DefaultWindow:    kpi.Window14d,
		AllowedPlatforms: kpi.DefaultAllowedPlatforms,
	})

	resp, err := h.Store.QueryTestState(ctx, testID, sq.Filters)
	if err != nil {
		h.handleKPIError(w, r, "test_state", sq.Filters, kpi.MetricFlakyTestRate, err)
		return
	}
	resp.Notices = sq.Notices
	h.writeCachedJSON(w, r, resp)
}

type panelErrEntry struct {
	name string
	err  *kpi.PanelError
}

func (h *Handlers) logDegradedPanels(
	r *http.Request,
	endpoint string,
	f kpi.FilterParams,
	metric string,
	panels ...panelErrEntry,
) {
	if h == nil || h.Logger == nil {
		return
	}
	rawQ := rawQueryString(r)
	for _, p := range panels {
		if p.err == nil {
			continue
		}
		h.Logger.Warn("kpi panel degraded",
			slog.String("endpoint", endpoint),
			slog.String("repo", f.Repo),
			slog.String("window", f.Window),
			slog.String("metric", metric),
			slog.String("query", rawQ),
			slog.String("panel", p.name),
			slog.Bool("timed_out", p.err.TimedOut),
			slog.String("error", p.err.Code+": "+p.err.Message),
		)
	}
}

func (h *Handlers) handleKPIError(
	w http.ResponseWriter,
	r *http.Request,
	endpoint string,
	f kpi.FilterParams,
	metric string,
	err error,
) {
	if errors.Is(err, kpi.ErrNotFound) {
		api.WriteError(w, r, api.ErrNotFound)
		return
	}
	rawQ := rawQueryString(r)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, kpi.ErrOverloaded) {
		if h.Logger != nil {
			h.Logger.Warn("kpi query overloaded or timed out",
				slog.String("endpoint", endpoint),
				slog.String("repo", f.Repo),
				slog.String("window", f.Window),
				slog.String("metric", metric),
				slog.String("query", rawQ),
				slog.Bool("timed_out", errors.Is(err, context.DeadlineExceeded)),
				slog.String("error", err.Error()),
			)
		}
		w.Header().Set("Retry-After", "5")
		api.WriteErrorCode(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "kpi query temporarily unavailable; please retry")
		return
	}
	if h.Logger != nil {
		h.Logger.Error("kpi query failed",
			slog.String("endpoint", endpoint),
			slog.String("repo", f.Repo),
			slog.String("window", f.Window),
			slog.String("metric", metric),
			slog.String("query", rawQ),
			slog.String("error", err.Error()),
		)
	}
	api.WriteError(w, r, err)
}

func unescapePathParam(raw string) string {
	if raw == "" {
		return ""
	}
	if unescaped, err := url.PathUnescape(raw); err == nil {
		return unescaped
	}
	return raw
}

func rawQueryString(r *http.Request) string {
	if r == nil || r.URL == nil {
		return ""
	}
	return r.URL.RawQuery
}

func (h *Handlers) parseKPIQuery(ctx context.Context, r *http.Request, opts kpi.AllowlistOptions) (kpi.SanitizedQuery, url.Values) {
	sq, q := kpi.ParseKPIEndpointQuery(rawQueryString(r), h.Store.NowTime(), opts)
	if sq.Filters.Repo != "" {
		h.Store.ValidateRepoFilter(ctx, &sq.Filters, &sq.Notices)
	}
	return sq, q
}

func parsePermissivePage(raw string, notices *[]string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 1
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 1 || n > 1000 {
		kpi.AppendNoticeUnique(notices, fmt.Sprintf("invalid page %q; defaulted to 1", trimmed))
		return 1
	}
	return n
}

func mergeNotices(groups ...[]string) []string {
	out := []string{}
	for _, g := range groups {
		for _, n := range g {
			kpi.AppendNoticeUnique(&out, n)
		}
	}
	return out
}

func (h *Handlers) httpCacheTTL() time.Duration {
	if h != nil && h.Store != nil {
		if h.Store.CacheDisabled {
			return 0
		}
		if h.Store.CacheTTL > 0 {
			return h.Store.CacheTTL
		}
	}
	return DefaultHTTPCacheTTL
}

func (h *Handlers) writeCachedJSON(w http.ResponseWriter, r *http.Request, v any) {
	WriteJSONWithETag(w, r, h.httpCacheTTL(), v, false)
}
