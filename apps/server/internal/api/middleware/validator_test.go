package middleware

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/config"
)

const testSpecPath = "../../../api/openapi.yaml"

const testHost = "http://localhost:8080"
const localDeployment = "http://localhost:18080"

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

	tests := []struct {
		name, path, contentType, body string
		want                          int
	}{
		{"legacy upload ignores body", "/api/v1/reports", "text/plain", "not multipart", http.StatusNoContent},
		{"begin rejects missing fields", "/api/v1/reports/begin", "application/json", "{}", http.StatusBadRequest},
		{"begin rejects wrong content type", "/api/v1/reports/begin", "text/plain", "{}", http.StatusBadRequest},
		{"begin accepts valid body", "/api/v1/reports/begin", "application/json",
			`{"repository":"o/r","commit":"abc","gh_run_id":"1","framework":"playwright","name":"n","total_reports_expected":2}`,
			http.StatusNoContent},
		{"begin accepts valid run context", "/api/v1/reports/begin", "application/json",
			`{"repository":"o/r","commit":"abc","gh_run_id":"1","framework":"playwright","name":"n","total_reports_expected":2,"stage":"nightly","event_name":"schedule","base_ref":"main","head_ref":"feat/x","platform":"linux","server_version":"10.5","app_version":"2.25","edition":"enterprise"}`,
			http.StatusNoContent},
		{"begin rejects invalid stage", "/api/v1/reports/begin", "application/json",
			`{"repository":"o/r","commit":"abc","gh_run_id":"1","framework":"playwright","name":"n","total_reports_expected":2,"stage":"bogus"}`,
			http.StatusBadRequest},
		{"orchestration begin accepts run context", "/api/v1/orchestration/begin", "application/json",
			`{"repository":"o/r","commit_sha":"abcdef1","gh_run_id":"1","gh_run_attempt":"1","framework":"playwright","name":"n","lease_timeout_ms":300000,"idle_timeout_ms":600000,"retest_on_fail":false,"retest_budget":1,"total_reports_expected":1,"dispatch_units":[{"spec_path":"a.spec.ts"}],"stage":"manual","event_name":"workflow_dispatch","platform":"ios"}`,
			http.StatusNoContent},
		{"orchestration begin rejects invalid stage", "/api/v1/orchestration/begin", "application/json",
			`{"repository":"o/r","commit_sha":"abcdef1","gh_run_id":"1","name":"n","total_reports_expected":1,"dispatch_units":[{"spec_path":"a.spec.ts"}],"stage":"invalid"}`,
			http.StatusBadRequest},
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
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		got, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	})
	jsonHandler := v.Middleware(limit)(next)
	uploadHandler := v.StreamingMiddleware(next)

	big := `{"repository":"o/r","commit":"abc","gh_run_id":"1","framework":"playwright","name":"` + strings.Repeat("n", limit) + `","total_reports_expected":2}`
	upload := "/api/v1/reports/upload/" + testRID + "/" + testRID + "/json"
	tests := []struct {
		name, path, contentType string
		handler                 http.Handler
		want                    int
		wantCalled              bool
	}{
		{"json over limit", "/api/v1/reports/begin", "application/json", jsonHandler, http.StatusRequestEntityTooLarge, false},
		{"multipart over limit reaches handler", upload, "multipart/form-data; boundary=x", uploadHandler, http.StatusNoContent, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called, got = false, nil
			req := httptest.NewRequest(http.MethodPost, testHost+tc.path, strings.NewReader(big))
			req.Header.Set("Content-Type", tc.contentType)
			rec := httptest.NewRecorder()
			tc.handler.ServeHTTP(rec, req)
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
	req := httptest.NewRequest(http.MethodPost, localDeployment+"/api/v1/reports/begin", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d, want 400: the validator missed the route on an unlisted host", rec.Code)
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
	h := v.StreamingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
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
// clamped to 64, the spec count is TSIO_ORCH_MAX_SPECS_PER_RUN, and
// test_cases are stored as sent).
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
		{"checkout batch_size 0", "/api/v1/orchestration/checkout", checkout(0)},
		{"checkout batch_size 64", "/api/v1/orchestration/checkout", checkout(64)},
		{"checkout batch_size 65", "/api/v1/orchestration/checkout", checkout(65)},
		{"begin 5001 dispatch units", "/api/v1/orchestration/begin", mustJSON(t, begin)},
		{"complete with an untitled test case", "/api/v1/orchestration/complete", mustJSON(t, untitled)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			req := httptest.NewRequest(http.MethodPost, localDeployment+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNoContent || !called {
				t.Fatalf("POST %s: got %d (handler called %v), want 204; body=%s", tc.path, rec.Code, called, rec.Body.String())
			}
		})
	}
}

func TestValidatorCompletionBodyLimits(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	result := map[string]any{"spec_path": "spec.ts", "status": "failed"}
	body := orchIdentity()
	body["results"] = []map[string]any{result}
	compact := mustJSON(t, body)
	result["error_stack"] = strings.Repeat("x", 11<<20)
	large := mustJSON(t, body)

	for _, tc := range []struct {
		name, configField, payload string
		want                       int
	}{
		{"standard limit rejects a large completion", "MaxJSONBodyBytes", large, http.StatusRequestEntityTooLarge},
		{"compact completion fits the standard limit", "MaxJSONBodyBytes", compact, http.StatusNoContent},
		{"completion limit fits the original request", "MaxOrchestrationCompleteBodyBytes", large, http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Read the shipped default without loading a developer's local config.
			field, _ := reflect.TypeFor[config.Config]().FieldByName(tc.configField)
			limit, err := strconv.ParseInt(field.Tag.Get("envDefault"), 10, 64)
			if err != nil {
				t.Fatalf("parse %s envDefault: %v", tc.configField, err)
			}
			h := v.Middleware(limit)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, err := io.ReadAll(r.Body)
				// The validator can add schema defaults when it re-encodes the body.
				if err != nil || len(got) < len(tc.payload) {
					t.Errorf("handler read %d of %d bytes, err=%v", len(got), len(tc.payload), err)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			req := httptest.NewRequest(http.MethodPost, localDeployment+"/api/v1/orchestration/complete", strings.NewReader(tc.payload))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d; response=%s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestValidatorCapsUnmatchedRoutes(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	const limit = 64
	big := strings.Repeat("x", 2*limit)
	for _, tc := range []struct {
		name, contentType, body string
		streamed                bool
		want                    int
	}{
		{"oversized JSON", "application/json", big, false, http.StatusRequestEntityTooLarge},
		{"oversized body labeled multipart", "multipart/form-data; boundary=x", big, false, http.StatusRequestEntityTooLarge},
		{"valid JSON", "application/json", `{}`, false, http.StatusNoContent},
		{"mounted upload", "multipart/form-data; boundary=x", big, true, http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, err := io.ReadAll(r.Body)
				if err != nil || string(got) != tc.body {
					t.Errorf("handler read %q, err=%v, want %q", got, err, tc.body)
				}
				w.WriteHeader(http.StatusNoContent)
			})
			h := v.Middleware(limit)(next)
			if tc.streamed {
				h = v.StreamingMiddleware(next)
			}
			// A non-seekable source models an unknown-length request body.
			body := &countingReader{r: strings.NewReader(tc.body)}
			req := httptest.NewRequest(http.MethodPost, localDeployment+"/api/v1/not-in-spec", body)
			req.Header.Set("Content-Type", tc.contentType)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d; response=%s", rec.Code, tc.want, rec.Body.String())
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
	h := v.StreamingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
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
			req := httptest.NewRequest(http.MethodPost, localDeployment+"/upload"+tc.query, body)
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

func TestValidatorKeepsLimitWhenSchemaDeclaresMultipart(t *testing.T) {
	v, err := NewOpenAPIValidator("testdata/multipart_param.yaml")
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	const limit = 64
	h := v.Middleware(limit)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodPost, localDeployment+"/upload?kind=json", strings.NewReader(strings.Repeat("x", 2*limit)))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("got %d, want 413; response=%s", rec.Code, rec.Body.String())
	}
}

func TestValidatorMaxBytesError(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	h := v.Middleware(64)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	body := `{"repository":"mattermost/mattermost","verdicts":[{"label":"` + strings.Repeat("a", 128) + `"}]}`
	req := httptest.NewRequest(http.MethodPost, testHost+"/api/v1/verdicts", strings.NewReader(body))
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
}

func TestValidatorRejectsMalformedRawQueryBeforeDefaults(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	h := v.Middleware(1024)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/v1/reports?repository=%ZZ", http.StatusBadRequest},
		{"/api/v1/reports/grouped?repository=%ZZ", http.StatusBadRequest},
		{"/api/v1/reports?repository=mattermost/desktop", http.StatusNoContent},
		{"/api/v1/reports/grouped?repository=mattermost/desktop", http.StatusNoContent},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, testHost+tc.path, nil))
		if rec.Code != tc.want {
			t.Fatalf("%s status = %d, want %d (body=%s)", tc.path, rec.Code, tc.want, rec.Body.String())
		}
	}
}

func TestValidatorLogOnly(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	var logs strings.Builder
	v.LogOnly = true
	v.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	tests := []struct {
		name, path, body string
		maxBody          int64
		want             int
		wantLogMsg       string
		wantRequestBytes bool
	}{
		{"schema failure passes body through", "/api/v1/reports/begin", "{}", testMaxBody, http.StatusNoContent, "openapi validation failed (log-only)", false},
		{"oversized body still 413", "/api/v1/reports/begin", `{"pad":"` + strings.Repeat("x", 64) + `"}`, 16, http.StatusRequestEntityTooLarge, "request body too large", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			var got []byte
			h := v.Middleware(tc.maxBody)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, _ = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusNoContent)
			}))
			req := httptest.NewRequest(http.MethodPost, testHost+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d; body=%s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusNoContent && string(got) != tc.body {
				t.Fatalf("handler saw body %q, want %q", got, tc.body)
			}
			out := logs.String()
			if !strings.Contains(out, tc.wantLogMsg) {
				t.Fatalf("expected %q in logs; logs=%s", tc.wantLogMsg, out)
			}
			if tc.wantRequestBytes && !strings.Contains(out, "request_bytes="+strconv.Itoa(len(tc.body))) {
				t.Fatalf("expected request_bytes=%d in logs; logs=%s", len(tc.body), out)
			}
		})
	}
}

