package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestKPISSRRoutesMountedWhenHTMLViewEnabled(t *testing.T) {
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

	for _, want := range []string{
		"GET /kpi",
		"GET /kpi/main-pass",
		"GET /kpi/first-try",
		"GET /kpi/run-time",
		"GET /kpi/flaky",
		"GET /kpi/false-red",
		"GET /kpi/tests/{id}",
		"GET /kpi/failures",
		"GET /kpi/failures/{id}",
		"GET /kpi/triage",
		"GET /kpi/triage/{id}",
	} {
		if !mounted[want] {
			t.Fatalf("expected SSR route %s to be registered when HTMLViewEnabled=true", want)
		}
	}

	// Verify invalid query/UUID returns 400 from SSR handler (not SPA 200/404 fallback).
	for _, path := range []string{
		"/kpi?window=%ZZ",
		"/kpi/main-pass?window=%ZZ",
		"/kpi/first-try?window=%ZZ",
		"/kpi/run-time?window=%ZZ",
		"/kpi/flaky?window=%ZZ",
		"/kpi/false-red?window=%ZZ",
		"/kpi/failures?window=%ZZ",
		"/kpi/failures/not-a-uuid",
		"/kpi/failures/019a1234-5678-7abc-8def-0123456789ab?window=%ZZ",
		"/kpi/tests/not-a-uuid",
		"/kpi/triage?window=%ZZ",
		"/kpi/triage/not-a-uuid",
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET %s: status = %d, want 400", path, rec.Code)
		}
	}

	// Verify disabled HTMLViewEnabled does not register /kpi SSR routes.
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
	for _, route := range []string{"GET /kpi", "GET /kpi/main-pass", "GET /kpi/first-try", "GET /kpi/run-time", "GET /kpi/flaky", "GET /kpi/false-red", "GET /kpi/tests/{id}", "GET /kpi/failures", "GET /kpi/failures/{id}", "GET /kpi/triage", "GET /kpi/triage/{id}"} {
		if disabledMounted[route] {
			t.Fatalf("route %s should not be registered when HTMLViewEnabled=false", route)
		}
	}
}

func TestKPIPRsRedirectsToFalseRed(t *testing.T) {
	for _, htmlEnabled := range []bool{true, false} {
		router := Build(Deps{
			Logger:          slog.New(slog.DiscardHandler),
			Pool:            new(pgxpool.Pool),
			HTMLViewEnabled: htmlEnabled,
		})
		for _, tc := range []struct {
			req  string
			want string
		}{
			{"/kpi/prs", "/kpi/false-red"},
			{"/kpi/prs/", "/kpi/false-red"},
			{"/kpi/prs?repo=x", "/kpi/false-red?repo=x"},
			{"/kpi/prs/?window=30d&repo=mattermost/mattermost", "/kpi/false-red?window=30d&repo=mattermost/mattermost"},
		} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.req, nil))
			if rec.Code != http.StatusMovedPermanently {
				t.Fatalf("html=%v GET %s: status = %d, want 301", htmlEnabled, tc.req, rec.Code)
			}
			if got := rec.Header().Get("Location"); got != tc.want {
				t.Fatalf("html=%v GET %s: Location = %q, want %q", htmlEnabled, tc.req, got, tc.want)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("html=%v GET %s: Cache-Control = %q, want no-store", htmlEnabled, tc.req, got)
			}
			var from *http.Cookie
			for _, c := range rec.Result().Cookies() {
				if c.Name == "tsio_kpi_from" {
					from = c
				}
			}
			if from == nil || from.Value != "prs" || from.Path != "/" || from.MaxAge != 60 || from.SameSite != http.SameSiteLaxMode {
				t.Fatalf("html=%v GET %s: tsio_kpi_from cookie = %+v, want Value=prs Path=/ MaxAge=60 SameSite=Lax", htmlEnabled, tc.req, from)
			}
		}
	}
}
