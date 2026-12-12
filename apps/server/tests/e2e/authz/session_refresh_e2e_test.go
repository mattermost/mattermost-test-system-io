//go:build e2e
// +build e2e

package authze2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

const refreshCookieName = "tsio_refresh"

func seedUserAndSession(t *testing.T, env *testenv.Env, role string) (uuid.UUID, session.Session, string, string) {
	t.Helper()
	ctx := context.Background()
	var uid uuid.UUID
	err := env.Pool.QueryRow(ctx, `
		INSERT INTO users (github_id, github_login, role) VALUES ($1, $2, $3) RETURNING id`,
		time.Now().UnixNano(), "user-"+role+"-"+uuid.NewString()[:8], role).Scan(&uid)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	sessMgr := &session.Manager{Pool: env.Pool, TTL: time.Hour}
	sessTok, sess, err := sessMgr.Issue(ctx, uid, "192.0.2.10:44321", "e2e-agent")
	if err != nil {
		t.Fatalf("issue session: %v", err)
	}
	refMgr := &session.RefreshManager{Pool: env.Pool, TTL: 24 * time.Hour}
	refTok, err := refMgr.Issue(ctx, sess.ID)
	if err != nil {
		t.Fatalf("issue refresh: %v", err)
	}
	return uid, sess, sessTok, refTok
}

func doCookieReqE(env *testenv.Env, method, path string, cookies ...*http.Cookie) (int, []*http.Cookie, []byte, error) {
	req, err := http.NewRequest(method, env.ServerURL+path, nil)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("new request %s %s: %w", method, path, err)
	}
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("do %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("read %s %s: %w", method, path, err)
	}
	return resp.StatusCode, resp.Cookies(), body, nil
}

func doCookieReq(t *testing.T, env *testenv.Env, method, path string, cookies ...*http.Cookie) (int, []*http.Cookie, []byte) {
	t.Helper()
	code, respCookies, body, err := doCookieReqE(env, method, path, cookies...)
	if err != nil {
		t.Fatal(err)
	}
	return code, respCookies, body
}

func findRespCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

type authMeBody struct {
	User       map[string]any `json:"user"`
	CanRefresh bool           `json:"can_refresh"`
}

func decodeAuthMe(t *testing.T, body []byte) authMeBody {
	t.Helper()
	var out authMeBody
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode /auth/me (%s): %v", body, err)
	}
	return out
}

