package authapi

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	apiroot "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/entra"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
)

const (
	entraLoginCookie       = "tsio_login"
	entraLoginCookieSecure = "__Host-tsio_login"
	entraLoginTTL          = 10 * time.Minute
)

// EntraHandlers wires the Entra sign-in routes and the neutral login redirect.
type EntraHandlers struct {
	Flow              *entra.Flow
	Sessions          *session.Manager
	Pool              *pgxpool.Pool
	RedirectURL       string
	PostLoginRedirect string
	GitHubEnabled     bool
}

func (h *EntraHandlers) secure() bool {
	u, err := url.Parse(h.RedirectURL)
	return err == nil && u.Scheme == "https"
}

func (h *EntraHandlers) loginCookieName() string {
	if h.secure() {
		return entraLoginCookieSecure
	}
	return entraLoginCookie
}

func (h *EntraHandlers) loginCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     h.loginCookieName(),
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   h.secure(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	}
}

// Start serves GET /api/v1/auth/entra.
func (h *EntraHandlers) Start(w http.ResponseWriter, r *http.Request) {
	if h.Flow == nil {
		apiroot.WriteErrorCode(w, http.StatusServiceUnavailable, "ENTRA_DISABLED", "Entra sign-in is not configured")
		return
	}
	req, err := h.Flow.Start()
	if err != nil {
		apiroot.WriteError(w, r, apiroot.ErrInternal)
		return
	}
	http.SetCookie(w, h.loginCookie(strings.Join([]string{req.State, req.Nonce, req.Verifier}, "."), int(entraLoginTTL.Seconds())))
	http.Redirect(w, r, req.URL, http.StatusFound)
}

// Callback serves GET /api/v1/auth/entra/callback. It issues a session cookie
// only; no refresh token exists for Entra sessions.
func (h *EntraHandlers) Callback(w http.ResponseWriter, r *http.Request) {
	if h.Flow == nil {
		apiroot.WriteErrorCode(w, http.StatusServiceUnavailable, "ENTRA_DISABLED", "Entra sign-in is not configured")
		return
	}
	http.SetCookie(w, h.loginCookie("", -1))

	q := r.URL.Query()
	if q.Get("error") != "" {
		apiroot.WriteErrorCode(w, http.StatusForbidden, "ENTRA_ACCESS_DENIED", "sign-in was denied")
		return
	}
	code, state := q.Get("code"), q.Get("state")
	if code == "" || state == "" {
		apiroot.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "missing code or state")
		return
	}
	c, err := r.Cookie(h.loginCookieName())
	if err != nil {
		apiroot.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "invalid login state")
		return
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(state)) != 1 {
		apiroot.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "invalid login state")
		return
	}

	id, err := h.Flow.Exchange(r.Context(), code, parts[2], parts[1])
	if err != nil {
		slog.WarnContext(r.Context(), "entra sign-in rejected", slog.String("error", err.Error()))
		apiroot.WriteErrorCode(w, http.StatusBadRequest, "ENTRA_SIGNIN_FAILED", "sign-in failed")
		return
	}
	u, err := entra.Upsert(r.Context(), h.Pool, id)
	if err != nil {
		apiroot.WriteError(w, r, apiroot.ErrInternal)
		return
	}
	token, sess, err := h.Sessions.Issue(r.Context(), u.ID, r.RemoteAddr, r.UserAgent())
	if err != nil {
		apiroot.WriteError(w, r, apiroot.ErrInternal)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     session.CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   h.secure(),
		SameSite: http.SameSiteLaxMode,
		Expires:  sess.ExpiresAt,
	})

	redirect := h.PostLoginRedirect
	if redirect == "" {
		redirect = "/"
	}
	http.Redirect(w, r, redirect, http.StatusFound)
}

// Login serves GET /api/v1/auth/login: Entra if configured, else GitHub, else 404.
func (h *EntraHandlers) Login(w http.ResponseWriter, r *http.Request) {
	switch {
	case h.Flow != nil:
		http.Redirect(w, r, "/api/v1/auth/entra", http.StatusFound)
	case h.GitHubEnabled:
		http.Redirect(w, r, "/api/v1/auth/github", http.StatusFound)
	default:
		apiroot.WriteErrorCode(w, http.StatusNotFound, "NOT_FOUND", "no sign-in method is configured")
	}
}
