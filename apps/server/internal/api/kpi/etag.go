package kpi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// DefaultHTTPCacheTTL is the default Cache-Control max-age used when Store.CacheTTL is unset.
const DefaultHTTPCacheTTL = 60 * time.Second

const cacheControlNoStore = "no-store"

// ComputeETag computes a strong quoted SHA-256 ETag for payload.
func ComputeETag(payload []byte) string {
	sum := sha256.Sum256(payload)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// IfNoneMatchMatches checks whether an HTTP If-None-Match header matches etag
// (supporting "*", comma-separated tags, and RFC 9110 weak comparison for GET/HEAD).
func IfNoneMatchMatches(headerVal, etag string) bool {
	if headerVal == "" || etag == "" {
		return false
	}
	normTarget := normalizeETagTag(etag)
	if normTarget == "" {
		return false
	}
	for part := range strings.SplitSeq(headerVal, ",") {
		tag := strings.TrimSpace(part)
		if tag == "*" {
			return true
		}
		if normalizeETagTag(tag) == normTarget {
			return true
		}
	}
	return false
}

func normalizeETagTag(tag string) string {
	tag = strings.TrimSpace(tag)
	tag = strings.TrimPrefix(tag, "W/")
	tag = strings.TrimPrefix(tag, "w/")
	return strings.TrimSpace(tag)
}

// CacheControlHeader returns the Cache-Control header value for KPI JSON responses.
func CacheControlHeader(ttl time.Duration, degraded bool) string {
	if degraded || ttl <= 0 {
		return cacheControlNoStore
	}
	secs := max(int(ttl.Seconds()), 1)
	return fmt.Sprintf("public, max-age=%d, stale-while-revalidate=60", secs)
}

// WriteJSONWithETag serializes v as JSON, attaches Cache-Control and (when !degraded && ttl > 0)
// a strong ETag, replying 304 Not Modified when If-None-Match matches.
func WriteJSONWithETag(w http.ResponseWriter, r *http.Request, ttl time.Duration, v any, degraded bool) {
	payload, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "failed to encode json", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", CacheControlHeader(ttl, degraded))

	if !degraded && ttl > 0 {
		etag := ComputeETag(payload)
		w.Header().Set("ETag", etag)
		if r != nil && IfNoneMatchMatches(strings.Join(r.Header.Values("If-None-Match"), ", "), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
	_, _ = w.Write([]byte("\n"))
}
