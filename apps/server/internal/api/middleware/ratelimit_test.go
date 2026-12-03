package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestIPRateLimiter_BurstRefillAndBoundedMap(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	curNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	lim := NewIPRateLimiter(60, 3) // 1 req/sec refill, burst 3
	lim.now = curNow

	okH := lim.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// 3 requests consume the burst cleanly.
	for i := range 3 {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
		req.RemoteAddr = "192.0.2.10:12345"
		okH.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("burst req %d status = %d, want 200", i, rec.Code)
		}
		if rec.Header().Get("X-RateLimit-Limit") != "60" {
			t.Fatalf("X-RateLimit-Limit = %q, want 60", rec.Header().Get("X-RateLimit-Limit"))
		}
	}

	// 4th immediate request is rejected with 429 JSON + headers.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
	req.RemoteAddr = "192.0.2.10:12346"
	okH.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("4th req status = %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" || rec.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Fatalf("missing rate-limit headers on 429: %+v", rec.Header())
	}

	// Advancing clock by 2s refills tokens and allows again.
	mu.Lock()
	now = now.Add(2 * time.Second)
	mu.Unlock()
	rec2 := httptest.NewRecorder()
	okH.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("after refill status = %d, want 200", rec2.Code)
	}

	// Different IP uses independent bucket and SSR path gets text/plain 429 after burst.
	for range 3 {
		r := httptest.NewRecorder()
		q := httptest.NewRequest(http.MethodGet, "/kpi", nil)
		q.RemoteAddr = "198.51.100.5:999"
		okH.ServeHTTP(r, q)
		if r.Code != http.StatusOK {
			t.Fatalf("other IP status = %d, want 200", r.Code)
		}
	}
	rDeny := httptest.NewRecorder()
	qDeny := httptest.NewRequest(http.MethodGet, "/kpi", nil)
	qDeny.RemoteAddr = "198.51.100.5:999"
	okH.ServeHTTP(rDeny, qDeny)
	if rDeny.Code != http.StatusTooManyRequests {
		t.Fatalf("other IP 4th status = %d, want 429", rDeny.Code)
	}
}

func TestIPRateLimiter_CapacityEvictionAndUnderfilledPreservation(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	curNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	// 1 req/min (ratePerSec = 1/60), burst 10, maxBuckets 3.
	// After 6 minutes (past 5m cutoff), an exhausted bucket only refills 6 < 10 tokens (underfilled),
	// whereas a bucket that used 1 token refills 9+6 >= 10 (fully refilled).
	lim := NewIPRateLimiter(1, 10)
	lim.maxBuckets = 3
	lim.now = curNow

	// Exhaust ip-depleted (10 reqs -> 0 tokens).
	for i := range 10 {
		allowed, _, _ := lim.allow("ip-depleted")
		if !allowed {
			t.Fatalf("ip-depleted req %d denied unexpectedly", i)
		}
	}
	// ip-refilled-1 and ip-refilled-2 each spend 1 token (9 tokens left).
	mu.Lock()
	now = now.Add(time.Second)
	mu.Unlock()
	if allowed, _, _ := lim.allow("ip-refilled-1"); !allowed {
		t.Fatal("ip-refilled-1 denied unexpectedly")
	}
	mu.Lock()
	now = now.Add(time.Second)
	mu.Unlock()
	if allowed, _, _ := lim.allow("ip-refilled-2"); !allowed {
		t.Fatal("ip-refilled-2 denied unexpectedly")
	}

	// Advance 6 minutes (> 5m cutoff). ip-depleted has projected 6 < 10; ip-refilled-* have >= 10.
	mu.Lock()
	now = now.Add(6 * time.Minute)
	mu.Unlock()

	if allowed, _, _ := lim.allow("ip-new"); !allowed {
		t.Fatal("ip-new should be allowed")
	}

	lim.mu.Lock()
	_, hasDepleted := lim.buckets["ip-depleted"]
	_, hasRefilled1 := lim.buckets["ip-refilled-1"]
	_, hasRefilled2 := lim.buckets["ip-refilled-2"]
	bucketCount := len(lim.buckets)
	lim.mu.Unlock()

	if !hasDepleted {
		t.Fatal("underfilled bucket ip-depleted should be preserved over refilled buckets")
	}
	if hasRefilled1 || hasRefilled2 {
		t.Fatalf("stale refilled buckets should have been evicted (r1=%v r2=%v)", hasRefilled1, hasRefilled2)
	}
	if bucketCount > 3 {
		t.Fatalf("bucketCount = %d, want <= 3", bucketCount)
	}

	// When ip-depleted returns, it still has ~6 tokens (not reset to burst=10).
	_, rem, _ := lim.allow("ip-depleted")
	if rem >= 9 {
		t.Fatalf("ip-depleted remaining = %d, expected preserved partial refill (<9, not reset to burst)", rem)
	}

	// Hard capacity cap holds even when all buckets are newly active and underfilled.
	limCap := NewIPRateLimiter(1, 2)
	limCap.maxBuckets = 4
	limCap.now = curNow
	for i := range 20 {
		ip := "10.0.0." + string(rune('a'+i))
		limCap.allow(ip)
		limCap.allow(ip)
	}
	limCap.mu.Lock()
	gotCap := len(limCap.buckets)
	gotOrder := limCap.order.Len()
	limCap.mu.Unlock()
	if gotCap > 4 || gotOrder != gotCap {
		t.Fatalf("bounded capacity failed: map=%d list=%d, want <=4 and equal", gotCap, gotOrder)
	}
}

func TestIPRateLimiter_DefaultMaxBucketsEviction(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	lim := NewIPRateLimiter(60, 3)
	lim.now = func() time.Time { return now }

	// Populate more than rateLimitMaxBuckets (10,000) distinct IPs, advancing past
	// the 5m idle cutoff after the initial batch so stale refilled buckets evict
	// and hard capacity fallback bounds the rest.
	const totalIPs = rateLimitMaxBuckets + 250
	for i := range totalIPs {
		if i == rateLimitMaxBuckets {
			now = now.Add(6 * time.Minute)
		}
		ip := fmt.Sprintf("10.%d.%d.%d", (i>>16)&255, (i>>8)&255, i&255)
		if allowed, _, _ := lim.allow(ip); !allowed {
			t.Fatalf("first request for distinct ip %d (%s) denied unexpectedly", i, ip)
		}
	}

	lim.mu.Lock()
	gotBuckets := len(lim.buckets)
	gotOrder := lim.order.Len()
	lim.mu.Unlock()

	if gotBuckets > rateLimitMaxBuckets || gotBuckets < rateLimitMaxBuckets-rateLimitMaxEvictScan {
		t.Fatalf("len(buckets) = %d, want in [%d, %d]", gotBuckets, rateLimitMaxBuckets-rateLimitMaxEvictScan, rateLimitMaxBuckets)
	}
	if gotOrder != gotBuckets {
		t.Fatalf("order.Len() = %d != len(buckets) = %d", gotOrder, gotBuckets)
	}
}
