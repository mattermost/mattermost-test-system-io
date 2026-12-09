package htmlpage

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/reports"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/orchestration"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// Handler serves HTML report pages.
type Handler struct {
	Pool   *pgxpool.Pool
	Orch   *orchestration.Store
	KPI    *kpi.Store
	Site   SiteInfo
	Logger *slog.Logger
	// Fallback serves run paths with no dispatch record (uploaded-only reports).
	Fallback http.Handler
	// StatusRule selects legacy vs shared read-time semantics ("" means legacy).
	StatusRule teststatus.Rule
}

// ServeHome serves GET / and /reports.
func (h *Handler) ServeHome(w http.ResponseWriter, r *http.Request) {
	if h.Pool == nil {
		http.Error(w, "html pages unavailable", http.StatusServiceUnavailable)
		return
	}
	limit := 50
	offset := 0
	if p := r.URL.Query().Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			http.Error(w, "invalid page", http.StatusBadRequest)
			return
		}
		offset = (n - 1) * limit
	}
	repository := strings.TrimSpace(r.URL.Query().Get("repository"))
	branchFilter := strings.TrimSpace(r.URL.Query().Get("branch_filter"))
	if repository != "" {
		branchOptions, err := reports.LoadBranchFilterOptions(r.Context(), h.Pool, repository)
		if err != nil {
			if h.Logger != nil {
				h.Logger.Warn("htmlpage branch filters failed", slog.String("error", err.Error()))
			}
		} else {
			resolved := reports.ResolveBranchFilter(branchFilter, branchOptions)
			if resolved != branchFilter {
				q := r.URL.Query()
				if resolved == "" {
					q.Del("branch_filter")
				} else {
					q.Set("branch_filter", resolved)
				}
				http.Redirect(w, r, r.URL.Path+"?"+q.Encode(), http.StatusSeeOther)
				return
			}
		}
	}
	page, err := BuildHomePageWithRule(r.Context(), h.Pool, h.Site, limit, offset, repository, branchFilter, h.StatusRule)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage home build failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	html, err := RenderHome(page)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage home render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeHTML(w, html)
}

type homeLiveFragmentResponse struct {
	HTML  string `json:"html"`
	Count int    `json:"count"`
}

// ServeRepo serves GET /reports/{repo}.
func (h *Handler) ServeRepo(w http.ResponseWriter, r *http.Request) {
	if h.Pool == nil {
		http.Error(w, "html pages unavailable", http.StatusServiceUnavailable)
		return
	}
	repo := strings.TrimSpace(chi.URLParam(r, "repo"))
	if !IsRepoPageSegment(repo) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	limit := 50
	offset := 0
	if p := r.URL.Query().Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			http.Error(w, "invalid page", http.StatusBadRequest)
			return
		}
		offset = (n - 1) * limit
	}
	branchFilter := strings.TrimSpace(r.URL.Query().Get("branch_filter"))
	branchOptions, err := reports.LoadBranchFilterOptions(r.Context(), h.Pool, repo)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage branch filters failed", slog.String("error", err.Error()))
		}
	} else {
		resolved := reports.ResolveBranchFilter(branchFilter, branchOptions)
		if resolved != branchFilter {
			q := r.URL.Query()
			if resolved == "" {
				q.Del("branch_filter")
			} else {
				q.Set("branch_filter", resolved)
			}
			http.Redirect(w, r, r.URL.Path+"?"+q.Encode(), http.StatusSeeOther)
			return
		}
	}
	page, err := BuildRepoPageWithRule(r.Context(), h.Pool, h.Site, repo, limit, offset, branchFilter, h.StatusRule)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage repo build failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	html, err := RenderRepo(page)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage repo render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeHTML(w, html)
}

