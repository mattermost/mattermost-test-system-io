package kpi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestComputeETagAndIfNoneMatch(t *testing.T) {
	e1 := ComputeETag([]byte(`{"ok":true}`))
	e2 := ComputeETag([]byte(`{"ok":true}`))
	e3 := ComputeETag([]byte(`{"ok":false}`))

	if e1 == "" || e1[0] != '"' || e1[len(e1)-1] != '"' {
		t.Fatalf("ETag %q is not a quoted strong ETag", e1)
	}
	if e1 != e2 {
		t.Fatalf("identical payloads produced different ETags: %q vs %q", e1, e2)
	}
	if e1 == e3 {
		t.Fatalf("different payloads produced identical ETags: %q", e1)
	}

	if !IfNoneMatchMatches(e1, e1) {
		t.Fatal("exact ETag should match")
	}
	if !IfNoneMatchMatches(`"other", `+e1, e1) {
		t.Fatal("comma-separated ETag list should match")
	}
	if !IfNoneMatchMatches(`W/`+e1, e1) {
		t.Fatal("weak-prefixed ETag should match under GET/HEAD weak comparison")
	}
	if !IfNoneMatchMatches("*", e1) {
		t.Fatal("wildcard * should match")
	}
	if !IfNoneMatchMatches(" * ", e1) {
		t.Fatal("trimmed wildcard * should match")
	}
	if IfNoneMatchMatches(`"foreign,*,tag"`, e1) {
		t.Fatal("comma and * inside quoted ETag must not match as wildcard")
	}
	if IfNoneMatchMatches(`"other", *`, e1) {
		t.Fatal("* inside entity-tag list must not match as wildcard")
	}
	if !IfNoneMatchMatches(`"other,tag", "a,b"`, `"a,b"`) {
		t.Fatal("quoted ETag containing comma should match")
	}
	if !IfNoneMatchMatches(`"other", W/"a,b"`, `"a,b"`) {
		t.Fatal("weak quoted ETag containing comma should match")
	}
	if IfNoneMatchMatches(`"different"`, e1) {
		t.Fatal("non-matching ETag should not match")
	}
}

func TestWriteJSONWithETag_304AndDegradedNoStore(t *testing.T) {
	payload := map[string]any{"count": 7}

	// First request returns 200 with ETag and max-age=60.
	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
	rec1 := httptest.NewRecorder()
	WriteJSONWithETag(rec1, req1, 60*time.Second, payload, false)
	if rec1.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec1.Code)
	}
	if cc := rec1.Header().Get("Cache-Control"); cc != "public, max-age=60, stale-while-revalidate=60" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header")
	}

	// Second request with matching If-None-Match returns 304 and empty body.
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	WriteJSONWithETag(rec2, req2, 60*time.Second, payload, false)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d, want 304", rec2.Code)
	}
	if rec2.Body.Len() != 0 {
		t.Fatalf("304 body len = %d, want 0", rec2.Body.Len())
	}

	// Degraded response emits Cache-Control: no-store and skips ETag / 304.
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
	req3.Header.Set("If-None-Match", etag)
	rec3 := httptest.NewRecorder()
	WriteJSONWithETag(rec3, req3, 60*time.Second, payload, true)
	if rec3.Code != http.StatusOK {
		t.Fatalf("degraded status = %d, want 200", rec3.Code)
	}
	if cc := rec3.Header().Get("Cache-Control"); cc != cacheControlNoStore {
		t.Fatalf("degraded Cache-Control = %q, want %s", cc, cacheControlNoStore)
	}
	if rec3.Header().Get("ETag") != "" {
		t.Fatalf("degraded response should not emit ETag, got %q", rec3.Header().Get("ETag"))
	}

	// Multiple If-None-Match header lines should match against any line.
	req4 := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
	req4.Header.Add("If-None-Match", `"stale-etag"`)
	req4.Header.Add("If-None-Match", etag)
	rec4 := httptest.NewRecorder()
	WriteJSONWithETag(rec4, req4, 60*time.Second, payload, false)
	if rec4.Code != http.StatusNotModified {
		t.Fatalf("multi-header If-None-Match status = %d, want 304", rec4.Code)
	}
	if rec4.Body.Len() != 0 {
		t.Fatalf("multi-header 304 body len = %d, want 0", rec4.Body.Len())
	}
}
