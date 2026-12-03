package reports

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

// newRouter mounts the report handlers on a chi router for tests. Pool is nil —
// every test in this file exercises a code path that short-circuits before any
// DB access.
func newRouter() chi.Router {
	h := &Handlers{
		Pool:             nil,
		Store:            nil,
		Publisher:        nil,
		MaxUploadBytes:   1 << 20,
		MaxArtifactBytes: 1 << 20,
		PresignTTL:       5 * time.Minute,
	}
	r := chi.NewRouter()
	r.Get("/api/v1/reports/{id}", h.Detail)
	r.Delete("/api/v1/reports/{id}", h.Delete)
	r.Get("/api/v1/reports/{id}/suites", h.Suites)
	r.Get("/api/v1/reports/{id}/cases", h.Cases)
	r.Get("/api/v1/reports/{id}/json", h.JSONFile)
	return r
}

func TestBadUUID_returns400(t *testing.T) {
	r := newRouter()
	paths := []struct {
		method string
		url    string
	}{
		{http.MethodGet, "/api/v1/reports/not-a-uuid"},
		{http.MethodDelete, "/api/v1/reports/not-a-uuid"},
		{http.MethodGet, "/api/v1/reports/not-a-uuid/suites"},
		{http.MethodGet, "/api/v1/reports/not-a-uuid/cases"},
		{http.MethodGet, "/api/v1/reports/not-a-uuid/json"},
	}
	for _, p := range paths {
		req := httptest.NewRequest(p.method, p.url, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s %s: status = %d, want 400 (body=%s)", p.method, p.url, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json" {
			t.Errorf("%s %s: content-type = %q, want application/json", p.method, p.url, got)
		}
	}
}

func TestParseLimit(t *testing.T) {
	cases := []struct {
		in        string
		dflt, max int
		want      int
	}{
		{"", 50, 200, 50},     // empty → default
		{"0", 50, 200, 50},    // non-positive → default
		{"-5", 50, 200, 50},   // negative → default
		{"abc", 50, 200, 50},  // non-numeric → default
		{"25", 50, 200, 25},   // in-range
		{"500", 50, 200, 200}, // over max → capped
		{"200", 50, 200, 200}, // exact max → max
	}
	for _, c := range cases {
		if got := parseLimit(c.in, c.dflt, c.max); got != c.want {
			t.Errorf("parseLimit(%q, %d, %d) = %d, want %d", c.in, c.dflt, c.max, got, c.want)
		}
	}
}

func TestPublicReportHandlersRejectInvalidUTF8AndNullBytesWithoutDB(t *testing.T) {
	h := &Handlers{Pool: nil}
	r := chi.NewRouter()
	r.Get("/api/v1/reports", h.List)
	r.Get("/api/v1/reports/branch-filters", h.BranchFilters)
	r.Get("/api/v1/reports/consolidated", h.Consolidated)
	r.Get("/api/v1/reports/{id}/cases", h.Cases)
	r.Get("/api/v1/reports/{id}/search", h.Search)

	for _, u := range []string{
		"/api/v1/reports/branch-filters?repository=bad%00repo",
		"/api/v1/reports/branch-filters?repository=bad%FFrepo",
		"/api/v1/reports/branch-filters?repository=" + strings.Repeat("a", maxReportFilterLen+1),
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200 (body=%s)", u, rec.Code, rec.Body.String())
		}
		var payload struct {
			Options []BranchFilterOption `json:"options"`
			Notices []string             `json:"notices"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("GET %s decode: %v", u, err)
		}
		if len(payload.Options) != 0 || len(payload.Notices) == 0 {
			t.Fatalf("GET %s payload = %+v, want empty options and non-empty notices", u, payload)
		}
	}

	const validID = "019a1234-5678-7abc-8def-0123456789ab"
	for _, u := range []string{
		"/api/v1/reports?repository=bad%00repo",
		"/api/v1/reports?commit=bad%FFsha",
		"/api/v1/reports?name=bad%00name",
		"/api/v1/reports/consolidated?repository=bad%00repo&branch=main&commit=abc&name=run",
		"/api/v1/reports/consolidated?repository=mm&branch=bad%FFbranch&commit=abc&name=run",
		"/api/v1/reports/consolidated?repository=mm&branch=main&commit=abc&name=run&gid=not-uuid",
		"/api/v1/reports/" + validID + "/cases?status=bad%00status",
		"/api/v1/reports/" + validID + "/cases?status=bad%FFstatus",
		"/api/v1/reports/" + validID + "/search?q=bad%00query",
		"/api/v1/reports/" + validID + "/search?q=bad%FFquery",
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200 (body=%s)", u, rec.Code, rec.Body.String())
		}
	}
}

func TestSpliceGroupedNotices_ValidJSONAndNoCacheMutation(t *testing.T) {
	cached, err := json.Marshal(groupedResponse{
		Total:   2,
		Limit:   50,
		Offset:  0,
		Groups:  []repoGroup{{Repository: "mattermost/mattermost", RepositoryName: "mattermost", Runs: []runEntry{}}},
		Notices: []string{},
	})
	if err != nil {
		t.Fatalf("marshal groupedResponse: %v", err)
	}
	orig := string(cached)

	// Empty notices returns cached slice untouched.
	if same := spliceGroupedNotices(cached, nil); string(same) != orig {
		t.Fatalf("empty notices mutated body: %s", same)
	}

	// Non-empty notices splices into a fresh slice and preserves valid JSON without mutating cached bytes.
	notices := []string{`invalid event "bogus"; cleared`, "limit clamped to 100"}
	spliced := spliceGroupedNotices(cached, notices)
	if string(cached) != orig {
		t.Fatalf("spliceGroupedNotices mutated cached slice: got %s, want %s", cached, orig)
	}
	var decoded groupedResponse
	if err := json.Unmarshal(spliced, &decoded); err != nil {
		t.Fatalf("spliced output is invalid JSON: %v (body=%s)", err, spliced)
	}
	if decoded.Total != 2 || decoded.Limit != 50 || len(decoded.Groups) != 1 ||
		len(decoded.Notices) != 2 || decoded.Notices[0] != notices[0] || decoded.Notices[1] != notices[1] {
		t.Fatalf("decoded spliced = %+v, want notices=%v", decoded, notices)
	}
}