// ServeHomeLiveFragment serves GET /reports/fragment/home-live (live rows JSON).
func (h *Handler) ServeHomeLiveFragment(w http.ResponseWriter, r *http.Request) {
	if h.Pool == nil {
		http.Error(w, "html pages unavailable", http.StatusServiceUnavailable)
		return
	}
	repository := strings.TrimSpace(r.URL.Query().Get("repository"))
	branchFilter := strings.TrimSpace(r.URL.Query().Get("branch_filter"))
	if repository != "" {
		if options, err := reports.LoadBranchFilterOptions(r.Context(), h.Pool, repository); err == nil {
			branchFilter = reports.ResolveBranchFilter(branchFilter, options)
		}
	}
	rows, err := BuildHomeLiveRowsWithRule(r.Context(), h.Pool, repository, branchFilter, h.StatusRule)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage home live fragment failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to load live runs", http.StatusInternalServerError)
		return
	}
	html, err := RenderHomeLiveRows(rows)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage home live render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render live runs", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(homeLiveFragmentResponse{
		HTML:  string(html),
		Count: len(rows),
	})
}

// ServeRun serves GET /reports/{repo}/{branch}/{sha}/{name}.
func (h *Handler) ServeRun(w http.ResponseWriter, r *http.Request) {
	if h.Pool == nil {
		http.Error(w, "html pages unavailable", http.StatusServiceUnavailable)
		return
	}
	repo := strings.TrimSpace(chi.URLParam(r, "repo"))
	branch := strings.TrimSpace(chi.URLParam(r, "branch"))
	sha := strings.TrimSpace(chi.URLParam(r, "sha"))
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if !IsRepoPageSegment(repo) || repo == "" || branch == "" || sha == "" || name == "" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	pageNum := 1
	if p := r.URL.Query().Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			http.Error(w, "invalid page", http.StatusBadRequest)
			return
		}
		pageNum = n
	}
	opts := RunPageOpts{
		GHRunID:      strings.TrimSpace(r.URL.Query().Get("gh_run_id")),
		GHRunAttempt: strings.TrimSpace(r.URL.Query().Get("gh_run_attempt")),
		Page:         pageNum,
		StatusRule:   h.StatusRule,
	}
	page, redirectQ, err := BuildRunPage(r.Context(), h.Pool, h.Orch, h.Site, repo, branch, sha, name, opts)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage run build failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	if redirectQ != nil {
		http.Redirect(w, r, r.URL.Path+"?"+redirectQ.Encode(), http.StatusSeeOther)
		return
	}
	// No dispatch record: keep the existing report view for uploaded reports.
	if page.Mode == modeEmpty && h.Fallback != nil {
		h.Fallback.ServeHTTP(w, r)
		return
	}
	html, err := RenderRun(page)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage run render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeHTML(w, html)
}

type runDispatchLiveFragmentResponse struct {
	HTML     string `json:"html"`
	Count    int    `json:"count"`
	Total    int    `json:"total"`
	Terminal bool   `json:"terminal"`
}

// ServeRunDispatchLiveFragment serves GET /reports/fragment/run-dispatch-live.
func (h *Handler) ServeRunDispatchLiveFragment(w http.ResponseWriter, r *http.Request) {
	if h.Orch == nil {
		http.Error(w, "html pages unavailable", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	repo := strings.TrimSpace(q.Get("repository"))
	commit := strings.TrimSpace(q.Get("commit_sha"))
	ghRunID := strings.TrimSpace(q.Get("gh_run_id"))
	name := strings.TrimSpace(q.Get("name"))
	attempt := strings.TrimSpace(q.Get("gh_run_attempt"))
	pageNum := 1
	if p := q.Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			http.Error(w, "invalid page", http.StatusBadRequest)
			return
		}
		pageNum = n
	}
	if repo == "" || commit == "" || ghRunID == "" || name == "" {
		http.Error(w, "missing identity", http.StatusBadRequest)
		return
	}
	body, total, live, err := BuildRunDispatchLiveWithRule(r.Context(), h.Orch, repo, commit, ghRunID, name, attempt, pageNum, h.StatusRule)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage run live fragment failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to load units", http.StatusInternalServerError)
		return
	}
	html, err := RenderRunDispatchLive(body)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage run live render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render units", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(runDispatchLiveFragmentResponse{
		HTML:     string(html),
		Count:    len(body.Units),
		Total:    total,
		Terminal: !live,
	})
}

