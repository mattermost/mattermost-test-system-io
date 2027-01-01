// Package middleware holds HTTP middleware — notably the kin-openapi
// request validator that enforces the OpenAPI contract.
package middleware

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api"
)

// OpenAPIValidator validates requests against the supplied OpenAPI 3.1 spec.
// The zero value enforces: failures are answered with 400.
type OpenAPIValidator struct {
	router routers.Router

	// LogOnly logs schema failures to Logger and serves the request anyway.
	// Oversized bodies still get 413.
	LogOnly bool
	// Logger receives log-only warnings. Nil falls back to slog.Default.
	Logger *slog.Logger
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
	return &OpenAPIValidator{router: r}, nil
}

// Middleware validates requests and limits their bodies to maxBodyBytes.
// Mounted routes omitted by the spec still receive the body limit.
func (v *OpenAPIValidator) Middleware(maxBodyBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return v.middleware(next, maxBodyBytes, false)
	}
}

// StreamingMiddleware validates parameters and leaves the body to the
// mounted upload handler, which enforces its own size limits.
func (v *OpenAPIValidator) StreamingMiddleware(next http.Handler) http.Handler {
	return v.middleware(next, 0, true)
}

var errMalformedQuery = errors.New("malformed query string")

func (v *OpenAPIValidator) logger() *slog.Logger {
	if v.Logger != nil {
		return v.Logger
	}
	return slog.Default()
}

func (v *OpenAPIValidator) middleware(next http.Handler, maxBodyBytes int64, streamed bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limited := !streamed && r.Body != nil && r.Body != http.NoBody
		if limited {
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		route, pathParams, err := v.router.FindRoute(r)
		if err != nil {
			// An omitted operation can still have a JSON handler. Read through
			// the limit here so oversized bodies receive 413 before decoding.
			if limited && !v.readUnmatchedBody(w, r) {
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		var verr error
		if r.URL != nil && r.URL.RawQuery != "" {
			if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
				verr = fmt.Errorf("%w: %w", errMalformedQuery, err)
			}
		}
		input := &openapi3filter.RequestValidationInput{
			Request:    r,
			PathParams: pathParams,
			Route:      route,
			Options:    &openapi3filter.Options{ExcludeRequestBody: streamed},
		}
		if verr == nil {
			verr = openapi3filter.ValidateRequest(r.Context(), input)
		}
		if err := verr; err != nil {
			var maxErr *http.MaxBytesError
			if !v.LogOnly || errors.As(err, &maxErr) {
				v.writeValidationError(w, r, err)
				return
			}
			if limited && !v.readUnmatchedBody(w, r) {
				return
			}
			location, reason := describeValidationError(err)
			v.logger().Warn("openapi validation failed (log-only)",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.String("route", route.Path),
				slog.Int64("content_length", r.ContentLength),
				slog.String("location", location),
				slog.String("reason", reason))
		}
		next.ServeHTTP(w, r)
	})
}

// describeValidationError returns where a request failed and why, without the
// rejected value: kin-openapi SchemaError.Error() embeds it.
func describeValidationError(err error) (location, reason string) {
	if errors.Is(err, errMalformedQuery) {
		return "query", "malformed query string"
	}
	location, reason = "unknown", "request validation failed"
	var reqErr *openapi3filter.RequestError
	if errors.As(err, &reqErr) {
		if reqErr.Reason != "" {
			reason = reqErr.Reason
		}
		switch {
		case reqErr.Parameter != nil:
			location = reqErr.Parameter.In + "/" + reqErr.Parameter.Name
		case reqErr.RequestBody != nil:
			location = "body"
		}
	}
	var schemaErr *openapi3.SchemaError
	if errors.As(err, &schemaErr) {
		for schemaErr.Origin != nil {
			var inner *openapi3.SchemaError
			if !errors.As(schemaErr.Origin, &inner) {
				break
			}
			schemaErr = inner
		}
		if reqErr == nil || reqErr.Parameter == nil {
			location = "body/" + strings.Join(schemaErr.JSONPointer(), "/")
		}
		reason = schemaErr.Reason
	}
	return location, reason
}

func (v *OpenAPIValidator) readUnmatchedBody(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		v.writeValidationError(w, r, err)
		return false
	}
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))
	return true
}

func (v *OpenAPIValidator) writeValidationError(w http.ResponseWriter, r *http.Request, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		v.logger().Warn("request body too large",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int64("request_bytes", r.ContentLength),
			slog.Int64("max_bytes", maxErr.Limit),
		)
		api.WriteError(w, r, api.ErrTooLarge)
		return
	}
	api.WriteError(w, r, fmt.Errorf("%w: %s", api.ErrBadRequest, err.Error()))
}

// ErrNoRoute is returned when a request path is not in the spec. Exposed so
// handlers can choose to treat it as 404 if desired.
var ErrNoRoute = errors.New("no matching openapi route")
