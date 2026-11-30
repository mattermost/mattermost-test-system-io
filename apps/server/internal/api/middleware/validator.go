// Package middleware holds HTTP middleware — notably the kin-openapi
// request validator that enforces the OpenAPI contract.
package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api"
)

// OpenAPIValidator validates every request against the supplied OpenAPI 3.1 spec
// and rejects violations as 400 with RFC 7807 problem+json.
type OpenAPIValidator struct {
	router   routers.Router
	streamed map[*openapi3.Operation]bool
}

// NewOpenAPIValidator loads and compiles the spec at specPath (absolute or
// relative to CWD) and returns a validator.
func NewOpenAPIValidator(specPath string) (*OpenAPIValidator, error) {
	loader := &openapi3.Loader{Context: context.Background(), IsExternalRefsAllowed: false}
	doc, err := loader.LoadFromFile(specPath)
	if err != nil {
		return nil, fmt.Errorf("load openapi: %w", err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		return nil, fmt.Errorf("invalid openapi: %w", err)
	}
	// The router binds each route to the spec's example servers (host and
	// scheme). Real traffic carries the deployment's own Host, so drop them and
	// match on path and method alone.
	doc.Servers = nil
	// Auth is enforced by internal/api/auth. kin-openapi's security phase would
	// io.ReadAll the body (even with ExcludeRequestBody) before its auth hook,
	// buffering whole uploads, so drop the requirements from this copy.
	doc.Security = nil
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			op.Security = nil
		}
	}
	r, err := gorillamux.NewRouter(doc)
	if err != nil {
		return nil, fmt.Errorf("build openapi router: %w", err)
	}
	return &OpenAPIValidator{router: r, streamed: streamedOperations(doc)}, nil
}

// streamedOperations returns the operations whose request body is multipart/*.
// Their handlers stream the upload under their own size limits, so the
// validator skips the body (kin-openapi would buffer it all) but still
// validates parameters.
func streamedOperations(doc *openapi3.T) map[*openapi3.Operation]bool {
	out := map[*openapi3.Operation]bool{}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			if op.RequestBody == nil || op.RequestBody.Value == nil {
				continue
			}
			for ct := range op.RequestBody.Value.Content {
				if strings.HasPrefix(ct, "multipart/") {
					out[op] = true
				}
			}
		}
	}
	return out
}

// Middleware returns a chi-compatible middleware that validates incoming requests.
// Non-streamed bodies are capped at maxBodyBytes (413 beyond it), because
// kin-openapi reads the whole body into memory to validate it.
// Requests not matched by any spec operation (e.g. /swagger-ui/*) pass through
// unvalidated, still capped unless multipart, so a spec that omits a JSON
// route does not leave it uncapped.
func (v *OpenAPIValidator) Middleware(maxBodyBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			route, pathParams, err := v.router.FindRoute(r)
			if err != nil {
				// Not in the spec → let the handler decide (chi may itself 404).
				if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/") {
					r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
				}
				next.ServeHTTP(w, r)
				return
			}
			streamed := v.streamed[route.Operation]
			if !streamed {
				r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
			}
			input := &openapi3filter.RequestValidationInput{
				Request:    r,
				PathParams: pathParams,
				Route:      route,
				Options:    &openapi3filter.Options{ExcludeRequestBody: streamed},
			}
			if err := openapi3filter.ValidateRequest(r.Context(), input); err != nil {
				var maxErr *http.MaxBytesError
				if errors.As(err, &maxErr) {
					api.WriteError(w, r, api.ErrTooLarge)
					return
				}
				api.WriteError(w, r, fmt.Errorf("%w: %s", api.ErrBadRequest, err.Error()))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ErrNoRoute is returned when a request path is not in the spec. Exposed so
// handlers can choose to treat it as 404 if desired.
var ErrNoRoute = errors.New("no matching openapi route")
