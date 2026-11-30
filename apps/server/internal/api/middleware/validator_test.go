package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/config"
)

const testSpecPath = "../../../api/openapi.yaml"

// testHost is the spec's local server: the router only matches declared hosts.
const testHost = "http://localhost:8080"

const testRID = "11111111-1111-1111-1111-111111111111"

const testMaxBody = 1 << 20

func TestValidatorBodyValidation(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	var got []byte // body the downstream handler saw
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))

	upload := "/api/v1/reports/upload/" + testRID + "/" + testRID
	tests := []struct {
		name, path, contentType, body string
		want                          int
	}{
		// Upload routes: the body is not validated, so a wrong content type passes.
		{"upload json skips body", upload + "/json", "text/plain", "not multipart", http.StatusNoContent},
		{"upload screenshots skips body", upload + "/screenshots", "text/plain", "not multipart", http.StatusNoContent},
		{"orchestration screenshots skips body", "/api/v1/orchestration/screenshots", "text/plain", "not multipart", http.StatusNoContent},
		{"legacy upload skips body", "/api/v1/reports", "text/plain", "not multipart", http.StatusNoContent},
		// Non-upload routes still validate the body.
		{"begin rejects missing fields", "/api/v1/reports/begin", "application/json", "{}", http.StatusBadRequest},
		{"begin rejects wrong content type", "/api/v1/reports/begin", "text/plain", "{}", http.StatusBadRequest},
		{"begin accepts valid body", "/api/v1/reports/begin", "application/json",
			`{"repository":"o/r","commit":"abc","gh_run_id":"1","framework":"playwright","name":"n","total_reports_expected":2}`,
			http.StatusNoContent},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, testHost+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			rec := httptest.NewRecorder()
			got = nil
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("POST %s: got %d, want %d; body=%s", tc.path, rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusNoContent && string(got) != tc.body {
				t.Fatalf("POST %s: handler saw body %q, want %q", tc.path, got, tc.body)
			}
		})
	}
}

// Parameter validation survives the upload opt-out: it is per operation, and
// kin-openapi does not enforce `format: uuid`, so the handlers still parse
// {rid}/{uid} themselves. Query constraints are the observable proof.
func TestValidatorParamValidation(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for q, want := range map[string]int{"limit=0": http.StatusBadRequest, "limit=201": http.StatusBadRequest, "limit=5": http.StatusNoContent} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, testHost+"/api/v1/reports?"+q, nil))
		if rec.Code != want {
			t.Errorf("GET /api/v1/reports?%s: got %d, want %d", q, rec.Code, want)
		}
	}
}

// The multipart set is derived from the spec, so a new upload route skips body
// validation without anyone editing a list.
func TestStreamedOperations(t *testing.T) {
	loader := &openapi3.Loader{Context: context.Background()}
	doc, err := loader.LoadFromFile(testSpecPath)
	if err != nil {
		t.Fatalf("load spec: %v", err)
	}
	streamed := streamedOperations(doc)
	var got []string
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if streamed[op] {
				got = append(got, method+" "+path)
			}
		}
	}
	sort.Strings(got)
	want := []string{
		"POST /api/v1/orchestration/screenshots",
		"POST /api/v1/reports/upload/{rid}/{uid}/json",
		"POST /api/v1/reports/upload/{rid}/{uid}/screenshots",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("streamed operations = %v, want %v", got, want)
	}
}

// JSON bodies over the limit are rejected with 413 before the handler runs;
// streamed multipart bodies are left to the handler's own upload limits.
func TestValidatorBodyLimit(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	const limit = 64
	var called bool
	var got []byte
	h := v.Middleware(limit)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		got, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))

	big := `{"repository":"o/r","commit":"abc","gh_run_id":"1","framework":"playwright","name":"` + strings.Repeat("n", limit) + `","total_reports_expected":2}`
	upload := "/api/v1/reports/upload/" + testRID + "/" + testRID + "/json"
	tests := []struct {
		name, path, contentType string
		want                    int
		wantCalled              bool
	}{
		{"json over limit", "/api/v1/reports/begin", "application/json", http.StatusRequestEntityTooLarge, false},
		{"multipart over limit reaches handler", upload, "multipart/form-data; boundary=x", http.StatusNoContent, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called, got = false, nil
			req := httptest.NewRequest(http.MethodPost, testHost+tc.path, strings.NewReader(big))
			req.Header.Set("Content-Type", tc.contentType)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want || called != tc.wantCalled {
				t.Fatalf("POST %s: got %d (handler called %v), want %d (%v); body=%s",
					tc.path, rec.Code, called, tc.want, tc.wantCalled, rec.Body.String())
			}
			if tc.wantCalled && string(got) != big {
				t.Fatalf("handler saw %d bytes, want %d", len(got), len(big))
			}
			if !tc.wantCalled && !strings.Contains(rec.Body.String(), "PAYLOAD_TOO_LARGE") {
				t.Fatalf("body = %s, want PAYLOAD_TOO_LARGE", rec.Body.String())
			}
		})
	}
}

