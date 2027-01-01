package orchestration

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTimingMiddlewareLogsRequestBytes(t *testing.T) {
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	h := timingMiddleware(logger, "complete")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/orchestration/complete", strings.NewReader("payload"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusAccepted)
	}
	out := logs.String()
	for _, want := range []string{
		"metric=orchestration_request_duration_seconds",
		"endpoint=complete",
		"status=202",
		"request_bytes=7",
		"duration_ms=",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log output %q missing %q", out, want)
		}
	}
}

func TestTimingMiddlewareNilLogger(t *testing.T) {
	called := false
	h := timingMiddleware(nil, "complete")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/orchestration/complete", nil))

	if !called || rec.Code != http.StatusNoContent {
		t.Fatalf("called=%v status=%d, want true and 204", called, rec.Code)
	}
}
