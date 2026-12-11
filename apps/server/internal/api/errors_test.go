package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/storage"
)

func TestWriteError_maps(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"bad request", ErrBadRequest, http.StatusBadRequest, "BAD_REQUEST"},
		{"query too short", ErrQueryTooShort, http.StatusBadRequest, "QUERY_TOO_SHORT"},
		{"unauthorized", ErrUnauthorized, http.StatusUnauthorized, "UNAUTHORIZED"},
		{"session expired", ErrSessionExpired, http.StatusUnauthorized, "SESSION_EXPIRED"},
		{"forbidden", ErrForbidden, http.StatusForbidden, "FORBIDDEN"},
		{"not found", ErrNotFound, http.StatusNotFound, "NOT_FOUND"},
		{"conflict", ErrConflict, http.StatusConflict, "CONFLICT"},
		{"too large", ErrTooLarge, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE"},
		{"storage not found", storage.ErrNotFound, http.StatusNotFound, "NOT_FOUND"},
		{"wrapped bad request", fmt.Errorf("context: %w", ErrBadRequest), http.StatusBadRequest, "BAD_REQUEST"},
		{"unknown error", errors.New("boom"), http.StatusInternalServerError, "INTERNAL_ERROR"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/api/v1/thing", nil)

			WriteError(w, r, c.err)

			if got := w.Code; got != c.wantStatus {
				t.Errorf("status = %d, want %d", got, c.wantStatus)
			}
			if got := w.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			var body Error
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode json: %v", err)
			}
			if body.Code != c.wantCode {
				t.Errorf("error = %q, want %q", body.Code, c.wantCode)
			}
			if body.Message == "" {
				t.Errorf("message empty for %s", c.name)
			}
		})
	}
}

func TestWriteError_internalHidesDetail(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/oops", nil)

	WriteError(w, r, errors.New("secret internal detail: database password leaked"))

	var body Error
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Message == "secret internal detail: database password leaked" {
		t.Fatalf("internal detail leaked: %q", body.Message)
	}
	if body.Code != "INTERNAL_ERROR" {
		t.Errorf("code = %q, want INTERNAL_ERROR", body.Code)
	}
}

func TestWriteErrorCode(t *testing.T) {
	w := httptest.NewRecorder()
	WriteErrorCode(w, http.StatusBadRequest, "VALIDATION_FAILED", "field 'name' is required")

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
	var body Error
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Code != "VALIDATION_FAILED" || body.Message != "field 'name' is required" {
		t.Errorf("body = %+v", body)
	}
}

func captureDefaultLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestWriteError_logsServerErrors(t *testing.T) {
	buf := captureDefaultLog(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/thing", nil)

	WriteError(w, r, errors.New("pool exhausted"))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	out := buf.String()
	if !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "pool exhausted") {
		t.Errorf("log = %q, want an ERROR line carrying the cause", out)
	}
	if strings.Contains(w.Body.String(), "pool exhausted") {
		t.Errorf("response body leaks the cause: %s", w.Body.String())
	}
}

func TestWriteError_clientErrorsNotLogged(t *testing.T) {
	buf := captureDefaultLog(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/thing", nil)

	WriteError(w, r, ErrNotFound)

	if buf.Len() != 0 {
		t.Errorf("log = %q, want nothing for a 404", buf.String())
	}
}

func TestWriteError_clientAbortIs499(t *testing.T) {
	buf := captureDefaultLog(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/thing", nil).WithContext(ctx)

	WriteError(w, r, context.Canceled)

	if w.Code != statusClientClosedRequest {
		t.Fatalf("status = %d, want %d", w.Code, statusClientClosedRequest)
	}
	var body Error
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	if body.Code != "CLIENT_CLOSED_REQUEST" {
		t.Errorf("error = %q, want CLIENT_CLOSED_REQUEST", body.Code)
	}
	if strings.Contains(buf.String(), "level=ERROR") {
		t.Errorf("client abort logged at ERROR: %q", buf.String())
	}
}
