package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestKPISSRRoutesHandoffAndReportsSSRMounting(t *testing.T) {
	dummyPool := new(pgxpool.Pool)
	router := Build(Deps{
		Logger:          slog.New(slog.DiscardHandler),
		Pool:            dummyPool,
		HTMLViewEnabled: true,
	})

	mounted := map[string]bool{}
	if err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		mounted[method+" "+route] = true
		return nil
	}); err != nil {
		t.Fatalf("chi.Walk: %v", err)
	}

	// Old KPI SSR routes must not be mounted; /kpi/prs stays mounted unconditionally as a 301 redirect.
	for _, unmounted := range []string{
		"GET /kpi",
		"GET /kpi/flaky",
		"GET /kpi/failures/{id}",
		"GET /kpi/triage/{id}",
	} {
		if mounted[unmounted] {
			t.Fatalf("expected SSR route %s to be removed after SPA routing handoff", unmounted)
		}
	}

	// Home & Reports SSR routes remain mounted when HTMLViewEnabled=true.
	for _, wantSSR := range []string{
		"GET /",
		"GET /reports",
		"GET /reports/{repo}",
		"GET /kpi/prs",
		"GET /kpi/prs/",
	} {
		if !mounted[wantSSR] {
			t.Fatalf("expected route %s to be registered when HTMLViewEnabled=true", wantSSR)
		}
	}

	disabledRouter := Build(Deps{
		Logger:          slog.New(slog.DiscardHandler),
		Pool:            dummyPool,
		HTMLViewEnabled: false,
	})
	disabledMounted := map[string]bool{}
	if err := chi.Walk(disabledRouter, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		disabledMounted[method+" "+route] = true
		return nil
	}); err != nil {
		t.Fatalf("chi.Walk disabled: %v", err)
	}
	for _, route := range []string{"GET /", "GET /reports", "GET /reports/{repo}", "GET /kpi", "GET /kpi/flaky", "GET /kpi/failures/{id}", "GET /kpi/triage/{id}"} {
		if disabledMounted[route] {
			t.Fatalf("route %s should not be registered when HTMLViewEnabled=false", route)
		}
	}
	if !disabledMounted["GET /kpi/prs"] {
		t.Fatal("expected GET /kpi/prs redirect to remain mounted even when HTMLViewEnabled=false")
	}

	for _, rtr := range []chi.Router{router, disabledRouter} {
		for _, tc := range []struct {
			req  string
			want string
		}{
			{"/kpi/prs", "/kpi/false-red"},
			{"/kpi/prs/", "/kpi/false-red"},
			{"/kpi/prs?window=30d&repo=mattermost/mattermost", "/kpi/false-red?window=30d&repo=mattermost/mattermost"},
			{"/kpi/prs/?window=30d&repo=mattermost/mattermost", "/kpi/false-red?window=30d&repo=mattermost/mattermost"},
		} {
			rec := httptest.NewRecorder()
			rtr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.req, nil))
			if rec.Code != http.StatusMovedPermanently {
				t.Fatalf("GET %s: status = %d, want 301", tc.req, rec.Code)
			}
			if got := rec.Header().Get("Location"); got != tc.want {
				t.Fatalf("GET %s: Location = %q, want %q", tc.req, got, tc.want)
			}
			if gotCC := rec.Header().Get("Cache-Control"); gotCC != "no-store" {
				t.Fatalf("GET %s: Cache-Control = %q, want \"no-store\"", tc.req, gotCC)
			}
			var fromCookie *http.Cookie
			for _, c := range rec.Result().Cookies() {
				if c.Name == "tsio_kpi_from" {
					fromCookie = c
					break
				}
			}
			if fromCookie == nil || fromCookie.Value != "prs" || fromCookie.Path != "/" || fromCookie.MaxAge != 60 || fromCookie.SameSite != http.SameSiteLaxMode {
				t.Fatalf("GET %s: tsio_kpi_from cookie = %+v, want Value=prs Path=/ MaxAge=60 SameSite=Lax", tc.req, fromCookie)
			}
		}

		for _, unknownAPI := range []string{
			"/api/v1/kpi/nonexistent-endpoint-xyz",
			"/api/v1/does-not-exist",
		} {
			rec := httptest.NewRecorder()
			rtr.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, unknownAPI, nil))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s: status = %d, want 404", unknownAPI, rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Fatalf("GET %s: Content-Type = %q, want application/json", unknownAPI, ct)
			}
		}
	}

	for _, badRepoPath := range []string{"/reports/bad%00repo", "/reports/bad%FFrepo"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, badRepoPath, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status = %d, want 404", badRepoPath, rec.Code)
		}
	}
}
