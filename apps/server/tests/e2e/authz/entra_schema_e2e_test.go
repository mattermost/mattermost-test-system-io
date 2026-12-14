//go:build e2e
// +build e2e

package authze2e

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
	"github.com/mattermost/mattermost-test-system-io/apps/server/migrations"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func sessions(env *testenv.Env) *session.Manager {
	return &session.Manager{Pool: env.Pool, TTL: time.Hour}
}

func TestMigrationUsersEntra(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := context.Background()

	up, err := migrations.FS.ReadFile("000037_users_entra.up.sql")
	if err != nil {
		t.Fatalf("read up: %v", err)
	}
	down, err := migrations.FS.ReadFile("000037_users_entra.down.sql")
	if err != nil {
		t.Fatalf("read down: %v", err)
	}

	insertEntra := func() error {
		_, err := env.Pool.Exec(ctx, `INSERT INTO users (entra_oid) VALUES ($1)`, uuid.New())
		return err
	}
	insertNone := func() error {
		_, err := env.Pool.Exec(ctx, `INSERT INTO users (email) VALUES ('nobody@example.com')`)
		return err
	}

	if err := insertEntra(); err != nil {
		t.Fatalf("entra-only user must insert: %v", err)
	}
	if err := insertNone(); err == nil {
		t.Fatal("user with no identity must be rejected")
	}

	if _, err := env.Pool.Exec(ctx, string(down)); err != nil {
		t.Fatalf("down: %v", err)
	}
	var n int
	if err := env.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE github_id IS NULL`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("after down: entra-only users = %d, err=%v", n, err)
	}
	if _, err := env.Pool.Exec(ctx, `INSERT INTO users (github_login) VALUES ('x')`); err == nil {
		t.Fatal("after down: github_id must be NOT NULL again")
	}

	if _, err := env.Pool.Exec(ctx, string(up)); err != nil {
		t.Fatalf("re-up: %v", err)
	}
	if err := insertEntra(); err != nil {
		t.Fatalf("after re-up: entra-only insert: %v", err)
	}
	if err := insertNone(); err == nil {
		t.Fatal("after re-up: identity-less user must be rejected")
	}
}

func TestSessionIssueStoresIP(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := context.Background()

	tests := []struct {
		name   string
		ip     string
		wantIP string
	}{
		{"host:port", "127.0.0.1:5555", "127.0.0.1"},
		{"bare ipv4", "10.1.2.3", "10.1.2.3"},
		{"bracketed ipv6 with port", "[::1]:8080", "::1"},
		{"empty", "", ""},
		{"garbage", "not-an-ip", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var uid uuid.UUID
			if err := env.Pool.QueryRow(ctx, `INSERT INTO users (entra_oid) VALUES ($1) RETURNING id`, uuid.New()).Scan(&uid); err != nil {
				t.Fatalf("insert user: %v", err)
			}
			_, s, err := sessions(env).Issue(ctx, uid, tc.ip, "ua")
			if err != nil {
				t.Fatalf("Issue(%q): %v", tc.ip, err)
			}
			var got string
			if err := env.Pool.QueryRow(ctx, `SELECT COALESCE(host(ip), '') FROM sessions WHERE id = $1`, s.ID).Scan(&got); err != nil {
				t.Fatalf("read ip: %v", err)
			}
			if got != tc.wantIP {
				t.Fatalf("stored ip = %q, want %q", got, tc.wantIP)
			}
		})
	}
}

func TestAuthMeEntraUser(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := context.Background()

	tests := []struct {
		name         string
		email        string
		displayName  string
		wantUsername string
	}{
		{"email", "a@example.com", "A", "a@example.com"},
		{"display name only", "", "Only Name", "Only Name"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var uid uuid.UUID
			if err := env.Pool.QueryRow(ctx, `
				INSERT INTO users (entra_oid, email, display_name)
				VALUES ($1, NULLIF($2,''), NULLIF($3,'')) RETURNING id`,
				uuid.New(), tc.email, tc.displayName).Scan(&uid); err != nil {
				t.Fatalf("insert user: %v", err)
			}
			tok, _, err := sessions(env).Issue(ctx, uid, "127.0.0.1:5555", "ua")
			if err != nil {
				t.Fatalf("issue: %v", err)
			}
			code, body := do(t, env, creds{cookie: tok}, http.MethodGet, "/api/v1/auth/me", nil)
			expect(t, "GET /auth/me", code, body, http.StatusOK)
			var out struct {
				User struct {
					Username string `json:"username"`
				} `json:"user"`
			}
			if err := json.Unmarshal(body, &out); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if out.User.Username == "" || out.User.Username != tc.wantUsername {
				t.Fatalf("username = %q, want %q (body=%s)", out.User.Username, tc.wantUsername, body)
			}
		})
	}
}