// ServeKPIOverview serves GET /kpi.
func (h *Handler) ServeKPIOverview(w http.ResponseWriter, r *http.Request) {
	if h.KPI == nil || h.KPI.Pool == nil {
		http.Error(w, "kpi pages unavailable", http.StatusServiceUnavailable)
		return
	}
	now := h.KPI.NowTime()
	failuresParams, err := kpi.ParseFailuresParams(r.URL.Query(), now)
	if err != nil {
		if errors.Is(err, kpi.ErrValidation) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	summaryParams := failuresParams
	summaryParams.Sort = kpi.SortLaneAsc

	opts, err := h.KPI.LoadFilterOptions(r.Context(), summaryParams)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi filter options failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to load kpi filters", http.StatusInternalServerError)
		return
	}
	showAll := strings.TrimSpace(r.URL.Query().Get("show")) == "all"
	failures, err := h.KPI.QueryFailuresFiltered(r.Context(), failuresParams, !showAll)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi failures failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to load recurring failures", http.StatusInternalServerError)
		return
	}
	summary, err := h.KPI.QuerySummaryWithRecurring(r.Context(), summaryParams, &failures.Summary)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi summary failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to load kpi summary", http.StatusInternalServerError)
		return
	}

	page := BuildKPIOverviewPageWithShow(h.Site, opts, summary, failures, now, showAll)
	html, err := RenderKPIOverview(page)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi overview render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeHTML(w, html)
}

// ServeKPIPRs serves GET /kpi/prs.
func (h *Handler) ServeKPIPRs(w http.ResponseWriter, r *http.Request) {
	if h.KPI == nil || h.KPI.Pool == nil {
		http.Error(w, "kpi pages unavailable", http.StatusServiceUnavailable)
		return
	}
	now := h.KPI.NowTime()
	params, err := kpi.ParsePRsRedParams(r.URL.Query(), now)
	if err != nil {
		if errors.Is(err, kpi.ErrValidation) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	opts, err := h.KPI.LoadFilterOptions(r.Context(), params)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi prs filter options failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to load kpi filters", http.StatusInternalServerError)
		return
	}

	prResp, err := h.KPI.QueryPRsRed(r.Context(), params)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi prs failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to load pr e2e metrics", http.StatusInternalServerError)
		return
	}

	page := BuildKPIPRsPage(h.Site, opts, prResp, now)
	html, err := RenderKPIPRs(page)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi prs render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeHTML(w, html)
}

// ServeKPIFailureDetail serves GET /kpi/failures/{id}.
func (h *Handler) ServeKPIFailureDetail(w http.ResponseWriter, r *http.Request) {
	if h.KPI == nil || h.KPI.Pool == nil {
		http.Error(w, "kpi pages unavailable", http.StatusServiceUnavailable)
		return
	}
	rawID := strings.TrimSpace(chi.URLParam(r, "id"))
	sigID, err := uuid.Parse(rawID)
	if err != nil {
		http.Error(w, "invalid failure signature id", http.StatusBadRequest)
		return
	}
	now := h.KPI.NowTime()
	q := r.URL.Query()
	params, err := kpi.ParseFailureDetailParams(q, now)
	if err != nil {
		if errors.Is(err, kpi.ErrValidation) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	var listPage, listLimit int
	if q.Has("page") || q.Has("limit") {
		listParams, lpErr := kpi.ParseFailuresParams(q, now)
		if lpErr != nil {
			if errors.Is(lpErr, kpi.ErrValidation) {
				http.Error(w, lpErr.Error(), http.StatusBadRequest)
				return
			}
			http.Error(w, "invalid query", http.StatusBadRequest)
			return
		}
		listPage = listParams.Page
		listLimit = listParams.Limit
	}
	detail, err := h.KPI.QueryFailureDetail(r.Context(), sigID, params)
	if err != nil {
		if errors.Is(err, kpi.ErrNotFound) {
			http.Error(w, "failure signature not found", http.StatusNotFound)
			return
		}
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi failure detail failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to load failure signature", http.StatusInternalServerError)
		return
	}
	if listPage > 0 {
		detail.Filters.Page = listPage
	}
	if listLimit > 0 {
		detail.Filters.Limit = listLimit
	}

	showAll := strings.TrimSpace(q.Get("show")) == "all"
	page := BuildKPIFailureDetailPageWithShow(h.Site, detail, now, showAll)
	html, err := RenderKPIFailureDetail(page)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi failure detail render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeHTML(w, html)
}

// writeHTML writes a rendered html/template page.
func writeHTML(w http.ResponseWriter, html []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(html) //nolint:gosec // G705: html/template output is already escaped
}
