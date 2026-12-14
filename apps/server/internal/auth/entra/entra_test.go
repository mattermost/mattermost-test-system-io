package entra

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	testTenant = "11111111-2222-3333-4444-555555555555"
	testClient = "99999999-8888-7777-6666-555555555555"
	testKID    = "test-kid"
)

func genKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func genCredential(t *testing.T) (*Credential, *rsa.PublicKey, *x509.Certificate) {
	t.Helper()
	key := genKey(t)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "tsio-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER := x509.MarshalPKCS1PrivateKey(key)
	bundle := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: keyDER})...)
	cred, err := ParseCredential(bundle)
	if err != nil {
		t.Fatal(err)
	}
	return cred, &key.PublicKey, cred.cert
}

func jwksHandler(pub *rsa.PublicKey) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": testKID,
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
		}}})
	}
}

func TestRoleFor(t *testing.T) {
	tests := []struct {
		name  string
		roles []string
		want  string
	}{
		{"admin", []string{"TSIO.Admin"}, "admin"},
		{"viewer", []string{"TSIO.Viewer"}, "viewer"},
		{"none", nil, "viewer"},
		{"unknown", []string{"Other.Role"}, "viewer"},
		{"editor maps to viewer", []string{"TSIO.Editor"}, "viewer"},
		{"highest wins", []string{"TSIO.Viewer", "TSIO.Admin"}, "admin"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := roleFor(tc.roles); got != tc.want {
				t.Fatalf("roleFor(%v) = %q, want %q", tc.roles, got, tc.want)
			}
		})
	}
}

func TestEndpointsPinned(t *testing.T) {
	ep := Endpoints(testTenant)
	want := map[string][2]string{
		"issuer":    {ep.IssuerURL, "https://login.microsoftonline.com/" + testTenant + "/v2.0"},
		"authorize": {ep.AuthURL, "https://login.microsoftonline.com/" + testTenant + "/oauth2/v2.0/authorize"},
		"token":     {ep.TokenURL, "https://login.microsoftonline.com/" + testTenant + "/oauth2/v2.0/token"},
		"jwks":      {ep.JWKSURL, "https://login.microsoftonline.com/" + testTenant + "/discovery/v2.0/keys"},
	}
	for name, pair := range want {
		if pair[0] != pair[1] {
			t.Errorf("%s = %q, want %q", name, pair[0], pair[1])
		}
	}
}

func TestClientAssertion(t *testing.T) {
	cred, pub, cert := genCredential(t)
	ep := Endpoints(testTenant)
	now := time.Now()
	raw, err := cred.assertion(testClient, ep.TokenURL, now)
	if err != nil {
		t.Fatal(err)
	}
	var claims jwt.RegisteredClaims
	tok, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) { return pub, nil },
		jwt.WithValidMethods([]string{"PS256"}), jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil || !tok.Valid {
		t.Fatalf("parse: %v", err)
	}
	sum := sha256.Sum256(cert.Raw)
	if got, want := tok.Header["x5t#S256"], base64.RawURLEncoding.EncodeToString(sum[:]); got != want {
		t.Errorf("x5t#S256 = %v, want %v", got, want)
	}
	if aud, _ := claims.GetAudience(); len(aud) != 1 || aud[0] != ep.TokenURL {
		t.Errorf("aud = %v, want [%s]", aud, ep.TokenURL)
	}
	if claims.Issuer != testClient || claims.Subject != testClient {
		t.Errorf("iss/sub = %q/%q, want %q", claims.Issuer, claims.Subject, testClient)
	}
	if ttl := claims.ExpiresAt.Sub(claims.IssuedAt.Time); ttl <= 0 || ttl > 5*time.Minute {
		t.Errorf("exp - iat = %s, want (0, 5m]", ttl)
	}
	if claims.ID == "" {
		t.Error("jti is empty")
	}
}

