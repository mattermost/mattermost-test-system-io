// Package oidcmock serves a fake OIDC provider — `/.well-known/openid-configuration`
// and `/jwks.json` — plus a helper to sign ID tokens. Used by unit tests of
// the OIDC verifier and by the OIDC E2E suite in tests/e2e/oidc/.
//
// Build tag-free so any test (unit or e2e) can import it.
package oidcmock

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // kid generation only; collision tolerance is fine
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// Provider is an in-process OIDC provider for tests.
type Provider struct {
	Server *httptest.Server
	Issuer string
	kid    string
	priv   *rsa.PrivateKey

	mu    sync.Mutex
	flow  *codeFlow
	login CodeLogin
	codes map[string]codeGrant
}

type codeFlow struct {
	clientID string
	tenantID string
	cert     *x509.Certificate
}

type codeGrant struct {
	challenge   string
	nonce       string
	redirectURI string
	login       CodeLogin
}

// CodeLogin shapes the id_token the next authorization-code sign-ins receive.
type CodeLogin struct {
	// Claims are merged over the defaults (random oid, tid, nonce from the authorize request).
	Claims map[string]any
	// Audience overrides the client id.
	Audience string
	// ExpiresIn is the token lifetime; 0 means 10 minutes and a negative value an expired token.
	ExpiresIn time.Duration
}

// NewProvider generates an RSA keypair and starts an httptest server that
// serves the OIDC discovery + JWKS endpoints. Caller is responsible for
// calling Close() (preferably via t.Cleanup).
func NewProvider(t *testing.T) *Provider {
	t.Helper()

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	kid := keyID(&priv.PublicKey)

	mux := http.NewServeMux()
	p := &Provider{priv: priv, kid: kid, codes: map[string]codeGrant{}}
	mux.HandleFunc("/authorize", p.authorize)
	mux.HandleFunc("/token", p.token)

	// Discovery document. Issuer is the server's base URL, which we set after
	// starting the server (chicken-and-egg). We bind the handler to a closure
	// reading p.Issuer which gets populated below.
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"issuer":                                p.Issuer,
			"jwks_uri":                              p.Issuer + "/jwks.json",
			"response_types_supported":              []string{"id_token"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})

	jwksHandler := func(w http.ResponseWriter, _ *http.Request) {
		jwk := map[string]any{
			"kty": "RSA",
			"alg": "RS256",
			"use": "sig",
			"kid": p.kid,
			"n":   base64URL(priv.N.Bytes()),
			"e":   base64URL(big.NewInt(int64(priv.E)).Bytes()),
		}
		writeJSON(w, map[string]any{"keys": []any{jwk}})
	}
	// Legacy path (kept for tests that still use OIDC discovery).
	mux.HandleFunc("/jwks.json", jwksHandler)
	// GitHub + seed-script convention: direct JWKS URL derived from issuer.
	mux.HandleFunc("/.well-known/jwks", jwksHandler)

	p.Server = httptest.NewServer(mux)
	p.Issuer = p.Server.URL

	t.Cleanup(p.Server.Close)
	return p
}

// Close tears down the httptest server.
func (p *Provider) Close() { p.Server.Close() }

// Claims captures the GitHub Actions OIDC claims the server needs. Additional
// claims may be passed as a map via the Extra field.
type Claims struct {
	Subject         string
	Audience        string
	Repository      string
	RepositoryOwner string
	Workflow        string
	Ref             string
	Environment     string
	ExpiresIn       time.Duration // 0 → 10 minutes
	NotBefore       time.Duration // signed offset (0 → now)
	Extra           map[string]any
}

// IssueToken produces an RS256-signed JWT whose issuer is p.Issuer.
func (p *Provider) IssueToken(t *testing.T, claims Claims) string {
	t.Helper()
	signed, err := p.signToken(claims)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signed
}

