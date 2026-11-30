package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apimw "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/middleware"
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
		"/api/v1/reports/history": http.StatusRequestEntityTooLarge, // public: capped pre-auth
		"/api/v1/reports/begin":   http.StatusUnauthorized,          // protected: auth runs first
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
