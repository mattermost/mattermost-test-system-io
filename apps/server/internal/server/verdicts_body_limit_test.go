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

	// Locate the post-auth validator middleware wired onto specific routes.
	routeValidator := func(targetMethod, targetPattern string) func(http.Handler) http.Handler {
		t.Helper()
		var found func(http.Handler) http.Handler
		err := chi.Walk(r, func(method, route string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
			if method == targetMethod && route == targetPattern && len(mws) > 0 {
				found = mws[len(mws)-1]
			}
			return nil
		})
		if err != nil {
			t.Fatalf("chi.Walk: %v", err)
		}
		if found == nil {
			t.Fatalf("missing middleware on %s %s", targetMethod, targetPattern)
		}
		return found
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
	})
}
