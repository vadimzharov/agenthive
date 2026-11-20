package apiserver

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// testIdP is a local OIDC discovery + JWKS server with mutable keys.
type testIdP struct {
	srv  *httptest.Server
	mu   sync.Mutex
	keys []jose.JSONWebKey
	hits int // JWKS fetches
}

func newTestIdP(t *testing.T, keys ...jose.JSONWebKey) *testIdP {
	t.Helper()
	idp := &testIdP{keys: keys}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 idp.srv.URL,
			"jwks_uri":               idp.srv.URL + "/keys",
			"authorization_endpoint": idp.srv.URL + "/auth",
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		idp.mu.Lock()
		defer idp.mu.Unlock()
		idp.hits++
		pub := make([]jose.JSONWebKey, 0, len(idp.keys))
		for _, k := range idp.keys {
			pub = append(pub, k.Public())
		}
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: pub})
	})
	idp.srv = httptest.NewServer(mux)
	t.Cleanup(idp.srv.Close)
	return idp
}

func (idp *testIdP) setKeys(keys ...jose.JSONWebKey) {
	idp.mu.Lock()
	idp.keys = keys
	idp.mu.Unlock()
}

func (idp *testIdP) jwksHits() int {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	return idp.hits
}

func rsaKey(t *testing.T, kid string) jose.JSONWebKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return jose.JSONWebKey{Key: k, KeyID: kid, Algorithm: "RS256", Use: "sig"}
}

func ecKey(t *testing.T, kid string) jose.JSONWebKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return jose.JSONWebKey{Key: k, KeyID: kid, Algorithm: "ES256", Use: "sig"}
}

