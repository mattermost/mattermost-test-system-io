//go:build e2e

package authze2e

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func doHeaders(t *testing.T, env *testenv.Env, c creds, method, path string, body any, headers map[string]string) (int, []byte) {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			t.Fatalf("marshal: %v", err)
		}
	}
	req, err := http.NewRequest(method, env.ServerURL+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("X-API-Key", c.apiKey)
	}
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: c.cookie})
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("do %s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.Bytes()
}

func TestCrossOriginProtection(t *testing.T) {
	env := start(t, authapi.AuthzEnforce)

	tests := []struct {
		name    string
		creds   func() creds
		method  string
		path    string
		body    any
		headers map[string]string
		want    int
	}{
		{"public group: cross-site is 403", func() creds { return sessionFor(t, env, "editor") }, http.MethodPost, "/api/v1/auth/logout", nil, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"public group: same-site is 403", func() creds { return sessionFor(t, env, "editor") }, http.MethodPost, "/api/v1/auth/logout", nil, map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{"public group: foreign Origin is 403", func() creds { return sessionFor(t, env, "editor") }, http.MethodPost, "/api/v1/auth/logout", nil, map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"public group: same-origin is 2xx", func() creds { return sessionFor(t, env, "editor") }, http.MethodPost, "/api/v1/auth/logout", nil, map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusNoContent},
		{"public group: no Origin or Sec-Fetch-Site is 2xx", func() creds { return sessionFor(t, env, "editor") }, http.MethodPost, "/api/v1/auth/logout", nil, nil, http.StatusNoContent},
		{"protected group: cross-site is 403", func() creds { return creds{apiKey: env.IssueAPIKey(t, "csrf-key")} }, http.MethodPost, "/api/v1/reports/begin", groupBody(repoA), map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"protected group: API key with no Origin or Sec-Fetch-Site is 2xx", func() creds { return creds{apiKey: env.IssueAPIKey(t, "csrf-key-ci")} }, http.MethodPost, "/api/v1/reports/begin", groupBody(repoA), nil, http.StatusOK},
		{"GET is never blocked cross-site", func() creds { return creds{} }, http.MethodGet, "/api/v1/auth/me", nil, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusOK},
		{"GET is never blocked same-site", func() creds { return creds{} }, http.MethodGet, "/api/v1/auth/me", nil, map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, body := doHeaders(t, env, tc.creds(), tc.method, tc.path, tc.body, tc.headers)
			expect(t, tc.name, code, body, tc.want)
		})
	}
}