func TestValidatorLogOnlyMalformedRawQuery(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	var logs strings.Builder
	v.LogOnly = true
	v.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	called := false
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, testHost+"/api/v1/reports?repository=%ZZSECRET", nil))
	if !called || rec.Code != http.StatusNoContent {
		t.Fatalf("called=%v status=%d, want handler called with 204", called, rec.Code)
	}
	out := logs.String()
	if !strings.Contains(out, "location=query") || !strings.Contains(out, "reason=\"malformed query string\"") {
		t.Fatalf("missing location/reason in logs: %s", out)
	}
	if strings.Contains(out, "%ZZ") || strings.Contains(out, "SECRET") {
		t.Fatalf("log leaked raw query: %s", out)
	}
}

func TestValidatorLogOnlyParameterFailureBody(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	v.LogOnly = true
	v.Logger = slog.New(slog.DiscardHandler)

	tests := []struct {
		name, body string
		maxBody    int64
		want       int
	}{
		{"small body reaches handler intact", "small", testMaxBody, http.StatusNoContent},
		{"oversized body still 413", strings.Repeat("x", 64), 16, http.StatusRequestEntityTooLarge},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			var got []byte
			h := v.Middleware(tc.maxBody)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				got, _ = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusNoContent)
			}))
			req := httptest.NewRequest(http.MethodGet, testHost+"/api/v1/reports?limit=bad", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d; body=%s", rec.Code, tc.want, rec.Body.String())
			}
			if called != (tc.want == http.StatusNoContent) {
				t.Fatalf("handler called = %v with status %d", called, tc.want)
			}
			if called && string(got) != tc.body {
				t.Fatalf("handler saw body %q, want %q", got, tc.body)
			}
		})
	}
}