func newTestFlow(t *testing.T, srv *httptest.Server, cred *Credential) *Flow {
	t.Helper()
	ep := Endpoints(testTenant)
	ep.JWKSURL = srv.URL + "/keys"
	ep.TokenURL = srv.URL + "/token"
	f, err := NewWithEndpoints(Config{
		TenantID: testTenant, ClientID: testClient,
		RedirectURL: "https://tsio.example/api/v1/auth/entra/callback", Credential: cred,
	}, ep)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestVerifyIDToken(t *testing.T) {
	cred, _, _ := genCredential(t)
	signKey := genKey(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/keys", jwksHandler(&signKey.PublicKey))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	f := newTestFlow(t, srv, cred)

	const nonce = "the-nonce"
	good := func() jwt.MapClaims {
		return jwt.MapClaims{
			"iss": Endpoints(testTenant).IssuerURL, "aud": testClient, "tid": testTenant,
			"oid": uuid.NewString(), "nonce": nonce, "name": "Ada", "email": "ada@example.com",
			"roles": []string{"TSIO.Admin"},
			"iat":   time.Now().Unix(), "nbf": time.Now().Unix(),
			"exp": time.Now().Add(time.Hour).Unix(),
		}
	}
	tests := []struct {
		name    string
		method  jwt.SigningMethod
		mutate  func(jwt.MapClaims)
		nonce   string
		wantErr bool
	}{
		{name: "valid", method: jwt.SigningMethodRS256, nonce: nonce},
		{name: "wrong nonce", method: jwt.SigningMethodRS256, nonce: "other", wantErr: true},
		{name: "empty expected nonce", method: jwt.SigningMethodRS256, nonce: "", wantErr: true},
		{name: "wrong tid", method: jwt.SigningMethodRS256, nonce: nonce, wantErr: true,
			mutate: func(c jwt.MapClaims) { c["tid"] = uuid.NewString() }},
		{name: "wrong aud", method: jwt.SigningMethodRS256, nonce: nonce, wantErr: true,
			mutate: func(c jwt.MapClaims) { c["aud"] = "someone-else" }},
		{name: "wrong iss", method: jwt.SigningMethodRS256, nonce: nonce, wantErr: true,
			mutate: func(c jwt.MapClaims) { c["iss"] = "https://login.microsoftonline.com/" + uuid.NewString() + "/v2.0" }},
		{name: "wrong alg", method: jwt.SigningMethodPS256, nonce: nonce, wantErr: true},
		{name: "expired", method: jwt.SigningMethodRS256, nonce: nonce, wantErr: true,
			mutate: func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() }},
		{name: "non-UUID oid", method: jwt.SigningMethodRS256, nonce: nonce, wantErr: true,
			mutate: func(c jwt.MapClaims) { c["oid"] = "not-a-uuid" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			claims := good()
			if tc.mutate != nil {
				tc.mutate(claims)
			}
			tok := jwt.NewWithClaims(tc.method, claims)
			tok.Header["kid"] = testKID
			raw, err := tok.SignedString(signKey)
			if err != nil {
				t.Fatal(err)
			}
			id, err := f.VerifyIDToken(context.Background(), raw, tc.nonce)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected rejection")
				}
				return
			}
			if err != nil {
				t.Fatalf("verify: %v", err)
			}
			if id.Role != "admin" || id.Email != "ada@example.com" || id.DisplayName != "Ada" {
				t.Fatalf("identity = %+v", id)
			}
		})
	}
}

func TestStartAndExchange(t *testing.T) {
	cred, _, _ := genCredential(t)
	signKey := genKey(t)
	var form url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("/keys", jwksHandler(&signKey.PublicKey))
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = r.PostForm
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": Endpoints(testTenant).IssuerURL, "aud": testClient, "tid": testTenant,
			"oid": uuid.NewString(), "nonce": "n1", "exp": time.Now().Add(time.Hour).Unix(),
		})
		tok.Header["kid"] = testKID
		raw, _ := tok.SignedString(signKey)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": raw})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	f := newTestFlow(t, srv, cred)

	req, err := f.Start()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(req.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	for k, want := range map[string]string{
		"response_type": "code", "client_id": testClient, "scope": "openid profile email",
		"response_mode": "query", "code_challenge_method": "S256", "state": req.State, "nonce": req.Nonce,
	} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, q.Get(k), want)
		}
	}
	if q.Get("code_challenge") == "" {
		t.Error("code_challenge missing")
	}

	id, err := f.Exchange(context.Background(), "the-code", req.Verifier, "n1")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if id.Role != "viewer" {
		t.Errorf("role = %q, want viewer", id.Role)
	}
	if form.Get("code_verifier") != req.Verifier || form.Get("code") != "the-code" {
		t.Errorf("form = %v", form)
	}
	if form.Get("client_assertion_type") != assertionType || form.Get("client_assertion") == "" {
		t.Errorf("client assertion missing: %v", form)
	}
	if form.Has("client_secret") {
		t.Error("client_secret must not be sent")
	}
}

func TestVerifyIDTokenStalledJWKSTimesOut(t *testing.T) {
	cred, _, _ := genCredential(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)

	ep := Endpoints(testTenant)
	ep.JWKSURL = srv.URL + "/keys"
	f, err := newFlow(Config{
		TenantID: testTenant, ClientID: testClient,
		RedirectURL: "https://tsio.example/api/v1/auth/entra/callback", Credential: cred,
	}, ep, &http.Client{Timeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}

	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": ep.IssuerURL, "aud": testClient, "exp": time.Now().Add(time.Hour).Unix(),
	})
	tok.Header["kid"] = testKID
	raw, err := tok.SignedString(genKey(t))
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	_, err = f.VerifyIDToken(context.Background(), raw, "n")
	if err == nil || !strings.Contains(err.Error(), "verify id_token") {
		t.Fatalf("err = %v, want verify id_token failure", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("verification took %s, want under 1s", elapsed)
	}
}

func TestParseCredentialExpiry(t *testing.T) {
	bundle := func(notBefore, notAfter time.Time, certKey, pemKey *rsa.PrivateKey) []byte {
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "tsio-test"}, NotBefore: notBefore, NotAfter: notAfter}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &certKey.PublicKey, certKey)
		if err != nil {
			t.Fatal(err)
		}
		return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
			pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(pemKey)})...)
	}
	key := genKey(t)
	now := time.Now()
	if _, err := ParseCredential(bundle(now.Add(-48*time.Hour), now.Add(-time.Hour), key, key)); !errors.Is(err, ErrCertificateExpired) {
		t.Fatalf("expired err = %v, want ErrCertificateExpired", err)
	}
	if _, err := ParseCredential(bundle(now.Add(-time.Hour), now.Add(time.Hour), key, genKey(t))); err == nil || errors.Is(err, ErrCertificateExpired) {
		t.Fatalf("mismatched err = %v, want non-expiry error", err)
	}
}
