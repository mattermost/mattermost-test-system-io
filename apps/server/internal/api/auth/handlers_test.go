package authapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
)

func TestHandlers_MeCanRefreshFlag(t *testing.T) {
	t.Run("anonymous_without_cookie", func(t *testing.T) {
		h := &Handlers{
			Sessions:  &session.Manager{},
			Refresher: &session.RefreshManager{},
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		rec := httptest.NewRecorder()
		h.Me(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var body struct {
			User       any  `json:"user"`
			CanRefresh bool `json:"can_refresh"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if body.User != nil || body.CanRefresh {
			t.Fatalf("got %+v, want user=nil can_refresh=false", body)
		}
	})

	t.Run("cookie_present_without_refresher", func(t *testing.T) {
		h := &Handlers{}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		req.AddCookie(&http.Cookie{Name: refreshCookie, Value: "tok123"})
		rec := httptest.NewRecorder()
		h.Me(rec, req)

		var body struct {
			User       any  `json:"user"`
			CanRefresh bool `json:"can_refresh"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if body.CanRefresh {
			t.Fatalf("expected can_refresh=false when Refresher/Sessions nil, got true")
		}
	})

	t.Run("cookie_present_with_refresher", func(t *testing.T) {
		h := &Handlers{
			Sessions:  &session.Manager{},
			Refresher: &session.RefreshManager{},
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		req.AddCookie(&http.Cookie{Name: refreshCookie, Value: "tok123"})
		rec := httptest.NewRecorder()
		h.Me(rec, req)

		var body struct {
			User       any  `json:"user"`
			CanRefresh bool `json:"can_refresh"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if body.User != nil || !body.CanRefresh {
			t.Fatalf("got %+v, want user=nil can_refresh=true", body)
		}
	})
}

func TestClientIPFromRequest(t *testing.T) {
	cases := []struct {
		remoteAddr string
		want       string
	}{
		{"192.0.2.10:54321", "192.0.2.10"},
		{"[::1]:8443", "::1"},
		{"203.0.113.5", "203.0.113.5"},
		{"", ""},
		{"not-an-ip:8080", ""},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
		req.RemoteAddr = tc.remoteAddr
		if got := clientIPFromRequest(req); got != tc.want {
			t.Errorf("clientIPFromRequest(%q) = %q, want %q", tc.remoteAddr, got, tc.want)
		}
	}
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

const refreshCookiePath = "/api/v1/auth/"

func TestHandlers_Refresh(t *testing.T) {
	t.Run("valid_rotation_issues_session_and_rotated_refresh_cookies", func(t *testing.T) {
		var gotTok, gotIP, gotUA string
		var gotTTL time.Duration

		h := &Handlers{
			Sessions:  &session.Manager{TTL: 12 * time.Hour},
			Refresher: &session.RefreshManager{TTL: 7 * 24 * time.Hour},
			rotateSessionFn: func(_ context.Context, tok string, sessionTTL time.Duration, ip, ua string) (session.RotateResult, error) {
				gotTok = tok
				gotTTL = sessionTTL
				gotIP = ip
				gotUA = ua
				return session.RotateResult{
					SessionToken: session.TokenPrefix + "freshsessiontoken",
					RefreshToken: "rotated-refresh-tok",
				}, nil
			},
		}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
		req.RemoteAddr = "198.51.100.42:49152"
		req.Header.Set("User-Agent", "TSIO-Test/1.0")
		req.TLS = &tls.ConnectionState{}
		req.AddCookie(&http.Cookie{Name: refreshCookie, Value: "old-refresh-tok"})

		rec := httptest.NewRecorder()
		h.Refresh(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body=%s)", rec.Code, rec.Body.String())
		}
		if gotTok != "old-refresh-tok" {
			t.Fatalf("rotate tok = %q, want old-refresh-tok", gotTok)
		}
		if gotTTL != 12*time.Hour {
			t.Fatalf("session TTL = %v, want 12h", gotTTL)
		}
		if gotIP != "198.51.100.42" {
			t.Fatalf("issued IP = %q, want stripped IP 198.51.100.42", gotIP)
		}
		if gotUA != "TSIO-Test/1.0" {
			t.Fatalf("issued UA = %q, want TSIO-Test/1.0", gotUA)
		}

		cookies := rec.Result().Cookies()
		sessCookie := findCookie(cookies, session.CookieName)
		if sessCookie == nil {
			t.Fatalf("expected %s cookie to be set", session.CookieName)
		}
		if sessCookie.Value != session.TokenPrefix+"freshsessiontoken" ||
			sessCookie.Path != "/" || !sessCookie.HttpOnly || !sessCookie.Secure ||
			sessCookie.SameSite != http.SameSiteLaxMode || sessCookie.Expires.IsZero() {
			t.Fatalf("unexpected session cookie: %+v", sessCookie)
		}

		refCookie := findCookie(cookies, refreshCookie)
		if refCookie == nil {
			t.Fatalf("expected %s cookie to be set", refreshCookie)
		}
		if refCookie.Value != "rotated-refresh-tok" ||
			refCookie.Path != refreshCookiePath || !refCookie.HttpOnly || !refCookie.Secure ||
			refCookie.SameSite != http.SameSiteLaxMode || refCookie.Expires.IsZero() {
			t.Fatalf("unexpected refresh cookie: %+v", refCookie)
		}
	})

	expiredCases := []struct {
		name              string
		cookieVal         string
		wantExpireSession bool
		handlers          func() *Handlers
	}{
		{
			name: "missing_managers",
			handlers: func() *Handlers {
				return &Handlers{}
			},
		},
		{
			name:      "missing_cookie",
			cookieVal: "",
			handlers: func() *Handlers {
				return &Handlers{
					Sessions:  &session.Manager{TTL: time.Hour},
					Refresher: &session.RefreshManager{TTL: time.Hour},
				}
			},
		},
		{
			name:              "rotate_not_found",
			cookieVal:         "missing-or-revoked",
			wantExpireSession: true,
			handlers: func() *Handlers {
				return &Handlers{
					Sessions:  &session.Manager{TTL: time.Hour},
					Refresher: &session.RefreshManager{TTL: time.Hour},
					rotateSessionFn: func(context.Context, string, time.Duration, string, string) (session.RotateResult, error) {
						return session.RotateResult{}, session.ErrNotFound
					},
				}
			},
		},
		{
			name:              "rotate_reuse_detected",
			cookieVal:         "spent-tok",
			wantExpireSession: true,
			handlers: func() *Handlers {
				return &Handlers{
					Sessions:  &session.Manager{TTL: time.Hour},
					Refresher: &session.RefreshManager{TTL: time.Hour},
					rotateSessionFn: func(context.Context, string, time.Duration, string, string) (session.RotateResult, error) {
						return session.RotateResult{}, session.ErrReuseDetected
					},
				}
			},
		},
	}

	for _, tc := range expiredCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
			if tc.cookieVal != "" {
				req.AddCookie(&http.Cookie{Name: refreshCookie, Value: tc.cookieVal})
			}
			rec := httptest.NewRecorder()
			tc.handlers().Refresh(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			cookies := rec.Result().Cookies()
			sc := findCookie(cookies, session.CookieName)
			if tc.wantExpireSession {
				if sc == nil || sc.MaxAge != -1 || sc.Path != "/" || !sc.HttpOnly || sc.SameSite != http.SameSiteLaxMode {
					t.Fatalf("expected expired %s cookie on 401, got %+v", session.CookieName, sc)
				}
			} else if sc != nil {
				t.Fatalf("did not expect session cookie on 401, got %+v", sc)
			}
			rc := findCookie(cookies, refreshCookie)
			if rc == nil || rc.MaxAge != -1 || rc.Path != refreshCookiePath || !rc.HttpOnly || rc.SameSite != http.SameSiteLaxMode {
				t.Fatalf("expected expired %s cookie on 401, got %+v", refreshCookie, rc)
			}
		})
	}

	t.Run("db_error_returns_500_without_setting_cookies", func(t *testing.T) {
		h := &Handlers{
			Sessions:  &session.Manager{TTL: time.Hour},
			Refresher: &session.RefreshManager{TTL: time.Hour},
			rotateSessionFn: func(context.Context, string, time.Duration, string, string) (session.RotateResult, error) {
				return session.RotateResult{}, errors.New("db connection reset")
			},
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
		req.AddCookie(&http.Cookie{Name: refreshCookie, Value: "valid-tok"})
		rec := httptest.NewRecorder()
		h.Refresh(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Fatalf("expected no cookies on 500, got %+v", rec.Result().Cookies())
		}
	})
}

func TestHandlers_Logout(t *testing.T) {
	t.Run("clears_both_cookies_with_matching_security_attributes_even_when_pools_nil", func(t *testing.T) {
		h := &Handlers{
			Sessions:  &session.Manager{},
			Refresher: &session.RefreshManager{},
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		req.TLS = &tls.ConnectionState{}
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: "sess-tok"})
		req.AddCookie(&http.Cookie{Name: refreshCookie, Value: "ref-tok"})

		rec := httptest.NewRecorder()
		h.Logout(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
		cookies := rec.Result().Cookies()
		sc := findCookie(cookies, session.CookieName)
		if sc == nil || sc.MaxAge != -1 || sc.Path != "/" || !sc.HttpOnly || !sc.Secure || sc.SameSite != http.SameSiteLaxMode {
			t.Fatalf("unexpected expired session cookie: %+v", sc)
		}
		rc := findCookie(cookies, refreshCookie)
		if rc == nil || rc.MaxAge != -1 || rc.Path != refreshCookiePath || !rc.HttpOnly || !rc.Secure || rc.SameSite != http.SameSiteLaxMode {
			t.Fatalf("unexpected expired refresh cookie: %+v", rc)
		}
	})

	t.Run("fails_closed_with_500_retaining_failed_cookie_and_clearing_revoked_cookie", func(t *testing.T) {
		h := &Handlers{
			revokeSessionFn: func(context.Context, string) error {
				return errors.New("db unavailable")
			},
			revokeRefreshFn: func(context.Context, string) error {
				return nil
			},
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		req.TLS = &tls.ConnectionState{}
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: "sess-tok"})
		req.AddCookie(&http.Cookie{Name: refreshCookie, Value: "ref-tok"})

		rec := httptest.NewRecorder()
		h.Logout(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		cookies := rec.Result().Cookies()
		if sc := findCookie(cookies, session.CookieName); sc != nil {
			t.Fatalf("expected failed session cookie to stay retained for retry on 500, got %+v", sc)
		}
		if rc := findCookie(cookies, refreshCookie); rc == nil || rc.MaxAge != -1 {
			t.Fatalf("expected revoked refresh cookie to expire on 500, got %+v", rc)
		}
	})

	t.Run("retains_both_cookies_on_500_when_both_revocations_fail", func(t *testing.T) {
		h := &Handlers{
			revokeSessionFn: func(context.Context, string) error {
				return errors.New("db unavailable")
			},
			revokeRefreshFn: func(context.Context, string) error {
				return errors.New("db unavailable")
			},
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: "sess-tok"})
		req.AddCookie(&http.Cookie{Name: refreshCookie, Value: "ref-tok"})

		rec := httptest.NewRecorder()
		h.Logout(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		if cookies := rec.Result().Cookies(); len(cookies) != 0 {
			t.Fatalf("expected no cookies expired when both revocations fail, got %+v", cookies)
		}
	})
}
