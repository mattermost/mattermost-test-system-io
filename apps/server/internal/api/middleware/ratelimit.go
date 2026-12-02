package middleware

import (
	"container/list"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	rateLimitMaxBuckets   = 10_000
	rateLimitMaxEvictScan = 64
)

type ipBucket struct {
	ip       string
	tokens   float64
	lastSeen time.Time
	elem     *list.Element
}

// IPRateLimiter is a bounded in-memory per-IP token bucket middleware.
type IPRateLimiter struct {
	ratePerSec  float64
	burst       float64
	limitPerMin int
	maxBuckets  int
	now         func() time.Time

	mu      sync.Mutex
	buckets map[string]*ipBucket
	order   *list.List
}

// NewIPRateLimiter creates a per-IP token bucket limiter allowing limitPerMin requests/min
// with burst capacity. A non-positive limitPerMin disables throttling.
func NewIPRateLimiter(limitPerMin, burst int) *IPRateLimiter {
	if burst <= 0 && limitPerMin > 0 {
		burst = max(limitPerMin/6, 10)
	}
	return &IPRateLimiter{
		ratePerSec:  float64(limitPerMin) / 60.0,
		burst:       float64(burst),
		limitPerMin: limitPerMin,
		maxBuckets:  rateLimitMaxBuckets,
		now:         time.Now,
		buckets:     make(map[string]*ipBucket),
		order:       list.New(),
	}
}

func (l *IPRateLimiter) capacity() int {
	if l.maxBuckets > 0 {
		return l.maxBuckets
	}
	return rateLimitMaxBuckets
}

// Middleware enforces the token bucket per client IP, returning 429 on overflow.
func (l *IPRateLimiter) Middleware(next http.Handler) http.Handler {
	if l == nil || l.limitPerMin <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIPKey(r.RemoteAddr)
		allowed, remaining, retryAfter := l.allow(ip)
		w.Header().Set("X-RateLimit-Limit", strconv.Itoa(l.limitPerMin))
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
		if !allowed {
			sec := max(int(math.Ceil(retryAfter.Seconds())), 1)
			w.Header().Set("Retry-After", strconv.Itoa(sec))
			if strings.HasPrefix(r.URL.Path, "/api/") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"RATE_LIMITED","message":"rate limit exceeded; retry after ` + strconv.Itoa(sec) + `s"}` + "\n"))
				return
			}
			http.Error(w, "rate limit exceeded; please retry shortly", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (l *IPRateLimiter) allow(ip string) (allowed bool, remaining int, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.order == nil {
		l.order = list.New()
	}
	if l.buckets == nil {
		l.buckets = make(map[string]*ipBucket)
	}
	now := l.now()

	b, ok := l.buckets[ip]
	if !ok {
		if len(l.buckets) >= l.capacity() {
			l.evictStaleLocked(now)
		}
		b = &ipBucket{ip: ip, tokens: l.burst, lastSeen: now}
		b.elem = l.order.PushBack(b)
		l.buckets[ip] = b
	} else {
		elapsed := now.Sub(b.lastSeen).Seconds()
		if elapsed > 0 {
			b.tokens = min(l.burst, b.tokens+elapsed*l.ratePerSec)
		}
		b.lastSeen = now
		if b.elem != nil {
			l.order.MoveToBack(b.elem)
		} else {
			b.elem = l.order.PushBack(b)
		}
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, int(b.tokens), 0
	}
	need := (1.0 - b.tokens) / l.ratePerSec
	return false, 0, time.Duration(need * float64(time.Second))
}

func (l *IPRateLimiter) evictStaleLocked(now time.Time) {
	cutoff := now.Add(-5 * time.Minute)
	capN := l.capacity()

	scanned := 0
	for elem := l.order.Front(); elem != nil && scanned < rateLimitMaxEvictScan; {
		next := elem.Next()
		scanned++
		b := elem.Value.(*ipBucket)
		stale := b.lastSeen.Before(cutoff)
		if !stale && len(l.buckets) < capN {
			break
		}
		elapsed := max(now.Sub(b.lastSeen).Seconds(), 0)
		projected := b.tokens + elapsed*l.ratePerSec
		// Preserve underfilled quotas so throttled IPs cannot reset to full burst
		// by waiting out a partial eviction window.
		if projected >= l.burst {
			l.order.Remove(elem)
			delete(l.buckets, b.ip)
		}
		elem = next
	}

	// Hard capacity fallback if the bounded LRU window consisted exclusively of
	// underfilled buckets.
	if len(l.buckets) >= capN {
		if front := l.order.Front(); front != nil {
			b := front.Value.(*ipBucket)
			l.order.Remove(front)
			delete(l.buckets, b.ip)
		}
	}
}

func clientIPKey(remoteAddr string) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err == nil && host != "" {
		return host
	}
	if trimmed := strings.TrimSpace(remoteAddr); trimmed != "" {
		return trimmed
	}
	return "unknown"
}
