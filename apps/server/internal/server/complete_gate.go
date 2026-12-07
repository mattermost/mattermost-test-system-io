package server

import (
	"net/http"
	"strconv"
	"time"

	apiroot "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api"
)

const (
	completeSlotCount = 4
	completeSlotWait  = 10 * time.Second
)

func completeGate(slots int, wait time.Duration) func(http.Handler) http.Handler {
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
				w.Header().Set("Retry-After", retryAfter)
				apiroot.WriteErrorCode(w, http.StatusServiceUnavailable, "SERVER_BUSY", "too many concurrent completions; retry shortly")
				return
			case <-r.Context().Done():
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