func TestValidatorLogOnlyOmitsRejectedValue(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	var logs strings.Builder
	v.LogOnly = true
	v.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	const sentinel = "SENTINEL-PRIVATE-VALUE"
	body := `{"repository":"o/r","commit":"abc","gh_run_id":"1","framework":"playwright","name":"n","total_reports_expected":"` + sentinel + `"}`
	var got []byte
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodPost, testHost+"/api/v1/reports/begin", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("got %d, want 204; body=%s", rec.Code, rec.Body.String())
	}
	if string(got) != body {
		t.Fatalf("handler saw body %q, want %q", got, body)
	}
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("expected warn log; logs=%s", logs.String())
	}
	if strings.Contains(logs.String(), sentinel) {
		t.Fatalf("log leaked rejected value: %s", logs.String())
	}
}

func TestValidatorLogOnlyParameterLocation(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	var logs strings.Builder
	v.LogOnly = true
	v.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, testHost+"/api/v1/reports?limit=999", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("got %d, want 204", rec.Code)
	}
	if !strings.Contains(logs.String(), "location=query/limit") {
		t.Fatalf("expected location=query/limit; logs=%s", logs.String())
	}
	if strings.Contains(logs.String(), "body/") || strings.Contains(logs.String(), "999") {
		t.Fatalf("log has body location or rejected value: %s", logs.String())
	}
}

