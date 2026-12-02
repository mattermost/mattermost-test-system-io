package kpi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const errCodeBadRequest = "BAD_REQUEST"

func TestKPIAllowlistFallbackQueries(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		rawQuery string
		opts     kpi.AllowlistOptions
		wantWin  string
		wantSort string
		wantLim  int
	}{
		{
			name:     "summary bad params fall back",
			rawQuery: "window=99d&stage=invalid&sort=unknown&lane=%00&app=%FF&repo=org/repo%00&platform=ios%FF",
			opts:     kpi.AllowlistOptions{DefaultWindow: kpi.Window30d},
			wantWin:  kpi.Window30d,
		},
		{
			name:     "flaky bad params fall back with pagination",
			rawQuery: "window=1d&stage=bogus&sort=lane_asc&page=-1&limit=0&bad=%ZZ",
			opts:     kpi.AllowlistOptions{DefaultWindow: kpi.Window14d, WithPagination: true, DefaultSort: kpi.SortImpactDesc, AllowedSorts: []string{kpi.SortImpactDesc, kpi.SortFlakeRateDesc}},
			wantWin:  kpi.Window14d,
			wantSort: kpi.SortImpactDesc,
			wantLim:  25,
		},
		{
			name:     "prs red limit clamped and invalid sort falls back",
			rawQuery: "window=5d&stage=bogus&sort=duration_desc&limit=200",
			opts:     kpi.AllowlistOptions{DefaultWindow: kpi.Window30d, WithPagination: true, DefaultSort: kpi.SortCreatedDesc, AllowedSorts: []string{kpi.SortCreatedDesc, kpi.SortAgeDesc}},
			wantWin:  kpi.Window30d,
			wantSort: kpi.SortCreatedDesc,
			wantLim:  100,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sq, _ := kpi.ParseKPIEndpointQuery(tc.rawQuery, now, tc.opts)
			if sq.Filters.Window != tc.wantWin {
				t.Fatalf("Window = %q, want %q", sq.Filters.Window, tc.wantWin)
			}
			if tc.wantSort != "" && sq.Filters.Sort != tc.wantSort {
				t.Fatalf("Sort = %q, want %q", sq.Filters.Sort, tc.wantSort)
			}
			if tc.wantLim > 0 && sq.Filters.Limit != tc.wantLim {
				t.Fatalf("Limit = %d, want %d", sq.Filters.Limit, tc.wantLim)
			}
			if len(sq.Notices) == 0 {
				t.Fatalf("expected non-empty fallback notices for %q", tc.rawQuery)
			}
		})
	}
}

func TestPathValidationAndNotFoundErrors(t *testing.T) {
	h := &Handlers{Store: &kpi.Store{Pool: new(pgxpool.Pool)}}

	withParam := func(key, val, target string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add(key, val)
		return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	}

	uuidHandlers := []struct {
		name string
		fn   http.HandlerFunc
		path string
	}{
		{"FailureDetail", h.FailureDetail, "/api/v1/kpi/failures/not-a-uuid"},
		{"TestDetail", h.TestDetail, "/api/v1/kpi/tests/not-a-uuid"},
		{"TriageDetail", h.TriageDetail, "/api/v1/kpi/triage/not-a-uuid"},
		{"TestState", h.TestState, "/api/v1/tests/not-a-uuid/state"},
	}
	for _, tc := range uuidHandlers {
		rec := httptest.NewRecorder()
		tc.fn(rec, withParam("id", "not-a-uuid", tc.path))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s invalid UUID status = %d, want 400 (body=%s)", tc.name, rec.Code, rec.Body.String())
		}
		var errBody api.Error
		if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
			t.Fatalf("%s unmarshal error body: %v", tc.name, err)
		}
		if errBody.Code != errCodeBadRequest {
			t.Fatalf("%s error code = %q, want %s", tc.name, errBody.Code, errCodeBadRequest)
		}
	}

	recUnknownMetric := httptest.NewRecorder()
	h.MetricDetail(recUnknownMetric, withParam("metric", "unknown-metric", "/api/v1/kpi/metrics/unknown-metric"))
	if recUnknownMetric.Code != http.StatusNotFound {
		t.Fatalf("MetricDetail unknown metric status = %d, want 404 (body=%s)", recUnknownMetric.Code, recUnknownMetric.Body.String())
	}

	recEmptyRepo := httptest.NewRecorder()
	h.RepoDetail(recEmptyRepo, withParam("repo", "", "/api/v1/kpi/repos/"))
	if recEmptyRepo.Code != http.StatusNotFound {
		t.Fatalf("RepoDetail empty repo status = %d, want 404 (body=%s)", recEmptyRepo.Code, recEmptyRepo.Body.String())
	}
}

