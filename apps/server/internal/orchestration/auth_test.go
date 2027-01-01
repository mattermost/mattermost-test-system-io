package orchestration

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/policy"
)

func TestCheckRunOwner(t *testing.T) {
	oidcOwner := "repo:org/a:ref:refs/heads/main"
	keyID := uuid.New()
	run := &Run{OwnerOIDCSubject: &oidcOwner, OwnerAPIKeyID: &keyID}

	cases := []struct {
		name string
		run  *Run
		sub  authapi.Subject
		want error
	}{
		{"nil run", nil, authapi.Subject{Kind: "apikey", Role: policy.RoleAdmin}, ErrForbidden},
		{"admin apikey bypasses", run, authapi.Subject{Kind: "apikey", Role: policy.RoleAdmin, APIKeyID: uuid.New()}, nil},
		{"admin oidc bypasses", run, authapi.Subject{Kind: "oidc", Role: policy.RoleAdmin, OIDCSubject: "other"}, nil},
		{"admin session does not bypass", run, authapi.Subject{Kind: "session", Role: policy.RoleAdmin, OIDCSubject: "other"}, ErrForbidden},
		{"oidc owner", run, authapi.Subject{Kind: "oidc", Role: policy.RoleUploader, OIDCSubject: oidcOwner}, nil},
		{"oidc non-owner", run, authapi.Subject{Kind: "oidc", Role: policy.RoleUploader, OIDCSubject: "other"}, ErrForbidden},
		{"apikey owner", run, authapi.Subject{Kind: "apikey", Role: policy.RoleUploader, APIKeyID: keyID}, nil},
		{"apikey non-owner", run, authapi.Subject{Kind: "apikey", Role: policy.RoleUploader, APIKeyID: uuid.New()}, ErrForbidden},
	}
	for _, c := range cases {
		if err := CheckRunOwner(context.Background(), c.run, c.sub); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}