// Production traffic arrives with the deployment's own Host (and plain http
// behind the ALB), which the spec's example servers never list. Matching must
// not depend on them, or validation silently turns off.
func TestValidatorIgnoresServerHost(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	req := httptest.NewRequest(http.MethodPost, "http://tsio.internal.test/api/v1/reports/begin", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d, want 400: an unlisted host bypassed validation", rec.Code)
	}
}

// countingReader records how much of the body was consumed.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// kin-openapi's security phase reads the whole body before AuthenticationFunc,
// even with ExcludeRequestBody. Streamed uploads must reach the handler unread.
func TestValidatorDoesNotBufferStreamedBody(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	body := &countingReader{r: strings.NewReader(strings.Repeat("x", 1<<20))}
	var readBefore int
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		readBefore = body.n
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, path := range []string{
		"/api/v1/reports/upload/" + testRID + "/" + testRID + "/json",
		"/api/v1/orchestration/screenshots",
	} {
		body.r, body.n = strings.NewReader(strings.Repeat("x", 1<<20)), 0
		req := httptest.NewRequest(http.MethodPost, testHost+path, body)
		req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent || readBefore != 0 {
			t.Errorf("POST %s: got %d, validator read %d bytes before the handler; want 204 and 0", path, rec.Code, readBefore)
		}
	}
}

// orchIdentity is a valid composite + worker identity for orchestration bodies.
func orchIdentity() map[string]any {
	return map[string]any{
		"repository": "o/r", "commit_sha": "abcdef1", "gh_run_id": "1", "name": "n",
		"gh_job_name": "shard-1", "gh_job_id": "42",
	}
}

func mustJSON(t *testing.T, fields map[string]any) string {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

// The validator runs on production traffic, so the spec must not reject what
// the handler accepts: these limits belong to the handler (batch_size is
// clamped to 64, the spec count is TSIO_ORCH_MAX_SPECS_PER_RUN, a missing
// admin key is a 401, test_cases are stored as sent).
func TestValidatorLeavesLimitsToHandler(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	var called bool
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))

	checkout := func(n int) string {
		body := orchIdentity()
		body["batch_size"] = n
		return mustJSON(t, body)
	}
	units := make([]map[string]any, 5001)
	for i := range units {
		units[i] = map[string]any{"spec_path": "spec.ts"}
	}
	begin := orchIdentity()
	begin["total_reports_expected"] = 2
	begin["dispatch_units"] = units
	// The dispatch-run mappers send "" for a test without a title.
	untitled := orchIdentity()
	untitled["results"] = []map[string]any{{
		"spec_path": "spec.ts", "status": "passed",
		"test_cases": []map[string]any{{"title": "", "full_title": "", "status": "passed", "ordinal": 0}},
	}}

	tests := []struct{ name, path, body string }{
		{"checkout batch_size 64", "/api/v1/orchestration/checkout", checkout(64)},
		{"checkout batch_size 65", "/api/v1/orchestration/checkout", checkout(65)},
		{"begin 5001 dispatch units", "/api/v1/orchestration/begin", mustJSON(t, begin)},
		{"oidc-policies without X-Admin-Key", "/api/v1/auth/oidc-policies", `{"repository_pattern":"o/*","role":"uploader"}`},
		{"complete with an untitled test case", "/api/v1/orchestration/complete", mustJSON(t, untitled)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			req := httptest.NewRequest(http.MethodPost, testHost+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNoContent || !called {
				t.Fatalf("POST %s: got %d (handler called %v), want 204; body=%s", tc.path, rec.Code, called, rec.Body.String())
			}
		})
	}
}

