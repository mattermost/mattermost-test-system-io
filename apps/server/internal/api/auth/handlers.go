// Package authapi mounts the /api/v1/auth/* endpoints and the RequireAuth
// middleware dispatcher that accepts api-key, OIDC bearer, or session cookie.
package authapi

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	apiroot "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/oauth"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
)

const (
	oauthStateCookie = "tsio_oauth_state"
	refreshCookie    = "tsio_refresh"
)

// Handlers wires the /auth/* endpoints.
type Handlers struct {
	Flow              *oauth.Flow
	Sessions          *session.Manager
	Refresher         *session.RefreshManager
	Pool              *pgxpool.Pool
	PostLoginRedirect string // where to send the browser after successful sign-in

	// AdminKey gates POST /auth/oidc-policies. When empty the endpoint is
	// effectively disabled (always returns 401).
	AdminKey string

	// Optional unit-test hooks; nil in production.
	rotateSessionFn func(ctx context.Context, tok string, sessionTTL time.Duration, ip, userAgent string) (session.RotateResult, error)
	revokeSessionFn func(ctx context.Context, tok string) error
	revokeRefreshFn func(ctx context.Context, tok string) error
}

// StartRedirect serves GET /api/v1/auth/github. Redirects the browser to the
// GitHub authorization URL. The React client hits this via window.location.
func (h *Handlers) StartRedirect(w http.ResponseWriter, r *http.Request) {
	if h.Flow == nil {
		apiroot.WriteErrorCode(w, http.StatusServiceUnavailable, "OAUTH_DISABLED", "GitHub OAuth is not configured")
		return
	}
	authorizeURL, state, err := h.Flow.Start()
	if err != nil {
		apiroot.WriteError(w, r, apiroot.ErrInternal)
		return
	}
	h.setStateCookie(w, r, state)
	http.Redirect(w, r, authorizeURL, http.StatusFound)
}

// Start serves POST /api/v1/auth/github/start. Returns the authorize URL in JSON
// so programmatic clients can drive the flow themselves.
func (h *Handlers) Start(w http.ResponseWriter, r *http.Request) {
	if h.Flow == nil {
		apiroot.WriteErrorCode(w, http.StatusServiceUnavailable, "OAUTH_DISABLED", "GitHub OAuth is not configured")
		return
	}
	authorizeURL, state, err := h.Flow.Start()
	if err != nil {
		apiroot.WriteError(w, r, apiroot.ErrInternal)
		return
	}
	h.setStateCookie(w, r, state)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"authorize_url": authorizeURL,
		"state":         state,
	})
}

// Callback handles the GitHub redirect back to us.
func (h *Handlers) Callback(w http.ResponseWriter, r *http.Request) {
	if h.Flow == nil {
		apiroot.WriteErrorCode(w, http.StatusServiceUnavailable, "OAUTH_DISABLED", "GitHub OAuth is not configured")
		return
	}
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" {
		apiroot.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "missing code or state")
		return
	}
	cookie, err := r.Cookie(oauthStateCookie)
	if err != nil || cookie.Value != state {
		apiroot.WriteErrorCode(w, http.StatusBadRequest, "BAD_REQUEST", "invalid oauth state")
		return
	}

	_, gu, err := h.Flow.Exchange(r.Context(), code)
	if err != nil {
		apiroot.WriteErrorCode(w, http.StatusBadRequest, "OAUTH_EXCHANGE_FAILED", "oauth exchange failed")
		return
	}
	u, err := oauth.Upsert(r.Context(), h.Pool, *gu)
	if err != nil {
		apiroot.WriteError(w, r, apiroot.ErrInternal)
		return
	}

	cookieVal, sess, err := h.Sessions.Issue(r.Context(), u.ID, clientIPFromRequest(r), r.UserAgent())
	if err != nil {
		apiroot.WriteError(w, r, apiroot.ErrInternal)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     session.CookieName,
		Value:    cookieVal,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(h.Sessions.TTL),
	})

	if h.Refresher != nil {
		if refreshTok, err := h.Refresher.Issue(r.Context(), sess.ID); err == nil {
			http.SetCookie(w, &http.Cookie{
				Name:     refreshCookie,
				Value:    refreshTok,
				Path:     "/api/v1/auth/",
				HttpOnly: true,
				Secure:   r.TLS != nil,
				SameSite: http.SameSiteLaxMode,
				Expires:  time.Now().Add(h.Refresher.TTL),
			})
		} else {
			slog.Warn("auth: failed to issue refresh token on callback", "session_id", sess.ID, "err", err)
		}
	}

	// Expire the oauth state cookie.
	http.SetCookie(w, &http.Cookie{
		Name:   oauthStateCookie,
		Value:  "",
		Path:   "/api/v1/auth/",
		MaxAge: -1,
	})

	redirect := h.PostLoginRedirect
	if redirect == "" {
		redirect = "/"
	}
	http.Redirect(w, r, redirect, http.StatusFound)
}

// Me serves GET /api/v1/auth/me. Returns {user: null, can_refresh: false} for
// anonymous callers and {user: {...}, can_refresh: false} for signed-in sessions.
// can_refresh is true only when no active session exists and a refresh cookie is present.
// Never returns 401 — the React client treats 401 as a hard error and this endpoint is polled unconditionally.
func (h *Handlers) Me(w http.ResponseWriter, r *http.Request) {
	user := h.currentUser(r)
	canRefresh := user == nil && h.hasRefreshCookie(r)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"user":        user,
		"can_refresh": canRefresh,
	})
}

