package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"

	apimw "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/middleware"
	orchapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/orchestration"
)

// Public routes are validated (and their bodies capped) before auth; protected
// routes authenticate first, so an anonymous caller can't make the validator
// buffer a large body.
func TestValidatorBodyLimitWiring(t *testing.T) {
	v, err := apimw.NewOpenAPIValidator(specPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	h := Build(Deps{Logger: slog.New(slog.DiscardHandler), OpenAPIValidator: v, MaxJSONBodyBytes: 1 << 20})
	big := `{"pad":"` + strings.Repeat("x", publicMaxBodyBytes) + `"}`

	for path, want := range map[string]int{
		"/api/v1/reports/history":        http.StatusRequestEntityTooLarge,
		"/api/v1/reports/begin":          http.StatusUnauthorized,
		"/api/v1/orchestration/complete": http.StatusUnauthorized,
	} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(big))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("POST %s: got %d, want %d", path, rec.Code, want)
		}
	}
}

type trackedRequestBody struct {
	io.Reader
	read bool
}

func (b *trackedRequestBody) Read(p []byte) (int, error) {
	b.read = true
	return b.Reader.Read(p)
}

func TestAdminKeyBeforeBodyValidation(t *testing.T) {
	v, err := apimw.NewOpenAPIValidator(specPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	const key = "fixture-admin-key"
	h := Build(Deps{Logger: slog.New(slog.DiscardHandler), OpenAPIValidator: v, AdminKey: key})
	large := `{"repository_pattern":"` + strings.Repeat("x", publicMaxBodyBytes) + `","role":"viewer"}`
	for _, tc := range []struct {
		name, key, body string
		want            int
	}{
		{"missing admin key", "", large, http.StatusUnauthorized},
		{"wrong admin key", "wrong", `{"broken`, http.StatusUnauthorized},
		{"valid admin key with invalid schema", key, `{"role":"viewer"}`, http.StatusBadRequest},
		{"valid admin key with oversized body", key, large, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &trackedRequestBody{Reader: strings.NewReader(tc.body)}
			req := httptest.NewRequest(http.MethodPost, "http://localhost:18080/api/v1/auth/oidc-policies", body)
			req.Header.Set("Content-Type", "application/json")
			if tc.key != "" {
				req.Header.Set("X-Admin-Key", tc.key)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d; response=%s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusUnauthorized && body.read {
				t.Fatal("body was read before checking credentials")
			}
		})
	}
}

func TestOrchestrationCompletionUsesSeparateBodyLimit(t *testing.T) {
	v, err := apimw.NewOpenAPIValidator(specPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	r := chi.NewRouter()
	r.Route("/api/v1", func(r chi.Router) {
		orchapi.Register(r.With(v.Middleware(128)), r.With(v.Middleware(256)), r.With(v.StreamingMiddleware),
			&orchapi.Handlers{Logger: slog.New(slog.DiscardHandler)})
	})
	const identity = `"repository":"o/r","commit_sha":"abcdef1","gh_run_id":"1","name":"n","gh_job_name":"shard-1","gh_job_id":"42"`
	for _, tc := range []struct {
		path, payload string
		want          int
	}{
		{"checkout", `{` + identity + `,"batch_size":65,"pad":"` + strings.Repeat("x", 64) + `"}`, http.StatusRequestEntityTooLarge},
		{"complete", `{` + identity + `,"results":[{"spec_path":"spec.ts","status":"failed"}]}`, http.StatusUnauthorized},
		{"complete", `{` + identity + `,"results":[{"spec_path":"spec.ts","status":"failed","error_stack":"` + strings.Repeat("x", 128) + `"}]}`, http.StatusRequestEntityTooLarge},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://localhost:18080/api/v1/orchestration/"+tc.path, strings.NewReader(tc.payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		// The fixture omits auth middleware. Once validation passes, the handler
		// returns 401 for the missing subject without touching the database.
		if rec.Code != tc.want {
			t.Errorf("POST %s (%d bytes): got %d, want %d; response=%s", tc.path, len(tc.payload), rec.Code, tc.want, rec.Body.String())
		}
	}
}

// Multipart operations must be served through the streaming validator. Any
// middleware on their route that reads the body is the buffering one.
func TestMultipartRoutesSkipBodyBuffering(t *testing.T) {
	doc, err := (&openapi3.Loader{Context: context.Background()}).LoadFromFile(specPath)
	if err != nil {
		t.Fatalf("load %s: %v", specPath, err)
	}
	multipart := map[string]bool{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if op.RequestBody != nil && op.RequestBody.Value != nil && op.RequestBody.Value.Content.Get("multipart/form-data") != nil {
				multipart[method+" "+path] = true
			}
		}
	}
	if len(multipart) == 0 {
		t.Fatal("no multipart operations found in spec")
	}

	v, err := apimw.NewOpenAPIValidator(specPath)
	if err != nil {
		t.Fatalf("NewOpenAPIValidator: %v", err)
	}
	h := Build(Deps{Logger: slog.New(slog.DiscardHandler), OpenAPIValidator: v, MaxJSONBodyBytes: 1 << 20})
	err = chi.Walk(h.(chi.Routes), func(method, route string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		key := method + " " + route
		if !multipart[key] {
			return nil
		}
		delete(multipart, key)
		url := "http://localhost:18080" + strings.NewReplacer("{rid}", "0197a000-0000-7000-8000-000000000001", "{uid}", "0197a000-0000-7000-8000-000000000002").Replace(route)
		for i, mw := range mws {
			body := &trackedRequestBody{Reader: strings.NewReader("--b\r\n--b--\r\n")}
			req := httptest.NewRequest(method, url, body)
			req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
			mw(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(httptest.NewRecorder(), req)
			if body.read {
				t.Errorf("%s: middleware %d buffers the request body; mount it on the streaming validator", key, i)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("chi.Walk: %v", err)
	}
	for key := range multipart {
		t.Errorf("multipart operation %s is not registered in Build", key)
	}
}