func TestValidatorLogOnlyNilLogger(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	v.LogOnly = true
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodPost, testHost+"/api/v1/reports/begin", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("got %d, want 204", rec.Code)
	}
}

func TestValidator413LogsBodySize(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	var logs strings.Builder
	v.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	const limit = 16
	payload := `{"pad":"` + strings.Repeat("x", 64) + `"}`
	h := v.Middleware(limit)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	for _, tc := range []struct {
		name, path string
	}{
		{"matched route", "/api/v1/reports/begin"},
		{"unmatched route", "/api/v1/not-in-spec"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			req := httptest.NewRequest(http.MethodPost, testHost+tc.path, strings.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("got %d, want 413; body=%s", rec.Code, rec.Body.String())
			}
			out := logs.String()
			for _, want := range []string{
				"level=WARN",
				"request body too large",
				"method=POST",
				"path=" + tc.path,
				"request_bytes=" + strconv.Itoa(len(payload)),
				"max_bytes=" + strconv.Itoa(limit),
			} {
				if !strings.Contains(out, want) {
					t.Errorf("log output %q missing %q", out, want)
				}
			}
		})
	}

	t.Run("nil logger does not panic", func(t *testing.T) {
		v.Logger = nil
		req := httptest.NewRequest(http.MethodPost, testHost+"/api/v1/reports/begin", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("got %d, want 413", rec.Code)
		}
	})
}

func TestValidatorAllowsNormalizedStageForms(t *testing.T) {
	v, err := NewOpenAPIValidator(testSpecPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}

	var called bool
	h := v.Middleware(testMaxBody)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))

	post := func(path string, fields map[string]any) int {
		called = false
		req := httptest.NewRequest(http.MethodPost, testHost+path, strings.NewReader(mustJSON(t, fields)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	for _, stage := range []string{"PR", " Nightly ", "other", ""} {
		if code := post("/api/v1/reports/begin", map[string]any{
			"repository": "o/r", "commit": "abcdef1", "gh_run_id": "1",
			"framework": "playwright", "name": "n", "total_reports_expected": 1,
			"stage": stage,
		}); code != http.StatusNoContent || !called {
			t.Fatalf("reports/begin stage=%q: code=%d called=%v, want 204/true", stage, code, called)
		}
		if code := post("/api/v1/orchestration/begin", map[string]any{
			"repository": "o/r", "commit_sha": "abcdef1", "gh_run_id": "1",
			"framework": "playwright", "name": "n", "total_reports_expected": 1,
			"dispatch_units": []map[string]any{{"spec_path": "a.spec.ts"}},
			"stage":          stage,
		}); code != http.StatusNoContent || !called {
			t.Fatalf("orchestration/begin stage=%q: code=%d called=%v, want 204/true", stage, code, called)
		}
	}

	if code := post("/api/v1/reports/begin", map[string]any{
		"repository": "o/r", "commit": "abcdef1", "gh_run_id": "1",
		"framework": "playwright", "name": "n", "total_reports_expected": 1,
		"stage": "bogus",
	}); code != http.StatusBadRequest || called {
		t.Fatalf("reports/begin stage=bogus: code=%d called=%v, want 400/false", code, called)
	}
}
