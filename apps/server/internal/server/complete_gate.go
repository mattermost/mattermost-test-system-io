package server

import (
	"net/http"
	"strconv"
	"time"

	apiroot "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api"
)

const (
	completeSlotCount       = 4
	completeSlotWait        = 10 * time.Second
	completeBodyReadTimeout = 2 * time.Minute
)

func completeGate(slots int, wait, readTimeout time.Duration) func(http.Handler) http.Handler {
	sem := make(chan struct{}, slots)
	retryAfter := strconv.Itoa(int(wait.Seconds()) + 1)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-timer.C:
				w.Header().Set("Connection", "close")
				w.Header().Set("Retry-After", retryAfter)
				apiroot.WriteErrorCode(w, http.StatusServiceUnavailable, "SERVER_BUSY", "too many concurrent completions; retry shortly")
				return
			case <-r.Context().Done():
				return
			}
			// A stalled body would otherwise hold the slot forever. net/http
			// clears the deadline itself when the body hits EOF; a bodiless
			// request has already started its background read, so a deadline
			// set now would cancel the request context mid-handler.
			if r.Body != http.NoBody {
				_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(readTimeout))
			}
			next.ServeHTTP(w, r)
		})
	}
}