func TestSessionIssue_RealPostgresIPModes(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := context.Background()

	var uid uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO users (github_id, github_login, role) VALUES ($1, $2, 'editor') RETURNING id`,
		time.Now().UnixNano(), "ip-modes-"+uuid.NewString()[:8]).Scan(&uid); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	mgr := &session.Manager{Pool: env.Pool, TTL: time.Hour}
	for _, ip := range []string{"", "192.0.2.10", "::1", "192.0.2.10:54321", "[::1]:8443"} {
		tok, issued, err := mgr.Issue(ctx, uid, ip, "ua-"+ip)
		if err != nil {
			t.Fatalf("Issue(ip=%q) failed: %v", ip, err)
		}
		got, err := mgr.Verify(ctx, tok)
		if err != nil {
			t.Fatalf("Verify(ip=%q) failed: %v", ip, err)
		}
		if got.ID != issued.ID || got.UserID != uid {
			t.Fatalf("Verify(ip=%q) mismatch: got %+v, issued %+v", ip, got, issued)
		}
	}
}

func TestAuthRefreshLifecycle_RealPostgres(t *testing.T) {
	env := testenv.Start(t, testenv.WithAuthzMode(authapi.AuthzEnforce), testenv.WithReaperDisabled())
	_, _, sTok1, rTok1 := seedUserAndSession(t, env, "editor")

	// With only refresh cookie, /auth/me advertises can_refresh=true and user=nil.
	code, _, body := doCookieReq(t, env, http.MethodGet, "/api/v1/auth/me",
		&http.Cookie{Name: refreshCookieName, Value: rTok1})
	expect(t, "me pre-refresh", code, body, http.StatusOK)
	me := decodeAuthMe(t, body)
	if me.User != nil || !me.CanRefresh {
		t.Fatalf("pre-refresh /auth/me = %+v, want user=nil can_refresh=true", me)
	}

	// POST /auth/refresh rotates refresh token and session token in place.
	code, cookies, body := doCookieReq(t, env, http.MethodPost, "/api/v1/auth/refresh",
		&http.Cookie{Name: refreshCookieName, Value: rTok1})
	expect(t, "refresh", code, body, http.StatusNoContent)
	sessCookie2 := findRespCookie(cookies, session.CookieName)
	refCookie2 := findRespCookie(cookies, refreshCookieName)
	if sessCookie2 == nil || sessCookie2.Value == "" || sessCookie2.Value == sTok1 {
		t.Fatalf("expected rotated session cookie, got %+v", sessCookie2)
	}
	if refCookie2 == nil || refCookie2.Value == "" || refCookie2.Value == rTok1 {
		t.Fatalf("expected rotated refresh cookie, got %+v", refCookie2)
	}

	// New session cookie authenticates user.
	code, _, body = doCookieReq(t, env, http.MethodGet, "/api/v1/auth/me",
		&http.Cookie{Name: session.CookieName, Value: sessCookie2.Value})
	expect(t, "me post-refresh", code, body, http.StatusOK)
	me = decodeAuthMe(t, body)
	if me.User == nil || me.CanRefresh || me.User["role"] != "editor" {
		t.Fatalf("post-refresh /auth/me = %+v, want editor user and can_refresh=false", me)
	}

	// Stale pre-rotation session cookie is invalidated immediately by in-place rotation.
	code, _, body = doCookieReq(t, env, http.MethodGet, "/api/v1/auth/me",
		&http.Cookie{Name: session.CookieName, Value: sTok1})
	expect(t, "me stale session", code, body, http.StatusOK)
	me = decodeAuthMe(t, body)
	if me.User != nil || me.CanRefresh {
		t.Fatalf("stale session /auth/me = %+v, want user=nil can_refresh=false", me)
	}
}

func TestAuthLogoutBlocksRefreshAndSession_RealPostgres(t *testing.T) {
	env := testenv.Start(t, testenv.WithAuthzMode(authapi.AuthzEnforce), testenv.WithReaperDisabled())

	t.Run("logout_with_session_cookie_only", func(t *testing.T) {
		_, _, _, rTok1 := seedUserAndSession(t, env, "viewer")
		code, cookies, body := doCookieReq(t, env, http.MethodPost, "/api/v1/auth/refresh",
			&http.Cookie{Name: refreshCookieName, Value: rTok1})
		expect(t, "refresh", code, body, http.StatusNoContent)
		sTok2 := findRespCookie(cookies, session.CookieName).Value
		rTok2 := findRespCookie(cookies, refreshCookieName).Value

		code, outCookies, body := doCookieReq(t, env, http.MethodPost, "/api/v1/auth/logout",
			&http.Cookie{Name: session.CookieName, Value: sTok2})
		expect(t, "logout", code, body, http.StatusNoContent)
		if sc := findRespCookie(outCookies, session.CookieName); sc == nil || sc.MaxAge != -1 {
			t.Fatalf("expected expired session cookie, got %+v", sc)
		}
		if rc := findRespCookie(outCookies, refreshCookieName); rc == nil || rc.MaxAge != -1 {
			t.Fatalf("expected expired refresh cookie, got %+v", rc)
		}

		code, _, body = doCookieReq(t, env, http.MethodGet, "/api/v1/auth/me",
			&http.Cookie{Name: session.CookieName, Value: sTok2})
		expect(t, "me after logout", code, body, http.StatusOK)
		if me := decodeAuthMe(t, body); me.User != nil {
			t.Fatalf("expected user=nil after logout, got %+v", me)
		}

		code, refOutCookies, body := doCookieReq(t, env, http.MethodPost, "/api/v1/auth/refresh",
			&http.Cookie{Name: refreshCookieName, Value: rTok2})
		expect(t, "refresh after logout", code, body, http.StatusUnauthorized)
		if rc := findRespCookie(refOutCookies, refreshCookieName); rc == nil || rc.MaxAge != -1 {
			t.Fatalf("expected expired refresh cookie on 401, got %+v", rc)
		}
	})

	t.Run("logout_with_refresh_cookie_only", func(t *testing.T) {
		_, _, _, rTok1 := seedUserAndSession(t, env, "viewer")
		code, cookies, body := doCookieReq(t, env, http.MethodPost, "/api/v1/auth/refresh",
			&http.Cookie{Name: refreshCookieName, Value: rTok1})
		expect(t, "refresh", code, body, http.StatusNoContent)
		sTok2 := findRespCookie(cookies, session.CookieName).Value
		rTok2 := findRespCookie(cookies, refreshCookieName).Value

		code, _, body = doCookieReq(t, env, http.MethodPost, "/api/v1/auth/logout",
			&http.Cookie{Name: refreshCookieName, Value: rTok2})
		expect(t, "logout refresh-only", code, body, http.StatusNoContent)

		code, _, body = doCookieReq(t, env, http.MethodGet, "/api/v1/artifacts/"+uuid.NewString(),
			&http.Cookie{Name: session.CookieName, Value: sTok2})
		expect(t, "artifact with revoked session", code, body, http.StatusUnauthorized)

		code, _, body = doCookieReq(t, env, http.MethodPost, "/api/v1/auth/refresh",
			&http.Cookie{Name: refreshCookieName, Value: rTok2})
		expect(t, "refresh after refresh-only logout", code, body, http.StatusUnauthorized)
	})
}

func TestAuthRefreshReuseRevokesActiveSession_RealPostgres(t *testing.T) {
	env := testenv.Start(t, testenv.WithAuthzMode(authapi.AuthzEnforce), testenv.WithReaperDisabled())
	_, sess, _, rTok1 := seedUserAndSession(t, env, "viewer")

	code, cookies, body := doCookieReq(t, env, http.MethodPost, "/api/v1/auth/refresh",
		&http.Cookie{Name: refreshCookieName, Value: rTok1})
	expect(t, "initial refresh", code, body, http.StatusNoContent)
	sTok2 := findRespCookie(cookies, session.CookieName).Value
	rTok2 := findRespCookie(cookies, refreshCookieName).Value

	// Verify active S_tok_2 works before reuse attack.
	code, _, body = doCookieReq(t, env, http.MethodGet, "/api/v1/auth/me",
		&http.Cookie{Name: session.CookieName, Value: sTok2})
	expect(t, "me active", code, body, http.StatusOK)
	if me := decodeAuthMe(t, body); me.User == nil {
		t.Fatalf("expected active user before reuse, got %+v", me)
	}
	code, _, body = doCookieReq(t, env, http.MethodGet, "/api/v1/artifacts/"+uuid.NewString(),
		&http.Cookie{Name: session.CookieName, Value: sTok2})
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		t.Fatalf("expected authenticated non-auth error before reuse, got %d (%s)", code, body)
	}

	// Move R1's spend outside the concurrent-refresh grace window so the replay is reuse.
	if _, err := env.Pool.Exec(context.Background(),
		`UPDATE refresh_tokens SET used_at = now() - interval '1 hour' WHERE session_id = $1 AND used_at IS NOT NULL`,
		sess.ID); err != nil {
		t.Fatalf("backdate R1 used_at: %v", err)
	}

	// Replay spent R1 -> 401 SESSION_EXPIRED + clears cookie + revokes S_tok_2 & R2.
	code, outCookies, body := doCookieReq(t, env, http.MethodPost, "/api/v1/auth/refresh",
		&http.Cookie{Name: refreshCookieName, Value: rTok1})
	expect(t, "replay spent R1", code, body, http.StatusUnauthorized)
	if rc := findRespCookie(outCookies, refreshCookieName); rc == nil || rc.MaxAge != -1 {
		t.Fatalf("expected expired refresh cookie on reuse, got %+v", rc)
	}

	// Active S_tok_2 must be rejected immediately.
	code, _, body = doCookieReq(t, env, http.MethodGet, "/api/v1/auth/me",
		&http.Cookie{Name: session.CookieName, Value: sTok2})
	expect(t, "me after reuse", code, body, http.StatusOK)
	if me := decodeAuthMe(t, body); me.User != nil {
		t.Fatalf("expected user=nil after reuse revocation, got %+v", me)
	}
	code, _, body = doCookieReq(t, env, http.MethodGet, "/api/v1/artifacts/"+uuid.NewString(),
		&http.Cookie{Name: session.CookieName, Value: sTok2})
	expect(t, "artifact after reuse", code, body, http.StatusUnauthorized)

	// Unspent R2 must also be rejected.
	code, _, body = doCookieReq(t, env, http.MethodPost, "/api/v1/auth/refresh",
		&http.Cookie{Name: refreshCookieName, Value: rTok2})
	expect(t, "refresh with R2 after reuse", code, body, http.StatusUnauthorized)
}

func TestAuthRefreshConcurrentRace_RealPostgres(t *testing.T) {
	env := testenv.Start(t, testenv.WithAuthzMode(authapi.AuthzEnforce), testenv.WithReaperDisabled())
	_, sess, _, rTok1 := seedUserAndSession(t, env, "editor")

	type result struct {
		code    int
		cookies []*http.Cookie
		err     error
	}
	const workers = 5
	start := make(chan struct{})
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			code, cookies, _, err := doCookieReqE(env, http.MethodPost, "/api/v1/auth/refresh",
				&http.Cookie{Name: refreshCookieName, Value: rTok1})
			results <- result{code: code, cookies: cookies, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	// Tabs sharing one cookie: one wins; the rest get 409 and must neither revoke
	// the winner's session nor clear cookies.
	var okCount, conflictCount int
	var winnerSession string
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent refresh worker failed: %v", r.err)
		}
		switch r.code {
		case http.StatusNoContent:
			okCount++
			winnerSession = findRespCookie(r.cookies, session.CookieName).Value
		case http.StatusConflict:
			conflictCount++
			if len(r.cookies) != 0 {
				t.Fatalf("409 concurrent refresh set cookies: %+v", r.cookies)
			}
		default:
			t.Fatalf("unexpected concurrent refresh status: %d", r.code)
		}
	}
	if okCount != 1 || conflictCount != workers-1 {
		t.Fatalf("concurrent refresh counts: 204=%d 409=%d, want 204=1 409=%d", okCount, conflictCount, workers-1)
	}
	code, _, body := doCookieReq(t, env, http.MethodGet, "/api/v1/auth/me",
		&http.Cookie{Name: session.CookieName, Value: winnerSession})
	expect(t, "me with winner session", code, body, http.StatusOK)
	if me := decodeAuthMe(t, body); me.User == nil {
		t.Fatalf("winner session revoked by concurrent refresh, got %+v", me)
	}

	var tokenCount int
	if err := env.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM refresh_tokens WHERE session_id = $1`, sess.ID).Scan(&tokenCount); err != nil {
		t.Fatalf("count refresh tokens: %v", err)
	}
	if tokenCount != 2 {
		t.Fatalf("refresh_tokens count for session = %d, want 2 (R1 + single R2)", tokenCount)
	}
}