func signJWT(t *testing.T, key jose.JSONWebKey, alg jose.SignatureAlgorithm, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", key.KeyID))
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(claims)
	jws, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	s, err := jws.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// unsignedJWT builds header.payload.signature by hand (for alg:none / HS256 confusion).
func unsignedJWT(header, claims map[string]any, sig func(signingInput string) string) string {
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	in := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	return in + "." + sig(in)
}

func baseClaims(iss string) map[string]any {
	now := time.Now()
	return map[string]any{
		"iss": iss, "aud": "agenthive", "sub": "u1", "email": "Admin@Example.com",
		"name": "Ada", "groups": []string{"devs"},
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}
}

func newTestJWTAuth(t *testing.T, idp *testIdP, jwksURL string) *JWTAuthenticator {
	t.Helper()
	a, err := NewJWTAuthenticator(context.Background(), idp.srv.URL, jwksURL, "agenthive", "Authorization",
		ClaimConfig{Subject: "sub", Email: "email", Name: "name", Groups: "groups"},
		[]string{"ops"}, []string{"admin@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func authWith(a *JWTAuthenticator, tok string) (Identity, error) {
	r := httptest.NewRequest("GET", "/api/auth/me", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	return a.Auth(r)
}

func TestJWTAuthRealTokens(t *testing.T) {
	rk, ek := rsaKey(t, "rsa1"), ecKey(t, "ec1")
	idp := newTestIdP(t, rk, ek)
	iss := idp.srv.URL
	with := func(mod func(c map[string]any)) map[string]any {
		c := baseClaims(iss)
		mod(c)
		return c
	}
	cases := []struct {
		name    string
		tok     string
		wantErr bool
	}{
		{"RS256 valid", signJWT(t, rk, jose.RS256, baseClaims(iss)), false},
		{"ES256 valid", signJWT(t, ek, jose.ES256, baseClaims(iss)), false},
		{"wrong iss", signJWT(t, rk, jose.RS256, with(func(c map[string]any) { c["iss"] = "https://evil.example" })), true},
		{"wrong aud", signJWT(t, rk, jose.RS256, with(func(c map[string]any) { c["aud"] = "other" })), true},
		{"expired", signJWT(t, rk, jose.RS256, with(func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() })), true},
		// go-oidc allows 5 min of nbf skew (verify.go:276); 10 min is out.
		{"nbf in the future", signJWT(t, rk, jose.RS256, with(func(c map[string]any) { c["nbf"] = time.Now().Add(10 * time.Minute).Unix() })), true},
		{"empty sub", signJWT(t, rk, jose.RS256, with(func(c map[string]any) { delete(c, "sub") })), true},
		{"alg none", unsignedJWT(map[string]any{"alg": "none", "kid": "rsa1"}, baseClaims(iss), func(string) string { return "" }), true},
		{"HS256 keyed with the RSA public key", unsignedJWT(map[string]any{"alg": "HS256", "kid": "rsa1"}, baseClaims(iss), func(in string) string {
			der, _ := x509.MarshalPKIXPublicKey(rk.Public().Key)
			m := hmac.New(sha256.New, der)
			m.Write([]byte(in))
			return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
		}), true},
	}
	// Tampered payload: valid token with the claims segment swapped.
	good := signJWT(t, rk, jose.RS256, baseClaims(iss))
	parts := strings.Split(good, ".")
	evil, _ := json.Marshal(with(func(c map[string]any) { c["sub"] = "someone-else" }))
	cases = append(cases, struct {
		name    string
		tok     string
		wantErr bool
	}{"tampered payload", parts[0] + "." + base64.RawURLEncoding.EncodeToString(evil) + "." + parts[2], true})

	for _, jwksURL := range []string{"", iss + "/keys"} { // discovery path and explicit jwksURL
		a := newTestJWTAuth(t, idp, jwksURL)
		a.keySet.minInterval = 0 // rate limiting is tested separately
		for _, tc := range cases {
			id, err := authWith(a, tc.tok)
			if (err != nil) != tc.wantErr {
				t.Errorf("jwksURL=%q %s: err=%v, wantErr=%v", jwksURL, tc.name, err, tc.wantErr)
				continue
			}
			if tc.wantErr {
				continue
			}
			if id.Subject != "jwt:"+iss+"#u1" || id.Via != "jwt" || id.Role != "admin" || id.Email != "Admin@Example.com" {
				t.Errorf("jwksURL=%q %s: identity %+v", jwksURL, tc.name, id)
			}
		}
	}
}

func TestJWTAuthRoleFromGroups(t *testing.T) {
	rk := rsaKey(t, "rsa1")
	idp := newTestIdP(t, rk)
	a := newTestJWTAuth(t, idp, "")
	c := baseClaims(idp.srv.URL)
	c["email"] = "bob@example.com"
	if id, err := authWith(a, signJWT(t, rk, jose.RS256, c)); err != nil || id.Role != "user" {
		t.Fatalf("non-admin: role %q err %v, want user", id.Role, err)
	}
	c["groups"] = []string{"devs", "ops"}
	if id, err := authWith(a, signJWT(t, rk, jose.RS256, c)); err != nil || id.Role != "admin" {
		t.Fatalf("adminGroups member: role %q err %v, want admin", id.Role, err)
	}
}

func TestJWKSRotationAndRefetchRateLimit(t *testing.T) {
	old, rotated := rsaKey(t, "old"), rsaKey(t, "new")
	idp := newTestIdP(t, old)
	a := newTestJWTAuth(t, idp, "")
	iss := idp.srv.URL

	if _, err := authWith(a, signJWT(t, old, jose.RS256, baseClaims(iss))); err != nil {
		t.Fatalf("old key: %v", err)
	}
	if h := idp.jwksHits(); h != 1 {
		t.Fatalf("JWKS hits after first token = %d, want 1", h)
	}
	// Cached key: no further fetch.
	for i := 0; i < 5; i++ {
		authWith(a, signJWT(t, old, jose.RS256, baseClaims(iss)))
	}
	if h := idp.jwksHits(); h != 1 {
		t.Fatalf("JWKS hits with a cached key = %d, want 1", h)
	}

	// Forged tokens -- unknown kid, or a bad signature under the real kid --
	// within the interval must not reach the IdP.
	attacker := rsaKey(t, "old") // same kid, different key
	for i := 0; i < 20; i++ {
		if _, err := authWith(a, signJWT(t, attacker, jose.RS256, baseClaims(iss))); err == nil {
			t.Fatal("forged token accepted")
		}
		if _, err := authWith(a, signJWT(t, rsaKey(t, "rand"), jose.RS256, baseClaims(iss))); err == nil {
			t.Fatal("unknown-kid token accepted")
		}
	}
	if h := idp.jwksHits(); h != 1 {
		t.Fatalf("JWKS hits during a forged-token stream = %d, want 1 (rate-limited)", h)
	}
	// ... and legitimate users with the cached key are unaffected.
	if _, err := authWith(a, signJWT(t, old, jose.RS256, baseClaims(iss))); err != nil {
		t.Fatalf("cached key during forged stream: %v", err)
	}

	// Rotation: once the interval has passed, an unknown kid refetches once and is found.
	idp.setKeys(old, rotated)
	a.keySet.mu.Lock()
	a.keySet.lastFetch = time.Now().Add(-2 * jwksMinRefetchInterval)
	a.keySet.mu.Unlock()
	if _, err := authWith(a, signJWT(t, rotated, jose.RS256, baseClaims(iss))); err != nil {
		t.Fatalf("rotated key after refetch: %v", err)
	}
	if h := idp.jwksHits(); h != 2 {
		t.Fatalf("JWKS hits after rotation = %d, want 2", h)
	}
}

func TestJWTFailureReasons(t *testing.T) {
	rk := rsaKey(t, "rsa1")
	idp := newTestIdP(t, rk)
	a := newTestJWTAuth(t, idp, "")
	a.keySet.minInterval = 0
	iss := idp.srv.URL
	mk := func(mod func(c map[string]any)) string {
		c := baseClaims(iss)
		mod(c)
		return signJWT(t, rk, jose.RS256, c)
	}
	cases := map[string]string{
		"token_expired":         mk(func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }),
		"issuer_mismatch":       mk(func(c map[string]any) { c["iss"] = "https://evil.example" }),
		"audience_mismatch":     mk(func(c map[string]any) { c["aud"] = "other" }),
		"not_yet_valid":         mk(func(c map[string]any) { c["nbf"] = time.Now().Add(10 * time.Minute).Unix() }),
		"algorithm_not_allowed": unsignedJWT(map[string]any{"alg": "none"}, baseClaims(iss), func(string) string { return "" }),
		"signature_invalid":     signJWT(t, rsaKey(t, "rsa1"), jose.RS256, baseClaims(iss)),
	}
	for want, tok := range cases {
		_, err := a.verifier.Verify(context.Background(), tok)
		if err == nil {
			t.Fatalf("%s: verified", want)
		}
		if got := jwtFailureReason(err); got != want {
			t.Errorf("reason = %q, want %q (err: %v)", got, want, err)
		}
	}
}
