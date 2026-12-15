package apiserver

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

func parsePEMCert(b []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("no PEM block found")
	}
	return x509.ParseCertificate(block.Bytes)
}

// generateLeafCertWithIP creates a leaf certificate signed by the given CA,
// with the given IP address in the SAN.
func generateLeafCertWithIP(t *testing.T, caCert *x509.Certificate, caKey *rsa.PrivateKey, ip net.IP) (*x509.Certificate, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{Organization: []string{"Test Server"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{ip},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, caCert, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

func signTokenWithKey(key *rsa.PrivateKey, issuer, nonce string, expiry time.Time, audience string, claims map[string]interface{}) (string, error) {
	tokenClaims := map[string]interface{}{
		"iss":   issuer,
		"sub":   claims["sub"],
		"aud":   audience,
		"exp":   expiry.Unix(),
		"iat":   time.Now().Add(-time.Minute).Unix(),
		"nonce": nonce,
	}
	for k, v := range claims {
		tokenClaims[k] = v
	}
	tokenClaims["nonce"] = nonce
	tokenClaims["exp"] = expiry.Unix()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "test-key"))
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(tokenClaims)
	if err != nil {
		return "", err
	}
	signed, err := signer.Sign(payload)
	if err != nil {
		return "", err
	}
	result, err := signed.CompactSerialize()
	if err != nil {
		return "", err
	}
	return result, nil
}

// newFakeOIDCProviderWithTLS creates an OIDC provider on a TLS server signed by a test CA.
// The server's certificate is signed by a private CA not in the system trust store.
func newFakeOIDCProviderWithTLS(t *testing.T) (*fakeOIDCProvider, []byte) {
	t.Helper()
	caPEM, caKey := generateCACert(t)
	caCert, err := parsePEMCert(caPEM)
	if err != nil {
		t.Fatal(err)
	}

	provider := &fakeOIDCProvider{claims: map[string]interface{}{"sub": "user-1", "email": "alice@example.com", "email_verified": true, "name": "Alice", "groups": []interface{}{"users"}}}
	mux := http.NewServeMux()

	// Generate a leaf cert for 127.0.0.1 (the loopback address httptest uses).
	leafCert, leafKey := generateLeafCertWithIP(t, caCert, caKey, net.IP{127, 0, 0, 1})

	cert, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafCert.Raw}),
		pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(leafKey)}),
	)
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewUnstartedServer(mux)
	server.TLS = &tls.Config{
		Certificates: []tls.Certificate{cert},
	}
	server.StartTLS()

	provider.server = server
	provider.issuer = server.URL
	provider.discoveryUp.Store(true)

	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		if !provider.discoveryUp.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"issuer":                                provider.issuer,
			"authorization_endpoint":                provider.server.URL + "/authorize",
			"token_endpoint":                        provider.server.URL + "/token",
			"jwks_uri":                              provider.server.URL + "/jwks",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"end_session_endpoint":                  provider.server.URL + "/logout",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &leafKey.PublicKey, KeyID: "test-key", Use: "sig", Algorithm: string(jose.RS256)}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.Form.Get("code_verifier") == "" {
			http.Error(w, "missing verifier", http.StatusBadRequest)
			return
		}
		nonce := provider.tokenNonce
		expiry := provider.tokenExpiry
		audience := provider.tokenAudience
		if nonce == "" {
			nonce = "nonce-from-flow"
		}
		if expiry.IsZero() {
			expiry = time.Now().Add(time.Hour)
		}
		if audience == "" {
			audience = "agenthive"
		}
		token, err := signTokenWithKey(leafKey, provider.issuer, nonce, expiry, audience, provider.claims)
		if err != nil {
			http.Error(w, "sign failure", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"access_token": "access", "token_type": "Bearer", "expires_in": 3600, "id_token": token})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://localhost/callback?code=test-code&state="+r.URL.Query().Get("state"), http.StatusFound)
	})

	t.Cleanup(server.Close)
	return provider, caPEM
}

// TestOIDCDiscoveryWithCABundle verifies that discovery succeeds with a CA bundle
// and fails without one when the issuer uses a private CA.
func TestOIDCDiscoveryWithCABundle(t *testing.T) {
	provider, caPEM := newFakeOIDCProviderWithTLS(t)

	// Write CA bundle to a temp file.
	tmp := filepath.Join(t.TempDir(), "ca-bundle.pem")
	if err := os.WriteFile(tmp, caPEM, 0644); err != nil {
		t.Fatal(err)
	}

	// With CA bundle: discovery should succeed.
	config := OIDCConfig{
		IssuerURL:    provider.issuer,
		ClientID:     "agenthive",
		ClientSecret: "client-secret",
		RedirectURL:  "https://agenthive.example.com/api/auth/oidc/callback",
		AdminUsers:   []string{"admin@example.com"},
		CABundleFile: tmp,
	}
	auth, err := NewOIDCAuthenticator(context.Background(), config, []byte("test-session-key-must-be-32-bytes!!"))
	if err != nil {
		t.Fatalf("NewOIDCAuthenticator with CA bundle: %v", err)
	}
	waitForOIDCDiscovery(t, auth)

	// Without CA bundle: discovery should fail (cert signed by private CA).
	config2 := OIDCConfig{
		IssuerURL:    provider.issuer,
		ClientID:     "agenthive",
		ClientSecret: "client-secret",
		RedirectURL:  "https://agenthive.example.com/api/auth/oidc/callback",
		AdminUsers:   []string{"admin@example.com"},
	}
	auth2, err := NewOIDCAuthenticator(context.Background(), config2, []byte("test-session-key-must-be-32-bytes!!"))
	if err != nil {
		t.Fatalf("NewOIDCAuthenticator without CA bundle: %v", err)
	}
	// Discovery should fail. Wait briefly and check it hasn't completed.
	time.Sleep(500 * time.Millisecond)
	if _, _, _, ready := auth2.discoverySnapshot(); ready {
		t.Fatal("discovery should not succeed without CA bundle for a private CA issuer")
	}
}

// TestOIDCDiscoveryWithCABundleNoBundleSucceedsWithSystemRoots verifies that
// when CABundleFile is empty, discovery works with system roots (the existing
// fakeOIDCProvider uses httptest.NewServer which uses the default cert).
func TestOIDCDiscoveryWithCABundleNoBundleSucceedsWithSystemRoots(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	config := OIDCConfig{
		IssuerURL:    provider.issuer,
		ClientID:     "agenthive",
		ClientSecret: "client-secret",
		RedirectURL:  "http://localhost/api/auth/oidc/callback",
		AdminUsers:   []string{"admin@example.com"},
	}
	auth, err := NewOIDCAuthenticator(context.Background(), config, []byte("test-session-key-must-be-32-bytes!!"))
	if err != nil {
		t.Fatalf("NewOIDCAuthenticator without CA bundle: %v", err)
	}
	waitForOIDCDiscovery(t, auth)
}