// A failing lease's completion carries every attempt's error_message and
// error_stack. A 413 there is not retried, so the default cap must fit one
// well past the old 10 MiB.
func TestValidatorDefaultLimitFitsLargeComplete(t *testing.T) {
	// Read the shipped default from the struct tag: config.Load would pick up
	// a developer's .env.
	field, _ := reflect.TypeFor[config.Config]().FieldByName("MaxJSONBodyBytes")
	limit, err := strconv.ParseInt(field.Tag.Get("envDefault"), 10, 64)
	if err != nil {
		t.Fatalf("parse MaxJSONBodyBytes envDefault: %v", err)
	}
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	var got int
	h := v.Middleware(limit)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = len(b)
		w.WriteHeader(http.StatusNoContent)
	}))

	body := orchIdentity()
	body["results"] = []map[string]any{{
		"spec_path": "spec.ts", "status": "failed",
		"error_message": "boom", "error_stack": strings.Repeat("x", 11<<20),
	}}
	payload := mustJSON(t, body)
	req := httptest.NewRequest(http.MethodPost, testHost+"/api/v1/orchestration/complete", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	// kin-openapi re-encodes the body with spec defaults filled in, so it can
	// grow; the handler must still get all of it.
	if rec.Code != http.StatusNoContent || got < len(payload) {
		t.Fatalf("got %d, handler saw %d of %d bytes; want 204 and the whole body (limit %d)",
			rec.Code, got, len(payload), limit)
	}
}

// A route the spec does not describe skips validation but keeps the body cap,
// unless the body is multipart (handlers stream those under their own limits).
func TestValidatorCapsUnmatchedRoutes(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	const limit = 64
	var readErr error
	var got int
	h := v.Middleware(limit)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		got, readErr = len(b), err
		w.WriteHeader(http.StatusNoContent)
	}))
	big := strings.Repeat("x", 2*limit)
	for _, tc := range []struct {
		contentType string
		wantCapped  bool
	}{
		{"application/json", true},
		{"multipart/form-data; boundary=x", false},
	} {
		t.Run(tc.contentType, func(t *testing.T) {
			readErr, got = nil, 0
			req := httptest.NewRequest(http.MethodPost, testHost+"/api/v1/not-in-spec", strings.NewReader(big))
			req.Header.Set("Content-Type", tc.contentType)
			h.ServeHTTP(httptest.NewRecorder(), req)
			var maxErr *http.MaxBytesError
			if capped := errors.As(readErr, &maxErr); capped != tc.wantCapped {
				t.Fatalf("handler read %d bytes, err %v; want capped=%v", got, readErr, tc.wantCapped)
			}
			if !tc.wantCapped && got != len(big) {
				t.Fatalf("handler read %d bytes, want %d", got, len(big))
			}
		})
	}
}

// Parameters are still validated on a multipart operation whose body the
// validator skips: a missing required query param is a 400, and a valid one
// lets the body reach the handler unread.
func TestValidatorMultipartParams(t *testing.T) {
	v, err := NewOpenAPIValidator("testdata/multipart_param.yaml")
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	body := &countingReader{}
	var called bool
	var readBefore int
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called, readBefore = true, body.n
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		query      string
		want       int
		wantCalled bool
	}{
		{"", http.StatusBadRequest, false},
		{"?kind=json", http.StatusNoContent, true},
	} {
		t.Run("query="+tc.query, func(t *testing.T) {
			called, readBefore = false, -1
			body.r, body.n = strings.NewReader(strings.Repeat("x", 1<<20)), 0
			req := httptest.NewRequest(http.MethodPost, "http://any.host/upload"+tc.query, body)
			req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want || called != tc.wantCalled {
				t.Fatalf("got %d (handler called %v), want %d (%v); body=%s", rec.Code, called, tc.want, tc.wantCalled, rec.Body.String())
			}
			if tc.wantCalled && readBefore != 0 {
				t.Fatalf("validator read %d bytes before the handler, want 0", readBefore)
			}
		})
	}
}
