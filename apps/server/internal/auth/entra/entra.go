// Package entra implements Microsoft Entra ID sign-in for a single tenant:
// authorization code with PKCE (S256) and nonce, a certificate client
// assertion (private_key_jwt), and ID-token verification against statically
// pinned tenant endpoints.
package entra

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

const (
	loginBase = "https://login.microsoftonline.com/"

	roleAdmin  = "admin"
	roleViewer = "viewer"

	appRoleAdmin = "TSIO.Admin"

	assertionTTL  = 5 * time.Minute
	httpTimeout   = 10 * time.Second
	assertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
)

// ErrCertificateExpired is wrapped by ParseCredential when the certificate is
// past its NotAfter.
var ErrCertificateExpired = errors.New("entra: certificate expired")

// Config is the static configuration of one Entra app registration.
type Config struct {
	TenantID    string
	ClientID    string
	RedirectURL string
	Credential  *Credential
}

// Identity is the verified result of a sign-in.
type Identity struct {
	OID         uuid.UUID
	Email       string
	DisplayName string
	Role        string
}

// AuthRequest is one started sign-in. State, Nonce and Verifier must be kept
// server-side (flow cookie) until the callback.
type AuthRequest struct {
	URL      string
	State    string
	Nonce    string
	Verifier string
}

// Credential is the certificate and RSA key used to sign client assertions.
type Credential struct {
	cert *x509.Certificate
	key  *rsa.PrivateKey
	x5t  string
}

// Flow runs the Entra sign-in for one tenant.
type Flow struct {
	cfg      Config
	oauth    oauth2.Config
	tokenURL string
	client   *http.Client
	verifier *oidc.IDTokenVerifier
}

// Endpoints returns the pinned v2.0 endpoints of a tenant. Nothing is fetched,
// so boot never depends on Entra being reachable.
func Endpoints(tenantID string) oidc.ProviderConfig {
	base := loginBase + tenantID
	return oidc.ProviderConfig{
		IssuerURL: base + "/v2.0",
		AuthURL:   base + "/oauth2/v2.0/authorize",
		TokenURL:  base + "/oauth2/v2.0/token",
		JWKSURL:   base + "/discovery/v2.0/keys",
	}
}

// ParseCredential reads a PEM bundle holding the certificate and its RSA
// private key, and rejects a mismatched pair or a certificate not yet valid.
// An expired certificate yields an error wrapping ErrCertificateExpired.
func ParseCredential(pemBytes []byte) (*Credential, error) {
	pair, err := tls.X509KeyPair(pemBytes, pemBytes)
	if err != nil {
		return nil, fmt.Errorf("entra: certificate and key: %w", err)
	}
	key, ok := pair.PrivateKey.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("entra: private key must be RSA")
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("entra: parse certificate: %w", err)
	}
	now := time.Now()
	if now.Before(cert.NotBefore) {
		return nil, fmt.Errorf("entra: certificate not valid before %s", cert.NotBefore.UTC().Format(time.RFC3339))
	}
	if !now.Before(cert.NotAfter) {
		return nil, fmt.Errorf("%w at %s", ErrCertificateExpired, cert.NotAfter.UTC().Format(time.RFC3339))
	}
	sum := sha256.Sum256(cert.Raw)
	return &Credential{cert: cert, key: key, x5t: base64.RawURLEncoding.EncodeToString(sum[:])}, nil
}

// NotAfter is the certificate expiry, for monitoring.
func (c *Credential) NotAfter() time.Time { return c.cert.NotAfter }

func (c *Credential) assertion(clientID, tokenURL string, now time.Time) (string, error) {
	tok := jwt.NewWithClaims(jwt.SigningMethodPS256, jwt.RegisteredClaims{
		Issuer:    clientID,
		Subject:   clientID,
		Audience:  jwt.ClaimStrings{tokenURL},
		ID:        uuid.NewString(),
		IssuedAt:  jwt.NewNumericDate(now),
		NotBefore: jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(assertionTTL)),
	})
	tok.Header["x5t#S256"] = c.x5t
	return tok.SignedString(c.key)
}

// New builds a Flow against the pinned Entra endpoints of cfg.TenantID.
func New(cfg Config) (*Flow, error) {
	return NewWithEndpoints(cfg, Endpoints(cfg.TenantID))
}

// NewWithEndpoints builds a Flow against explicit endpoints. It exists so
// tests can point the flow at an in-process server; production uses New.
func NewWithEndpoints(cfg Config, ep oidc.ProviderConfig) (*Flow, error) {
	return newFlow(cfg, ep, &http.Client{Timeout: httpTimeout})
}

