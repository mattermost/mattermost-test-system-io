package verdicts

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/policy"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

func TestCreate_UnauthorizedAndValidation(t *testing.T) {
	h := &Handlers{
		Store:     &verdicts.Store{},
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		AuthzMode: authapi.AuthzEnforce,
	}

	t.Run("missing subject returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/verdicts", strings.NewReader(`{"repository":"mattermost/mattermost","verdicts":[{"label":"flaky"}]}`))
		rec := httptest.NewRecorder()
		h.Create(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("repo access enforce rejects mismatched OIDC repo", func(t *testing.T) {
		sub := authapi.Subject{
			Kind:       "oidc",
			Role:       policy.RoleUploader,
			Repository: "mattermost/repo-a",
		}
		if err := authapi.CheckRepoAccess(context.Background(), authapi.AuthzEnforce, sub, "mattermost/repo-b"); err == nil {
			t.Fatal("expected CheckRepoAccess to reject mismatched repo in enforce mode")
		}
		if err := authapi.CheckRepoAccess(context.Background(), authapi.AuthzEnforce, sub, "Mattermost/Repo-A.git"); err != nil {
			t.Fatalf("expected normalized repo match to pass, got %v", err)
		}
		if err := authapi.CheckRepoAccess(context.Background(), authapi.AuthzLogOnly, sub, "mattermost/repo-b"); err != nil {
			t.Fatalf("expected log-only mode to allow mismatched repo, got %v", err)
		}
	})

	t.Run("toBatchInput rejects invalid or blank UUIDs", func(t *testing.T) {
		for _, bad := range []string{"not-a-uuid", "", "   "} {
			v := bad
			if _, err := toBatchInput(createBatchBody{
				Repository:    "mattermost/mattermost",
				ReportGroupID: &v,
				Verdicts:      boundedVerdictItems{{Label: "flaky"}},
			}); err == nil {
				t.Fatalf("expected error for invalid report_group_id UUID %q", v)
			}
			if _, err := toBatchInput(createBatchBody{
				Repository: "mattermost/mattermost",
				Verdicts:   boundedVerdictItems{{TestID: &v, Label: "flaky"}},
			}); err == nil {
				t.Fatalf("expected error for invalid test_id UUID %q", v)
			}
			if _, err := toBatchInput(createBatchBody{
				Repository: "mattermost/mattermost",
				Verdicts:   boundedVerdictItems{{SignatureID: &v, Label: "flaky"}},
			}); err == nil {
				t.Fatalf("expected error for invalid signature_id UUID %q", v)
			}
			if _, err := toBatchInput(createBatchBody{
				Repository: "mattermost/mattermost",
				Verdicts:   boundedVerdictItems{{ReusedFromID: &v, Label: "flaky"}},
			}); err == nil {
				t.Fatalf("expected error for invalid reused_from_id UUID %q", v)
			}
		}
	})
}

func TestBySignature_Validation(t *testing.T) {
	h := &Handlers{
		Store:  &verdicts.Store{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	call := func(target, fp string) int {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("fingerprint", fp)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		rec := httptest.NewRecorder()
		h.BySignature(rec, req)
		return rec.Code
	}

	if code := call("/api/v1/verdicts/by-signature/", "  "); code != http.StatusBadRequest {
		t.Fatalf("empty fingerprint status = %d, want 400", code)
	}
	for _, q := range []string{"abc", "0", "-1", "366", "", "%20%20"} {
		if code := call("/api/v1/verdicts/by-signature/deadbeef?window_days="+q, "deadbeef"); code != http.StatusBadRequest {
			t.Fatalf("window_days=%s status = %d, want 400", q, code)
		}
	}
	for _, repo := range []string{"", "%20%20", ".git", ".GIT"} {
		if code := call("/api/v1/verdicts/by-signature/deadbeef?repository="+repo, "deadbeef"); code != http.StatusBadRequest {
			t.Fatalf("repository=%s status = %d, want 400", repo, code)
		}
	}
}

func TestCreate_TrailingBytesMaxBytesReturns413(t *testing.T) {
	h := &Handlers{
		Store:     &verdicts.Store{},
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		AuthzMode: authapi.AuthzEnforce,
	}

	prefix := `{"repository":"mattermost/mattermost","verdicts":[{"label":"flaky"}]}`
	padLen := MaxCreateBodyBytes - len(prefix) + 64
	payload := append([]byte(prefix), bytes.Repeat([]byte(" "), padLen)...)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/verdicts", bytes.NewReader(payload))
	req = req.WithContext(authapi.WithSubject(req.Context(), authapi.Subject{
		Kind: "apikey",
		Role: policy.RoleUploader,
	}))
	rec := httptest.NewRecorder()
	h.Create(rec, req)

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
}

func TestCreate_RejectsOverMaxBatchSizeDuringDecode(t *testing.T) {
	h := &Handlers{
		Store:     &verdicts.Store{},
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		AuthzMode: authapi.AuthzEnforce,
	}

	items := make([]string, verdicts.MaxBatchSize+1)
	for i := range items {
		items[i] = `{"label":"flaky"}`
	}
	payload := `{"repository":"mattermost/mattermost","verdicts":[` + strings.Join(items, ",") + `]}`

	req := httptest.NewRequest(http.MethodPost, "/api/v1/verdicts", strings.NewReader(payload))
	req = req.WithContext(authapi.WithSubject(req.Context(), authapi.Subject{
		Kind: "apikey",
		Role: policy.RoleUploader,
	}))
	rec := httptest.NewRecorder()
	h.Create(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
}

type spyKPIInvalidator struct {
	calls atomic.Int32
}

func (s *spyKPIInvalidator) InvalidateCache() {
	s.calls.Add(1)
}

func TestCreate_InvalidatesKPICacheWithoutReportGroupID(t *testing.T) {
	inv := &spyKPIInvalidator{}
	var capturedInput verdicts.BatchInput
	h := &Handlers{
		Store:          &verdicts.Store{},
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		AuthzMode:      authapi.AuthzEnforce,
		KPIInvalidator: inv,
		createBatch: func(_ context.Context, input verdicts.BatchInput) ([]verdicts.CreatedVerdict, error) {
			capturedInput = input
			return []verdicts.CreatedVerdict{{
				ID:         uuid.New(),
				Repository: input.Repository,
				Label:      "flaky",
				Created:    true,
			}}, nil
		},
	}

	sigID := uuid.NewString()
	body := `{"repository":"mattermost/mattermost","verdicts":[{"signature_id":"` + sigID + `","label":"flaky"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/verdicts", strings.NewReader(body))
	req = req.WithContext(authapi.WithSubject(req.Context(), authapi.Subject{
		Kind: "apikey",
		Role: policy.RoleUploader,
	}))
	rec := httptest.NewRecorder()
	h.Create(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if capturedInput.ReportGroupID != nil {
		t.Fatalf("ReportGroupID = %v, want nil", capturedInput.ReportGroupID)
	}
	if got := inv.calls.Load(); got != 1 {
		t.Fatalf("InvalidateCache calls = %d, want 1", got)
	}
}

func TestPR146CodeRabbitFixes(t *testing.T) {
	t.Run("default log-only AuthzMode still enforces RoleUploader and OIDC repo match on Create", func(t *testing.T) {
		for _, mode := range []authapi.AuthzMode{"", authapi.AuthzLogOnly} {
			h := &Handlers{
				Store:     &verdicts.Store{},
				Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
				AuthzMode: mode,
			}

			// Viewer with matching repo must receive 403.
			viewerReq := httptest.NewRequest(http.MethodPost, "/api/v1/verdicts",
				strings.NewReader(`{"repository":"mattermost/repo-a","verdicts":[{"label":"flaky"}]}`))
			viewerReq = viewerReq.WithContext(authapi.WithSubject(viewerReq.Context(), authapi.Subject{
				Kind:       "oidc",
				Role:       policy.RoleViewer,
				Repository: "mattermost/repo-a",
			}))
			viewerRec := httptest.NewRecorder()
			h.Create(viewerRec, viewerReq)
			if viewerRec.Code != http.StatusForbidden {
				t.Fatalf("mode=%q viewer status = %d, want 403", mode, viewerRec.Code)
			}

			// Uploader targeting another repo must receive 403.
			mismatchReq := httptest.NewRequest(http.MethodPost, "/api/v1/verdicts",
				strings.NewReader(`{"repository":"mattermost/repo-b","verdicts":[{"label":"flaky"}]}`))
			mismatchReq = mismatchReq.WithContext(authapi.WithSubject(mismatchReq.Context(), authapi.Subject{
				Kind:       "oidc",
				Role:       policy.RoleUploader,
				Repository: "mattermost/repo-a",
			}))
			mismatchRec := httptest.NewRecorder()
			h.Create(mismatchRec, mismatchReq)
			if mismatchRec.Code != http.StatusForbidden {
				t.Fatalf("mode=%q mismatched OIDC repo status = %d, want 403", mode, mismatchRec.Code)
			}

			// Matching uploader clears authz checks and reaches payload validation (400 for invalid UUID).
			matchReq := httptest.NewRequest(http.MethodPost, "/api/v1/verdicts",
				strings.NewReader(`{"repository":"mattermost/repo-a","report_group_id":"not-a-uuid","verdicts":[{"label":"flaky"}]}`))
			matchReq = matchReq.WithContext(authapi.WithSubject(matchReq.Context(), authapi.Subject{
				Kind:       "oidc",
				Role:       policy.RoleUploader,
				Repository: "mattermost/repo-a",
			}))
			matchRec := httptest.NewRecorder()
			h.Create(matchRec, matchReq)
			if matchRec.Code != http.StatusBadRequest {
				t.Fatalf("mode=%q matching OIDC uploader status = %d, want 400 (past authz)", mode, matchRec.Code)
			}
		}
	})

	t.Run("BySignature rejects non-canonical zero-padded or signed window_days and whitespace escaped fingerprint", func(t *testing.T) {
		h := &Handlers{
			Store:  &verdicts.Store{},
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		r := chi.NewRouter()
		r.Get("/api/v1/verdicts/by-signature/{fingerprint}", h.BySignature)

		for _, badWin := range []string{"08", "010", "+8", "%208%20", "0"} {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/verdicts/by-signature/deadbeef?window_days="+badWin, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("window_days=%q status = %d, want 400", badWin, rec.Code)
			}
		}

		// Percent-encoded whitespace routes via RawPath and decodes to blank -> 400.
		req := httptest.NewRequest(http.MethodGet, "/api/v1/verdicts/by-signature/%20%20", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("escaped whitespace fingerprint status = %d, want 400", rec.Code)
		}
	})
}
