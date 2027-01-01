//go:build e2e
// +build e2e

package authze2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/testutil/oidcmock"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

const (
	entraHTTPRedirect  = "http://localhost:8080/api/v1/auth/entra/callback"
	entraHTTPSRedirect = "https://tsio.example.test/api/v1/auth/entra/callback"
)

type httpResp struct {
	code   int
	header http.Header
	body   []byte
}

func (r httpResp) cookie(name string) *http.Cookie {
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func rawGet(t *testing.T, target string, cookies ...*http.Cookie) httpResp {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return httpResp{code: resp.StatusCode, header: resp.Header, body: body}
}

// entraFlow is one started sign-in: the flow cookie and the callback query Entra would send back.
type entraFlow struct {
	cookieName string
	parts      [3]string
	code       string
	state      string
	noCookie   bool
}

func beginEntra(t *testing.T, env *testenv.Env, login oidcmock.CodeLogin) *entraFlow {
	t.Helper()
	env.Mock.SetCodeLogin(login)

	start := rawGet(t, env.ServerURL+"/api/v1/auth/entra")
	expect(t, "entra start", start.code, start.body, http.StatusFound)
	var flowCookie *http.Cookie
	for _, c := range (&http.Response{Header: start.header}).Cookies() {
		if strings.HasSuffix(c.Name, "tsio_login") {
			flowCookie = c
		}
	}
	if flowCookie == nil {
		t.Fatal("entra start set no login cookie")
	}
	parts := strings.Split(flowCookie.Value, ".")
	if len(parts) != 3 {
		t.Fatalf("login cookie has %d parts, want 3", len(parts))
	}

	authz := rawGet(t, start.header.Get("Location"))
	expect(t, "mock authorize", authz.code, authz.body, http.StatusFound)
	back, err := url.Parse(authz.header.Get("Location"))
	if err != nil {
		t.Fatalf("parse callback location: %v", err)
	}
	return &entraFlow{
		cookieName: flowCookie.Name,
		parts:      [3]string{parts[0], parts[1], parts[2]},
		code:       back.Query().Get("code"),
		state:      back.Query().Get("state"),
	}
}

func (f *entraFlow) callback(t *testing.T, env *testenv.Env) httpResp {
	t.Helper()
	target := env.ServerURL + "/api/v1/auth/entra/callback?" + url.Values{"code": {f.code}, "state": {f.state}}.Encode()
	if f.noCookie {
		return rawGet(t, target)
	}
	return rawGet(t, target, &http.Cookie{Name: f.cookieName, Value: strings.Join(f.parts[:], ".")})
}

// entraSignIn runs a full sign-in and returns the session credentials.
func entraSignIn(t *testing.T, env *testenv.Env, login oidcmock.CodeLogin) (creds, httpResp) {
	t.Helper()
	resp := beginEntra(t, env, login).callback(t, env)
	expect(t, "entra callback", resp.code, resp.body, http.StatusFound)
	c := resp.cookie(session.CookieName)
	if c == nil || c.Value == "" {
		t.Fatal("callback set no session cookie")
	}
	return creds{cookie: c.Value}, resp
}

func entraLogin(oid uuid.UUID, roles ...string) oidcmock.CodeLogin {
	claims := map[string]any{"oid": oid.String(), "name": "Test User", "email": "user@example.test"}
	if roles != nil {
		claims["roles"] = roles
	}
	return oidcmock.CodeLogin{Claims: claims}
}

func countRows(t *testing.T, env *testenv.Env, query string, args ...any) int {
	t.Helper()
	var n int
	if err := env.Pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func meRole(t *testing.T, env *testenv.Env, c creds) string {
	t.Helper()
	code, body := do(t, env, c, http.MethodGet, "/api/v1/auth/me", nil)
	expect(t, "auth/me", code, body, http.StatusOK)
	var out struct {
		User *struct {
			Role string `json:"role"`
		} `json:"user"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.User == nil {
		t.Fatalf("auth/me body %s: err=%v", body, err)
	}
	return out.User.Role
}

func TestEntraLoginRoleSync(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled(), testenv.WithEntra(entraHTTPRedirect))
	oid := uuid.New()

	admin, _ := entraSignIn(t, env, entraLogin(oid, "TSIO.Admin"))
	if got := meRole(t, env, admin); got != "admin" {
		t.Fatalf("role after admin login = %q, want admin", got)
	}
	id := insertGroup(t, env, "mattermost/repo-entra-admin")
	code, body := do(t, env, admin, http.MethodDelete, "/api/v1/reports/"+id, nil)
	expect(t, "admin delete", code, body, http.StatusNoContent)

	viewer, _ := entraSignIn(t, env, entraLogin(oid, "TSIO.Viewer"))
	if got := meRole(t, env, viewer); got != "viewer" {
		t.Fatalf("role after demotion = %q, want viewer", got)
	}
	id = insertGroup(t, env, "mattermost/repo-entra-demoted")
	code, body = do(t, env, viewer, http.MethodDelete, "/api/v1/reports/"+id, nil)
	expect(t, "demoted delete", code, body, http.StatusForbidden)
	if !groupExists(t, env, id) {
		t.Fatal("forbidden delete removed the report group")
	}

	if n := countRows(t, env, `SELECT count(*) FROM users WHERE entra_oid = $1`, oid); n != 1 {
		t.Fatalf("users rows for oid = %d, want 1", n)
	}
}

func TestEntraCallbackRejects(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled(), testenv.WithEntra(entraHTTPRedirect))

	tests := []struct {
		name   string
		login  oidcmock.CodeLogin
		tamper func(t *testing.T, f *entraFlow)
	}{
		{name: "missing state cookie", tamper: func(_ *testing.T, f *entraFlow) { f.noCookie = true }},
		{name: "wrong state cookie", tamper: func(_ *testing.T, f *entraFlow) { f.parts[0] = "forged" }},
		{name: "wrong nonce", tamper: func(_ *testing.T, f *entraFlow) { f.parts[1] = "forged" }},
		{name: "wrong tid", login: oidcmock.CodeLogin{Claims: map[string]any{"tid": uuid.NewString()}}},
		{name: "wrong aud", login: oidcmock.CodeLogin{Audience: "someone-else"}},
		{name: "expired token", login: oidcmock.CodeLogin{ExpiresIn: -time.Hour}},
		{name: "wrong PKCE verifier", tamper: func(_ *testing.T, f *entraFlow) { f.parts[2] = strings.Repeat("a", 43) }},
		{name: "actions JWT as code", tamper: func(t *testing.T, f *entraFlow) {
			f.code = env.Mock.IssueToken(t, oidcmock.Claims{Subject: "repo:mattermost/x:ref:refs/heads/main", Audience: "tsio", Repository: "mattermost/x", RepositoryOwner: owner})
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := beginEntra(t, env, tc.login)
			if tc.tamper != nil {
				tc.tamper(t, f)
			}
			resp := f.callback(t, env)
			if resp.code < 400 || resp.code >= 500 {
				t.Fatalf("status = %d, want 4xx, body=%s", resp.code, resp.body)
			}
			if c := resp.cookie(session.CookieName); c != nil {
				t.Fatalf("rejected callback set a session cookie")
			}
			if n := countRows(t, env, `SELECT count(*) FROM sessions`); n != 0 {
				t.Fatalf("sessions rows = %d, want 0", n)
			}
		})
	}

	t.Run("access_denied", func(t *testing.T) {
		resp := rawGet(t, env.ServerURL+"/api/v1/auth/entra/callback?error=access_denied&error_description=nope")
		expect(t, "access_denied", resp.code, resp.body, http.StatusForbidden)
		if c := resp.cookie(session.CookieName); c != nil {
			t.Fatal("access_denied set a session cookie")
		}
		if n := countRows(t, env, `SELECT count(*) FROM sessions`); n != 0 {
			t.Fatalf("sessions rows = %d, want 0", n)
		}
	})
}

func TestEntraIDTokenRejectedAsBearer(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled(), testenv.WithEntra(entraHTTPRedirect))

	oid := uuid.NewString()
	idToken := env.Mock.IssueToken(t, oidcmock.Claims{
		Subject:  oid,
		Audience: testenv.EntraClientID,
		Extra:    map[string]any{"oid": oid, "tid": testenv.EntraTenantID, "roles": []string{"TSIO.Admin"}},
	})
	code, body := do(t, env, creds{bearer: idToken}, http.MethodPost, "/api/v1/reports/begin", groupBody("mattermost/repo-entra-bearer"))
	expect(t, "id_token as bearer", code, body, http.StatusUnauthorized)
	if n := groupCount(t, env, "mattermost/repo-entra-bearer"); n != 0 {
		t.Fatalf("rejected bearer created %d groups", n)
	}

	env.InsertPolicy(t, "uploader", 1, "uploader", map[string]string{"repository_owner": owner, "workflow": wfUploader})
	// The claims of a valid Actions token, signed by another issuer (where an Entra
	// token sits): rejected on issuer and keys, not on audience.
	foreign := oidcmock.NewProvider(t)
	foreignTok := foreign.IssueToken(t, oidcmock.Claims{
		Subject:         "repo:" + repoA + ":ref:refs/heads/main",
		Audience:        "tsio",
		Repository:      repoA,
		RepositoryOwner: owner,
		Workflow:        wfUploader,
		Ref:             "refs/heads/main",
	})
	code, body = do(t, env, creds{bearer: foreignTok}, http.MethodPost, "/api/v1/reports/begin", groupBody(repoA))
	expect(t, "foreign-issuer bearer", code, body, http.StatusUnauthorized)
	if n := groupCount(t, env, repoA); n != 0 {
		t.Fatalf("foreign-issuer bearer created %d groups", n)
	}

	req, err := http.NewRequest(http.MethodGet, env.ServerURL+"/api/v1/auth/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+oidcTok(t, env, repoA, wfUploader).bearer)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("auth/me with actions bearer: status = %d, want 200, body=%s", resp.StatusCode, raw)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("auth/me body %s: %v", raw, err)
	}
	if u, ok := out["user"]; !ok || string(u) != "null" {
		t.Fatalf("auth/me with actions bearer = %s, want user null", raw)
	}
	if len(resp.Header.Values("Set-Cookie")) != 0 {
		t.Fatalf("auth/me set cookies: %v", resp.Header.Values("Set-Cookie"))
	}
}

func TestEntraViewerAndUnassigned(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled(), testenv.WithEntra(entraHTTPRedirect))

	tests := []struct {
		name  string
		roles []string
	}{
		{"viewer role only", []string{"TSIO.Viewer"}},
		{"no roles claim", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := entraSignIn(t, env, entraLogin(uuid.New(), tc.roles...))
			if got := meRole(t, env, c); got != "viewer" {
				t.Fatalf("role = %q, want viewer", got)
			}

			code, body := do(t, env, c, http.MethodGet, "/api/v1/artifacts/"+uuid.NewString(), nil)
			expect(t, "artifact read", code, body, http.StatusNotFound)

			id := insertGroup(t, env, "mattermost/repo-entra-viewer-"+uuid.NewString()[:8])
			code, body = do(t, env, c, http.MethodDelete, "/api/v1/reports/"+id, nil)
			expect(t, "viewer delete", code, body, http.StatusForbidden)
			if !groupExists(t, env, id) {
				t.Fatal("forbidden delete removed the report group")
			}

			repo := "mattermost/repo-entra-begin-" + uuid.NewString()[:8]
			code, body = do(t, env, c, http.MethodPost, "/api/v1/reports/begin", groupBody(repo))
			expect(t, "viewer begin", code, body, http.StatusForbidden)
			if n := groupCount(t, env, repo); n != 0 {
				t.Fatalf("forbidden begin created %d groups", n)
			}
		})
	}
}

func TestEntraSessionCookies(t *testing.T) {
	tests := []struct {
		name       string
		redirect   string
		cookieName string
		secure     bool
	}{
		{"https redirect", entraHTTPSRedirect, "__Host-tsio_login", true},
		{"http localhost redirect", entraHTTPRedirect, "tsio_login", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := testenv.Start(t, testenv.WithReaperDisabled(), testenv.WithEntra(tc.redirect))

			start := rawGet(t, env.ServerURL+"/api/v1/auth/entra")
			expect(t, "entra start", start.code, start.body, http.StatusFound)
			flow := start.cookie(tc.cookieName)
			if flow == nil {
				t.Fatalf("no %s cookie in %v", tc.cookieName, start.header.Values("Set-Cookie"))
			}
			if flow.Secure != tc.secure || flow.Path != "/" || flow.Domain != "" || !flow.HttpOnly || flow.SameSite != http.SameSiteLaxMode {
				t.Fatalf("flow cookie attributes = %+v", flow)
			}

			before := time.Now()
			c, resp := entraSignIn(t, env, entraLogin(uuid.New(), "TSIO.Admin"))
			after := time.Now()

			for _, h := range resp.header.Values("Set-Cookie") {
				if strings.Contains(h, "tsio_refresh") {
					t.Fatalf("callback set a refresh cookie: %s", h)
				}
			}
			if cleared := resp.cookie(tc.cookieName); cleared == nil || cleared.MaxAge >= 0 {
				t.Fatalf("flow cookie not cleared: %+v", cleared)
			}
			if sc := resp.cookie(session.CookieName); sc.Secure != tc.secure || !sc.HttpOnly || sc.Path != "/" {
				t.Fatalf("session cookie attributes = %+v", sc)
			}
			if n := countRows(t, env, `SELECT count(*) FROM refresh_tokens`); n != 0 {
				t.Fatalf("refresh_tokens rows = %d, want 0", n)
			}

			var expires time.Time
			q := `SELECT expires_at FROM sessions`
			if err := env.Pool.QueryRow(context.Background(), q).Scan(&expires); err != nil {
				t.Fatalf("read expires_at: %v", err)
			}
			if expires.Before(before.Add(testenv.SessionTTL).Add(-time.Second)) || expires.After(after.Add(testenv.SessionTTL).Add(time.Second)) {
				t.Fatalf("expires_at = %s, want issue time + %s (between %s and %s)", expires, testenv.SessionTTL, before, after)
			}

			code, body := do(t, env, c, http.MethodPost, "/api/v1/auth/refresh", nil)
			if code != http.StatusUnauthorized {
				t.Fatalf("refresh status = %d, want 401, body=%s", code, body)
			}
			var again time.Time
			if err := env.Pool.QueryRow(context.Background(), q).Scan(&again); err != nil {
				t.Fatalf("re-read expires_at: %v", err)
			}
			if !again.Equal(expires) {
				t.Fatalf("refresh moved expires_at from %s to %s", expires, again)
			}
		})
	}
}
