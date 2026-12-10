package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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
	var logBuf bytes.Buffer
	r := Build(Deps{
		Logger:           slog.New(slog.NewJSONHandler(&logBuf, nil)),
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

	t.Run("non-verdict protected JSON route uses MaxJSONBodyBytes (> MaxCreateBodyBytes)", func(t *testing.T) {
		mw := routeValidator(http.MethodPost, "/api/v1/reports/begin")
		h := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		payload := append([]byte(`{"repository":"o/r","commit":"abcdef1","gh_run_id":"1","framework":"playwright","name":"n","branch":"main","total_reports_expected":1,"run_group":"`),
			bytes.Repeat([]byte("a"), verdictsapi.MaxCreateBodyBytes+1024)...)
		payload = append(payload, []byte(`"}`)...)
		req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v1/reports/begin", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204; body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("streamed upload routes read entire body past MaxCreateBodyBytes", func(t *testing.T) {
		wantLen := int64(verdictsapi.MaxCreateBodyBytes + 1024)
		for _, tc := range []struct {
			pattern, path string
		}{
			{
				"/api/v1/reports/upload/{rid}/{uid}/json",
				"/api/v1/reports/upload/11111111-1111-1111-1111-111111111111/22222222-2222-2222-2222-222222222222/json",
			},
			{
				"/api/v1/reports/upload/{rid}/{uid}/screenshots",
				"/api/v1/reports/upload/11111111-1111-1111-1111-111111111111/22222222-2222-2222-2222-222222222222/screenshots",
			},
			{
				"/api/v1/orchestration/screenshots",
				"/api/v1/orchestration/screenshots",
			},
		} {
			mw := routeValidator(http.MethodPost, tc.pattern)
			h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n, err := io.Copy(io.Discard, r.Body)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				if n != wantLen {
					http.Error(w, "short read", http.StatusBadRequest)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			payload := bytes.Repeat([]byte("a"), int(wantLen))
			req := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+tc.path, bytes.NewReader(payload))
			req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: status = %d, want 200; body=%s", tc.path, rec.Code, rec.Body.String())
			}
		}
		if !strings.Contains(logBuf.String(), `"endpoint":"screenshots"`) {
			t.Fatalf("expected timingMiddleware log for orchestration screenshots, got %q", logBuf.String())
		}
	})

	t.Run("orchestration screenshots routeValidator enforces validateUpload StreamingMiddleware", func(t *testing.T) {
		postAuth := routePostAuthMiddlewares(http.MethodPost, "/api/v1/orchestration/screenshots")
		if len(postAuth) != 2 {
			t.Fatalf("expected 2 post-auth middlewares (validateUpload + timingMiddleware) on /api/v1/orchestration/screenshots, got %d", len(postAuth))
		}
		mw := routeValidator(http.MethodPost, "/api/v1/orchestration/screenshots")
		calledNext := false
		h := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calledNext = true
			w.WriteHeader(http.StatusNoContent)
		}))

		// OpenAPIValidator.StreamingMiddleware resolves routes via OpenAPI router; probing with a
		// spec operation missing a required query parameter proves StreamingMiddleware (not just
		// timingMiddleware) is wired and actively validates requests before passing to next.
		req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/api/v1/reports/branch-filters", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || calledNext {
			t.Fatalf("expected 400 BAD_REQUEST from validateUpload StreamingMiddleware, got status=%d calledNext=%v body=%s",
				rec.Code, calledNext, rec.Body.String())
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