func TestAuthRefreshDBFailureLeavesTokenUnburned_RealPostgres(t *testing.T) {
	env := testenv.Start(t, testenv.WithAuthzMode(authapi.AuthzEnforce), testenv.WithReaperDisabled())
	ctx := context.Background()
	_, sess, _, rTok1 := seedUserAndSession(t, env, "editor")

	if _, err := env.Pool.Exec(ctx, `
		CREATE FUNCTION fail_session_update() RETURNS trigger AS $$
		BEGIN
			RAISE EXCEPTION 'injected db failure';
		END;
		$$ LANGUAGE plpgsql;
		CREATE TRIGGER trg_fail_session_update
		BEFORE UPDATE ON sessions
		FOR EACH ROW EXECUTE FUNCTION fail_session_update();
	`); err != nil {
		t.Fatalf("install fail trigger: %v", err)
	}
	dropTrigger := func() {
		_, _ = env.Pool.Exec(context.Background(), `
			DROP TRIGGER IF EXISTS trg_fail_session_update ON sessions;
			DROP FUNCTION IF EXISTS fail_session_update();
		`)
	}
	t.Cleanup(dropTrigger)

	// DB failure during Rotate rolls back R1 update & R2 insert, returns 500 with zero cookies.
	code, outCookies, body := doCookieReq(t, env, http.MethodPost, "/api/v1/auth/refresh",
		&http.Cookie{Name: refreshCookieName, Value: rTok1})
	expect(t, "refresh on db failure", code, body, http.StatusInternalServerError)
	if len(outCookies) != 0 {
		t.Fatalf("expected zero Set-Cookie headers on 500, got %+v", outCookies)
	}

	var usedAt *time.Time
	var count int
	if err := env.Pool.QueryRow(ctx,
		`SELECT used_at FROM refresh_tokens WHERE session_id = $1`, sess.ID).Scan(&usedAt); err != nil {
		t.Fatalf("query R1 used_at: %v", err)
	}
	if usedAt != nil {
		t.Fatalf("R1 was burned (used_at=%v) despite 500 rollback", *usedAt)
	}
	if err := env.Pool.QueryRow(ctx,
		`SELECT count(*) FROM refresh_tokens WHERE session_id = $1`, sess.ID).Scan(&count); err != nil {
		t.Fatalf("count refresh tokens: %v", err)
	}
	if count != 1 {
		t.Fatalf("refresh_tokens count = %d, want 1 after rollback", count)
	}

	// Dropping the fault trigger allows the same R1 to succeed cleanly.
	dropTrigger()
	code, retryCookies, body := doCookieReq(t, env, http.MethodPost, "/api/v1/auth/refresh",
		&http.Cookie{Name: refreshCookieName, Value: rTok1})
	expect(t, "refresh retry after recovery", code, body, http.StatusNoContent)
	sTok2 := findRespCookie(retryCookies, session.CookieName)
	if sTok2 == nil || sTok2.Value == "" {
		t.Fatalf("expected session cookie after retry, got %+v", retryCookies)
	}
	code, _, body = doCookieReq(t, env, http.MethodGet, "/api/v1/auth/me",
		&http.Cookie{Name: session.CookieName, Value: sTok2.Value})
	expect(t, "me after recovered refresh", code, body, http.StatusOK)
	if me := decodeAuthMe(t, body); me.User == nil {
		t.Fatalf("expected user != nil after recovered refresh, got %+v", me)
	}
}
