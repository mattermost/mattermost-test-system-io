package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	apimw "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/middleware"
	verdictsapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/verdicts"
	verdictsstore "github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

func TestVerdictsPostBodyLimitWiring(t *testing.T) {
	v, err := apimw.NewOpenAPIValidator(specPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	r := Build(Deps{
		Logger:           slog.New(slog.DiscardHandler),
		OpenAPIValidator: v,
		MaxJSONBodyBytes: 10 << 20,
	})

	t.Run("unauthenticated oversized POST /api/v1/verdicts returns 401 without reading body", func(t *testing.T) {
		payload := bytes.Repeat([]byte(" "), verdictsapi.MaxCreateBodyBytes+1)
		body := &trackedRequestBody{Reader: bytes.NewReader(payload)}
		req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v1/verdicts", body)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401; body=%s", rec.Code, rec.Body.String())
		}
		if body.read {
			t.Fatal("request body was read before authentication")
		}
	})

	// Locate and chain all route-level post-auth middlewares (after RequireAuth + RequireAuthz).
	// On routes with extra route middlewares after validate/validateUpload (such as timingMiddleware
	// on /api/v1/orchestration/screenshots), chaining all post-auth middlewares ensures both
	// OpenAPI validation/streaming and timingMiddleware execute.
	routePostAuthMiddlewares := func(targetMethod, targetPattern string) []func(http.Handler) http.Handler {
		t.Helper()
		var routeMws []func(http.Handler) http.Handler
		err := chi.Walk(r, func(method, route string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
			if method == targetMethod && route == targetPattern {
				routeMws = mws
			}
			return nil
		})
		if err != nil {
			t.Fatalf("chi.Walk: %v", err)
		}
		authIdx := -1
		for i, mw := range routeMws {
			probe := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(targetMethod, "http://localhost:8080"+targetPattern, nil)
			probe.ServeHTTP(rec, req)
			if rec.Code == http.StatusUnauthorized {
				authIdx = i
				break
			}
		}
		if authIdx < 0 || authIdx+2 >= len(routeMws) {
			t.Fatalf("missing post-auth middleware on %s %s (authIdx=%d len=%d)", targetMethod, targetPattern, authIdx, len(routeMws))
		}
		return routeMws[authIdx+2:]
	}
	routeValidator := func(targetMethod, targetPattern string) func(http.Handler) http.Handler {
		t.Helper()
		postAuth := routePostAuthMiddlewares(targetMethod, targetPattern)
		return func(next http.Handler) http.Handler {
			h := next
			for i := len(postAuth) - 1; i >= 0; i-- {
				h = postAuth[i](h)
			}
			return h
		}
	}

	t.Run("POST /api/v1/verdicts validator enforces MaxCreateBodyBytes (413 PAYLOAD_TOO_LARGE)", func(t *testing.T) {
		mw := routeValidator(http.MethodPost, "/api/v1/verdicts")
		h := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		payload := append([]byte(`{"repository":"o/r","verdicts":[{"label":"`), bytes.Repeat([]byte("a"), verdictsapi.MaxCreateBodyBytes)...)
		payload = append(payload, []byte(`"}]}`)...)
		req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v1/verdicts", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413; body=%s", rec.Code, rec.Body.String())
		}
		var errResp struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
			t.Fatalf("decode error response: %v (body=%s)", err, rec.Body.String())
		}
		if errResp.Error != "PAYLOAD_TOO_LARGE" {
			t.Fatalf("error code = %q, want PAYLOAD_TOO_LARGE", errResp.Error)
		}
	})

}

func TestVerdictsBySignature_WindowDaysConsistentAcrossValidatorModes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, logOnly := range []bool{true, false} {
		v, err := apimw.NewOpenAPIValidator(specPath)
		if err != nil {
			t.Fatalf("NewOpenAPIValidator: %v", err)
		}
		v.LogOnly = logOnly
		v.Logger = logger

		h := &verdictsapi.Handlers{
			Store:  &verdictsstore.Store{},
			Logger: logger,
		}
		r := chi.NewRouter()
		r.With(v.Middleware(verdictsapi.MaxCreateBodyBytes)).Get("/api/v1/verdicts/by-signature/{fingerprint}", h.BySignature)

		for _, tc := range []struct {
			rawWin  string
			want400 bool
		}{
			{rawWin: "08", want400: true},
			{rawWin: "010", want400: true},
			{rawWin: "8", want400: false},
		} {
			req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/api/v1/verdicts/by-signature/deadbeef?window_days="+tc.rawWin, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if tc.want400 && rec.Code != http.StatusBadRequest {
				t.Fatalf("logOnly=%v window_days=%q status = %d, want 400; body=%s", logOnly, tc.rawWin, rec.Code, rec.Body.String())
			}
			if !tc.want400 && rec.Code == http.StatusBadRequest {
				t.Fatalf("logOnly=%v window_days=%q unexpectedly returned 400; body=%s", logOnly, tc.rawWin, rec.Body.String())
			}
		}
	}
}
