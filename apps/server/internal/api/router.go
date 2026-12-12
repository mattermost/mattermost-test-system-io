package api

import (
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/telemetry"
)

// Deps bundles the dependencies every handler package may need.
type Deps struct {
	Logger             *slog.Logger
	CORSAllowedOrigins []string
}

// NewRouter builds the base chi router with shared middleware. Feature-specific
// handlers are mounted by the caller (cmd/tsio/main.go) before http.ListenAndServe.
func NewRouter(deps Deps) *chi.Mux {
	r := chi.NewRouter()

	r.Use(chimw.Recoverer)
	r.Use(chimw.RequestID)
	r.Use(trustedRealIPMiddleware)
	r.Use(securityHeadersMiddleware)
	r.Use(telemetry.Middleware(deps.Logger))

	if len(deps.CORSAllowedOrigins) > 0 {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   deps.CORSAllowedOrigins,
			AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
			AllowedHeaders:   []string{"Accept", "Content-Type", "Authorization", "X-API-Key", "X-Admin-Key", "X-Report-Idempotency-Key"},
			AllowCredentials: true,
			MaxAge:           300,
		}))
	}

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		// Simple liveness; readiness uses /ready via the health package.
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	return r
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

// trustedRealIPMiddleware resolves X-Forwarded-For / X-Real-IP only when the
// immediate peer connection comes from a private, loopback, or link-local proxy,
// ignoring untrusted client-supplied headers such as True-Client-IP.
func trustedRealIPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if peerIP := parseRemoteIP(r.RemoteAddr); peerIP != nil && isTrustedProxyIP(peerIP) {
			if fwd := firstForwardedIP(r.Header.Get("X-Forwarded-For"), r.Header.Get("X-Real-IP")); fwd != "" {
				r.RemoteAddr = fwd
			}
		}
		next.ServeHTTP(w, r)
	})
}

func parseRemoteIP(addr string) net.IP {
	s := strings.TrimSpace(addr)
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	return net.ParseIP(s)
}

func isTrustedProxyIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func firstForwardedIP(xff, xri string) string {
	parts := strings.Split(xff, ",")
	var fallback string
	for i := len(parts) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(parts[i]))
		if ip == nil {
			continue
		}
		if fallback == "" {
			fallback = ip.String()
		}
		if !isTrustedProxyIP(ip) {
			return ip.String()
		}
	}
	if fallback != "" {
		return fallback
	}
	if ip := net.ParseIP(strings.TrimSpace(xri)); ip != nil {
		return ip.String()
	}
	return ""
}
