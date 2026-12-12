package server

import (
	"log/slog"
	"net/http"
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