func newFlow(cfg Config, ep oidc.ProviderConfig, client *http.Client) (*Flow, error) {
	if cfg.TenantID == "" || cfg.ClientID == "" || cfg.RedirectURL == "" {
		return nil, errors.New("entra: tenant id, client id and redirect url are required")
	}
	if cfg.Credential == nil {
		return nil, errors.New("entra: client certificate is required")
	}
	provider := ep.NewProvider(oidc.ClientContext(context.Background(), client))
	return &Flow{
		cfg: cfg,
		oauth: oauth2.Config{
			ClientID:    cfg.ClientID,
			RedirectURL: cfg.RedirectURL,
			Scopes:      []string{oidc.ScopeOpenID, "profile", "email"},
			Endpoint: oauth2.Endpoint{
				AuthURL:   ep.AuthURL,
				TokenURL:  ep.TokenURL,
				AuthStyle: oauth2.AuthStyleInParams,
			},
		},
		tokenURL: ep.TokenURL,
		client:   client,
		verifier: provider.Verifier(&oidc.Config{
			ClientID:             cfg.ClientID,
			SupportedSigningAlgs: []string{oidc.RS256},
		}),
	}, nil
}

// Start begins a sign-in: fresh state, nonce and PKCE verifier, and the
// authorize URL using response_mode=query.
func (f *Flow) Start() (AuthRequest, error) {
	state, err := randomString()
	if err != nil {
		return AuthRequest{}, err
	}
	nonce, err := randomString()
	if err != nil {
		return AuthRequest{}, err
	}
	verifier := oauth2.GenerateVerifier()
	u := f.oauth.AuthCodeURL(state,
		oidc.Nonce(nonce),
		oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("response_mode", "query"),
	)
	return AuthRequest{URL: u, State: state, Nonce: nonce, Verifier: verifier}, nil
}

// Exchange redeems the authorization code with a client assertion and returns
// the verified identity. No Entra token is retained.
func (f *Flow) Exchange(ctx context.Context, code, verifier, nonce string) (Identity, error) {
	assertion, err := f.cfg.Credential.assertion(f.cfg.ClientID, f.tokenURL, time.Now())
	if err != nil {
		return Identity{}, fmt.Errorf("entra: sign client assertion: %w", err)
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, f.client)
	tok, err := f.oauth.Exchange(ctx, code,
		oauth2.VerifierOption(verifier),
		oauth2.SetAuthURLParam("client_assertion_type", assertionType),
		oauth2.SetAuthURLParam("client_assertion", assertion),
	)
	if err != nil {
		return Identity{}, fmt.Errorf("entra: code exchange: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return Identity{}, errors.New("entra: token response has no id_token")
	}
	return f.VerifyIDToken(ctx, raw, nonce)
}

// VerifyIDToken checks signature, iss, aud, exp and nbf (go-oidc), then the
// nonce, tenant and object id.
func (f *Flow) VerifyIDToken(ctx context.Context, raw, nonce string) (Identity, error) {
	tok, err := f.verifier.Verify(ctx, raw)
	if err != nil {
		return Identity{}, fmt.Errorf("entra: verify id_token: %w", err)
	}
	var c struct {
		Nonce             string   `json:"nonce"`
		TID               string   `json:"tid"`
		OID               string   `json:"oid"`
		Roles             []string `json:"roles"`
		Name              string   `json:"name"`
		Email             string   `json:"email"`
		PreferredUsername string   `json:"preferred_username"`
	}
	if err := tok.Claims(&c); err != nil {
		return Identity{}, fmt.Errorf("entra: claims: %w", err)
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(c.Nonce), []byte(nonce)) != 1 {
		return Identity{}, errors.New("entra: nonce mismatch")
	}
	if c.TID != f.cfg.TenantID {
		return Identity{}, errors.New("entra: tenant mismatch")
	}
	oid, err := uuid.Parse(c.OID)
	if err != nil || oid == uuid.Nil {
		return Identity{}, errors.New("entra: oid is not a UUID")
	}
	email := c.Email
	if email == "" {
		email = c.PreferredUsername
	}
	return Identity{OID: oid, Email: email, DisplayName: c.Name, Role: roleFor(c.Roles)}, nil
}

func roleFor(roles []string) string {
	if slices.Contains(roles, appRoleAdmin) {
		return roleAdmin
	}
	return roleViewer
}

func randomString() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("entra: random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