func TestNilStoreReturnsInternalError(t *testing.T) {
	h := &Handlers{}
	handlers := []struct {
		name string
		fn   http.HandlerFunc
	}{
		{"Overview", h.Overview},
		{"MetricDetail", h.MetricDetail},
		{"RepoDetail", h.RepoDetail},
		{"Summary", h.Summary},
		{"Flaky", h.Flaky},
		{"TestDetail", h.TestDetail},
		{"Triage", h.Triage},
		{"TriageDetail", h.TriageDetail},
		{"FalseRed", h.FalseRed},
		{"PRsRed", h.PRsRed},
		{"Failures", h.Failures},
		{"FailureDetail", h.FailureDetail},
		{"Search", h.Search},
		{"TestState", h.TestState},
	}
	for _, tc := range handlers {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/overview", nil)
		rec := httptest.NewRecorder()
		tc.fn(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s status = %d, want 500", tc.name, rec.Code)
		}
	}
}

func TestHandlers_HTTPCacheTTLAndCacheDisabled(t *testing.T) {
	t.Run("explicit CacheDisabled emits no-store and no ETag", func(t *testing.T) {
		h := &Handlers{Store: &kpi.Store{CacheDisabled: true}}
		if got := h.httpCacheTTL(); got != 0 {
			t.Fatalf("httpCacheTTL = %v, want 0", got)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
		req.Header.Set("If-None-Match", "*")
		rec := httptest.NewRecorder()
		h.writeCachedJSON(rec, req, map[string]any{"ok": true})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != cacheControlNoStore {
			t.Fatalf("Cache-Control = %q, want %s", cc, cacheControlNoStore)
		}
		if etag := rec.Header().Get("ETag"); etag != "" {
			t.Fatalf("expected empty ETag when CacheDisabled, got %q", etag)
		}
	})

	t.Run("default Store emits 60s max-age and ETag", func(t *testing.T) {
		h := &Handlers{Store: &kpi.Store{}}
		if got := h.httpCacheTTL(); got != DefaultHTTPCacheTTL {
			t.Fatalf("httpCacheTTL = %v, want %v", got, DefaultHTTPCacheTTL)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
		rec := httptest.NewRecorder()
		h.writeCachedJSON(rec, req, map[string]any{"ok": true})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=60, stale-while-revalidate=60" {
			t.Fatalf("Cache-Control = %q", cc)
		}
		if etag := rec.Header().Get("ETag"); etag == "" {
			t.Fatal("expected ETag header")
		}
	})

	t.Run("configured CacheTTL overrides default", func(t *testing.T) {
		h := &Handlers{Store: &kpi.Store{CacheTTL: 90 * time.Second}}
		if got := h.httpCacheTTL(); got != 90*time.Second {
			t.Fatalf("httpCacheTTL = %v, want 90s", got)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
		rec := httptest.NewRecorder()
		h.writeCachedJSON(rec, req, map[string]any{"ok": true})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=90, stale-while-revalidate=60" {
			t.Fatalf("Cache-Control = %q", cc)
		}
	})
}

func TestUnescapePathParam(t *testing.T) {
	if got := unescapePathParam("mattermost%2Fmattermost"); got != "mattermost/mattermost" {
		t.Fatalf("unescapePathParam(mattermost%%2Fmattermost) = %q, want mattermost/mattermost", got)
	}
	if got := unescapePathParam("invalid%2Frepo"); got != "invalid/repo" {
		t.Fatalf("unescapePathParam(invalid%%2Frepo) = %q, want invalid/repo", got)
	}
	if got := unescapePathParam("%ZZ"); got != "%ZZ" {
		t.Fatalf("unescapePathParam(%%ZZ) = %q, want raw fallback", got)
	}
	if got := unescapePathParam(""); got != "" {
		t.Fatalf("unescapePathParam(\"\") = %q, want empty", got)
	}
}