func (h *Handlers) hasRefreshCookie(r *http.Request) bool {
	if h.Refresher == nil || h.Sessions == nil {
		return false
	}
	c, err := r.Cookie(refreshCookie)
	return err == nil && c.Value != ""
}

// Refresh serves POST /api/v1/auth/refresh. Atomically rotates the refresh
// token and updates the underlying session token in place.
func (h *Handlers) Refresh(w http.ResponseWriter, r *http.Request) {
	if h.Refresher == nil || h.Sessions == nil {
		expireRefreshCookie(w, r)
		apiroot.WriteError(w, r, apiroot.ErrSessionExpired)
		return
	}
	c, err := r.Cookie(refreshCookie)
	if err != nil || c.Value == "" {
		expireRefreshCookie(w, r)
		apiroot.WriteError(w, r, apiroot.ErrSessionExpired)
		return
	}
	res, err := h.rotateSession(r.Context(), c.Value, h.Sessions.TTL, clientIPFromRequest(r), r.UserAgent())
	if err != nil {
		if errors.Is(err, session.ErrNotFound) || errors.Is(err, session.ErrReuseDetected) {
			expireSessionCookie(w, r)
			expireRefreshCookie(w, r)
			apiroot.WriteError(w, r, apiroot.ErrSessionExpired)
			return
		}
		apiroot.WriteError(w, r, apiroot.ErrInternal)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     session.CookieName,
		Value:    res.SessionToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(h.Sessions.TTL),
	})
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookie,
		Value:    res.RefreshToken,
		Path:     "/api/v1/auth/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(h.Refresher.TTL),
	})
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) rotateSession(
	ctx context.Context,
	tok string,
	sessionTTL time.Duration,
	ip, userAgent string,
) (session.RotateResult, error) {
	if h.rotateSessionFn != nil {
		return h.rotateSessionFn(ctx, tok, sessionTTL, ip, userAgent)
	}
	if h.Refresher == nil || h.Refresher.Pool == nil {
		return session.RotateResult{}, errors.New("refresh manager pool is nil")
	}
	return h.Refresher.Rotate(ctx, tok, sessionTTL, ip, userAgent)
}

func expireSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     session.CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
	})
}

func expireRefreshCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookie,
		Value:    "",
		Path:     "/api/v1/auth/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
	})
}

// clientIPFromRequest extracts a valid IP string (stripping any :port from
// direct TCP RemoteAddr values) so Postgres inet columns never receive host:port.
func clientIPFromRequest(r *http.Request) string {
	s := strings.TrimSpace(r.RemoteAddr)
	if s == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	return ""
}

// Logout clears cookies for successfully revoked credentials and revokes both session and refresh chains.
func (h *Handlers) Logout(w http.ResponseWriter, r *http.Request) {
	var sessErr, refErr error
	if c, err := r.Cookie(session.CookieName); err == nil && c.Value != "" {
		switch {
		case h.revokeSessionFn != nil:
			sessErr = h.revokeSessionFn(r.Context(), c.Value)
		case h.Sessions != nil && h.Sessions.Pool != nil:
			sessErr = h.Sessions.RevokeByToken(r.Context(), c.Value)
		}
	}
	if rc, err := r.Cookie(refreshCookie); err == nil && rc.Value != "" {
		switch {
		case h.revokeRefreshFn != nil:
			refErr = h.revokeRefreshFn(r.Context(), rc.Value)
		case h.Refresher != nil && h.Refresher.Pool != nil:
			refErr = h.Refresher.RevokeSessionByToken(r.Context(), rc.Value)
		}
	}
	if sessErr == nil {
		expireSessionCookie(w, r)
	}
	if refErr == nil {
		expireRefreshCookie(w, r)
	}
	if revokeErr := errors.Join(sessErr, refErr); revokeErr != nil {
		slog.Default().Warn("logout revocation failed", slog.String("error", revokeErr.Error()))
		apiroot.WriteErrorCode(w, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to revoke session")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// currentUser resolves the /auth/me response body. Returns nil when the caller
// is anonymous or the session is invalid.
func (h *Handlers) currentUser(r *http.Request) map[string]any {
	if h.Sessions == nil {
		return nil
	}
	c, err := r.Cookie(session.CookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	sess, err := h.Sessions.Verify(r.Context(), c.Value)
	if err != nil {
		return nil
	}
	const q = `
		SELECT id, github_login, display_name, avatar_url, role
		FROM users WHERE id = $1 LIMIT 1
	`
	var (
		id          string
		login       string
		displayName *string
		avatarURL   *string
		role        string
	)
	if err := h.Pool.QueryRow(r.Context(), q, sess.UserID).
		Scan(&id, &login, &displayName, &avatarURL, &role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return nil
	}
	out := map[string]any{
		"id":       id,
		"username": login,
		"role":     role,
	}
	if displayName != nil {
		out["display_name"] = *displayName
	}
	if avatarURL != nil {
		out["avatar_url"] = *avatarURL
	}
	return out
}

func (h *Handlers) setStateCookie(w http.ResponseWriter, r *http.Request, state string) {
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookie,
		Value:    state,
		Path:     "/api/v1/auth/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(10 * time.Minute),
	})
}