func (p *Provider) signToken(claims Claims) (string, error) {
	now := time.Now().UTC()
	exp := claims.ExpiresIn
	if exp == 0 {
		exp = 10 * time.Minute
	}

	body := jwt.MapClaims{
		"iss": p.Issuer,
		"sub": claims.Subject,
		"aud": claims.Audience,
		"iat": now.Add(claims.NotBefore).Unix(),
		"nbf": now.Add(claims.NotBefore).Unix(),
		"exp": now.Add(claims.NotBefore).Add(exp).Unix(),
	}
	if claims.Repository != "" {
		body["repository"] = claims.Repository
	}
	if claims.RepositoryOwner != "" {
		body["repository_owner"] = claims.RepositoryOwner
	}
	if claims.Workflow != "" {
		body["workflow"] = claims.Workflow
	}
	if claims.Ref != "" {
		body["ref"] = claims.Ref
	}
	if claims.Environment != "" {
		body["environment"] = claims.Environment
	}
	for k, v := range claims.Extra {
		body[k] = v
	}

	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, body)
	tok.Header["kid"] = p.kid

	return tok.SignedString(p.priv)
}

// EnableCodeFlow turns on /authorize and /token for an Entra-style code flow.
// /token accepts only a client assertion signed by the key of cert.
func (p *Provider) EnableCodeFlow(clientID, tenantID string, cert *x509.Certificate) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.flow = &codeFlow{clientID: clientID, tenantID: tenantID, cert: cert}
}

// SetCodeLogin sets the id_token shape for sign-ins that reach /authorize after the call.
func (p *Provider) SetCodeLogin(l CodeLogin) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.login = l
}

func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if p.flow == nil || err != nil || redirect.Scheme == "" ||
		q.Get("response_type") != "code" || q.Get("client_id") != p.flow.clientID ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" ||
		q.Get("state") == "" || q.Get("nonce") == "" {
		http.Error(w, "invalid_request", http.StatusBadRequest)
		return
	}
	code := uuid.NewString()
	p.codes[code] = codeGrant{
		challenge:   q.Get("code_challenge"),
		nonce:       q.Get("nonce"),
		redirectURI: q.Get("redirect_uri"),
		login:       p.login,
	}
	rq := redirect.Query()
	rq.Set("code", code)
	rq.Set("state", q.Get("state"))
	redirect.RawQuery = rq.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fail := func() {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant"})
	}
	raw, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	form, parseErr := url.ParseQuery(string(raw))
	if p.flow == nil || readErr != nil || parseErr != nil || form.Get("grant_type") != "authorization_code" ||
		form.Get("client_id") != p.flow.clientID {
		fail()
		return
	}
	grant, ok := p.codes[form.Get("code")]
	delete(p.codes, form.Get("code"))
	sum := sha256.Sum256([]byte(form.Get("code_verifier")))
	if !ok || form.Get("redirect_uri") != grant.redirectURI ||
		subtle.ConstantTimeCompare([]byte(base64URL(sum[:])), []byte(grant.challenge)) != 1 ||
		!p.validAssertion(form) {
		fail()
		return
	}

	claims := Claims{
		Audience:  p.flow.clientID,
		ExpiresIn: grant.login.ExpiresIn,
		Extra: map[string]any{
			"oid":   uuid.NewString(),
			"tid":   p.flow.tenantID,
			"nonce": grant.nonce,
		},
	}
	if grant.login.Audience != "" {
		claims.Audience = grant.login.Audience
	}
	for k, v := range grant.login.Claims {
		claims.Extra[k] = v
	}
	claims.Subject, _ = claims.Extra["oid"].(string)
	idToken, err := p.signToken(claims)
	if err != nil {
		http.Error(w, "sign", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"access_token": "mock-access-token",
		"token_type":   "Bearer",
		"expires_in":   3600,
		"id_token":     idToken,
	})
}

func (p *Provider) validAssertion(form url.Values) bool {
	if form.Get("client_assertion_type") != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" {
		return false
	}
	pub, ok := p.flow.cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return false
	}
	tok, err := jwt.Parse(form.Get("client_assertion"),
		func(*jwt.Token) (any, error) { return pub, nil },
		jwt.WithValidMethods([]string{"PS256"}),
		jwt.WithIssuer(p.flow.clientID),
		jwt.WithSubject(p.flow.clientID),
		jwt.WithAudience(p.Issuer+"/token"),
		jwt.WithExpirationRequired(),
	)
	if err != nil || !tok.Valid {
		return false
	}
	thumb := sha256.Sum256(p.flow.cert.Raw)
	return tok.Header["x5t#S256"] == base64URL(thumb[:])
}

// keyID computes a stable-ish kid from the RSA modulus.
func keyID(pub *rsa.PublicKey) string {
	h := sha1.Sum(pub.N.Bytes()) //nolint:gosec // not for security, just a kid
	return base64URL(h[:8])
}

func base64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
