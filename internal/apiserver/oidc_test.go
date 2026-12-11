package apiserver

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

type fakeOIDCProvider struct {
	server        *httptest.Server
	key           *rsa.PrivateKey
	issuer        string
	claims        map[string]interface{}
	tokenNonce    string
	tokenAudience string
	tokenExpiry   time.Time
}

func newFakeOIDCProvider(t *testing.T) *fakeOIDCProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	provider := &fakeOIDCProvider{key: key, claims: map[string]interface{}{"sub": "user-1", "email": "alice@example.com", "email_verified": true, "name": "Alice", "groups": []interface{}{"users"}}}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	provider.server = server
	provider.issuer = server.URL
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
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
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &provider.key.PublicKey, KeyID: "test-key", Use: "sig", Algorithm: string(jose.RS256)}}})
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
		nonce, expiry, audience := provider.tokenNonce, provider.tokenExpiry, provider.tokenAudience
		if nonce == "" {
			nonce = "nonce-from-flow"
		}
		if expiry.IsZero() {
			expiry = time.Now().Add(time.Hour)
		}
		if audience == "" {
			audience = "agenthive"
		}
		token, err := provider.signToken(nonce, expiry, audience)
		if err != nil {
			http.Error(w, "sign failure", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"access_token": "access", "token_type": "Bearer", "expires_in": 3600, "id_token": token})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://localhost/callback?code=test-code&state="+url.QueryEscape(r.URL.Query().Get("state")), http.StatusFound)
	})
	t.Cleanup(server.Close)
	return provider
}

func (p *fakeOIDCProvider) signToken(nonce string, expiry time.Time, audience string) (string, error) {
	claims := map[string]interface{}{
		"iss":   p.issuer,
		"sub":   p.claims["sub"],
		"aud":   audience,
		"exp":   expiry.Unix(),
		"iat":   time.Now().Add(-time.Minute).Unix(),
		"nonce": nonce,
	}
	for key, value := range p.claims {
		claims[key] = value
	}
	claims["nonce"] = nonce
	claims["exp"] = expiry.Unix()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "test-key"))
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signed, err := signer.Sign(payload)
	if err != nil {
		return "", err
	}
	return signed.CompactSerialize()
}

func (p *fakeOIDCProvider) authenticator(t *testing.T, ttl time.Duration, allowedGroups, allowedDomains, adminGroups []string) *OIDCAuthenticator {
	t.Helper()
	if len(adminGroups) == 0 {
		adminGroups = []string{"admins"}
	}
	config := OIDCConfig{IssuerURL: p.issuer, ClientID: "agenthive", ClientSecret: "client-secret", RedirectURL: "http://localhost/api/auth/oidc/callback", SessionTTL: ttl, Claims: ClaimConfig{Subject: "sub", Email: "email", Name: "name", Groups: "groups"}, AllowedGroups: allowedGroups, AllowedEmailDomains: allowedDomains, AdminGroups: adminGroups, AdminUsers: []string{"break-glass@example.com"}}
	auth, err := NewOIDCAuthenticator(context.Background(), config, []byte("test-session-key-must-be-32-bytes!!"))
	if err != nil {
		t.Fatal(err)
	}
	return auth
}

func TestOIDCEndToEndLoginAndMe(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, []string{"users"}, nil, []string{"admins"})
	server := oidcTestServer(auth)

	login := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/login?return=%2Fagents", nil)
	loginRec := httptest.NewRecorder()
	server.ServeHTTP(loginRec, login)
	if loginRec.Code != http.StatusFound {
		t.Fatalf("login status = %d", loginRec.Code)
	}
	loginURL, err := url.Parse(loginRec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	query := loginURL.Query()
	if query.Get("code_challenge") == "" || query.Get("code_challenge_method") != "S256" || query.Get("state") == "" || query.Get("nonce") == "" {
		t.Fatalf("authorization URL is missing PKCE/state/nonce: %s", loginURL)
	}
	provider.tokenNonce = query.Get("nonce")
	stateCookie := loginRec.Result().Cookies()[0]
	if stateCookie.Name != oidcStateCookie || !stateCookie.HttpOnly || !stateCookie.Secure || stateCookie.Path != "/api/auth/oidc/callback" || stateCookie.SameSite != http.SameSiteLaxMode || stateCookie.MaxAge != int(oidcStateLifetime.Seconds()) {
		t.Fatalf("unexpected state cookie: %#v", stateCookie)
	}

	callback := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?code=test-code&state="+url.QueryEscape(query.Get("state")), nil)
	callback.AddCookie(stateCookie)
	callbackRec := httptest.NewRecorder()
	server.ServeHTTP(callbackRec, callback)
	if callbackRec.Code != http.StatusFound || callbackRec.Header().Get("Location") != "/agents" {
		t.Fatalf("callback status/location/body = %d %q %s", callbackRec.Code, callbackRec.Header().Get("Location"), callbackRec.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, cookie := range callbackRec.Result().Cookies() {
		if cookie.Name == "agenthive-session" {
			sessionCookie = cookie
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || !sessionCookie.Secure || sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.MaxAge != int(time.Hour.Seconds()) {
		t.Fatalf("missing protected session cookie: %#v", sessionCookie)
	}
	me := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	me.AddCookie(sessionCookie)
	meRec := httptest.NewRecorder()
	server.ServeHTTP(meRec, me)
	if meRec.Code != http.StatusOK || !strings.Contains(meRec.Body.String(), `"via":"oidc"`) || !strings.Contains(meRec.Body.String(), `"role":"user"`) {
		t.Fatalf("me status/body = %d %s", meRec.Code, meRec.Body.String())
	}
}

func TestOIDCProviderErrorRendersRetry(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, nil, nil, nil)
	rec := httptest.NewRecorder()
	auth.HandleCallback(rec, httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?error=access_denied", nil))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Try again") {
		t.Fatalf("provider error status/body = %d %s", rec.Code, rec.Body.String())
	}
}

func TestOIDCStateAndNonceMismatch(t *testing.T) {
	for _, test := range []struct {
		name  string
		state string
		nonce string
	}{
		{name: "state mismatch", state: "wrong", nonce: "nonce-from-flow"},
		{name: "nonce mismatch", state: "from-flow", nonce: "wrong"},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := newFakeOIDCProvider(t)
			auth := provider.authenticator(t, time.Hour, nil, nil, nil)
			flow := oidcState{State: "from-flow", Nonce: test.nonce, Verifier: "valid-verifier", Expiry: time.Now().Add(time.Minute).Unix()}
			cookieValue, err := auth.mintState(flow)
			if err != nil {
				t.Fatal(err)
			}
			cookie := &http.Cookie{Name: oidcStateCookie, Value: cookieValue}
			callback := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?code=test-code&state="+test.state, nil)
			callback.AddCookie(cookie)
			rec := httptest.NewRecorder()
			auth.HandleCallback(rec, callback)
			if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Try again") {
				t.Fatalf("callback status/body = %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestOIDCCallbackNoValidTokenRendersRetry(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, nil, nil, nil)
	flow := oidcState{State: "state", Nonce: "nonce-from-flow", Verifier: "verifier", Expiry: time.Now().Add(time.Minute).Unix()}
	stateCookie, err := auth.mintState(flow)
	if err != nil {
		t.Fatal(err)
	}
	provider.tokenAudience = "wrong-audience"
	callback := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?code=test-code&state=state", nil)
	callback.AddCookie(&http.Cookie{Name: oidcStateCookie, Value: stateCookie})
	rec := httptest.NewRecorder()
	auth.HandleCallback(rec, callback)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Try again") {
		t.Fatalf("callback status/body = %d %s", rec.Code, rec.Body.String())
	}
}

func TestOIDCRejectsWrongAudienceExpiredAndDisallowed(t *testing.T) {
	for _, test := range []struct {
		name     string
		audience string
		expiry   time.Time
		groups   []string
		allowed  []string
	}{
		{name: "wrong audience", audience: "other-client", expiry: time.Now().Add(time.Hour), groups: []string{"users"}, allowed: []string{"users"}},
		{name: "expired token", audience: "agenthive", expiry: time.Now().Add(-time.Hour), groups: []string{"users"}, allowed: []string{"users"}},
		{name: "not allowed", audience: "agenthive", expiry: time.Now().Add(time.Hour), groups: []string{"outsiders"}, allowed: []string{"users"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := newFakeOIDCProvider(t)
			provider.claims["groups"] = test.groups
			auth := provider.authenticator(t, time.Hour, test.allowed, nil, nil)
			provider.tokenNonce, provider.tokenExpiry, provider.tokenAudience = "wanted", test.expiry, test.audience
			flow := oidcState{State: "state", Nonce: "wanted", Verifier: "verifier", Expiry: time.Now().Add(time.Minute).Unix()}
			stateCookie, _ := auth.mintState(flow)
			callback := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?code=test-code&state=state", nil)
			callback.AddCookie(&http.Cookie{Name: oidcStateCookie, Value: stateCookie})
			rec := httptest.NewRecorder()
			auth.HandleCallback(rec, callback)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("callback status = %d, want unauthorized (%s)", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestOIDCAllowedVerifiedEmailDomainAndAdminGroup(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	provider.claims["groups"] = []interface{}{"admins"}
	auth := provider.authenticator(t, time.Hour, nil, []string{"EXAMPLE.COM"}, []string{"admins"})
	id, allowed := auth.identityFromClaims(provider.claims)
	if !allowed || id.Role != "admin" || id.Subject != "jwt:"+provider.issuer+"#user-1" {
		t.Fatalf("identity = %#v, allowed = %v", id, allowed)
	}
	provider.claims["groups"] = []interface{}{"users"}
	if _, allowed := auth.identityFromClaims(provider.claims); !allowed {
		t.Fatal("matching group should allow sign-in independently of email verification")
	}
}

func TestOIDCNestedGroupClaimMapping(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	provider.claims["realm_access"] = map[string]interface{}{"roles": []interface{}{"hive-admins"}}
	auth := provider.authenticator(t, time.Hour, []string{"hive-admins"}, nil, []string{"hive-admins"})
	auth.config.Claims.Groups = "realm_access.roles"
	id, allowed := auth.identityFromClaims(provider.claims)
	if !allowed || id.Role != "admin" || len(id.Groups) != 1 || id.Groups[0] != "hive-admins" {
		t.Fatalf("identity = %#v, allowed = %v", id, allowed)
	}
}

func TestOIDCSubjectMatchesProxyJWT(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, nil, nil, nil)
	id, allowed := auth.identityFromClaims(provider.claims)
	if !allowed {
		t.Fatal("identity was rejected")
	}
	proxy := &JWTAuthenticator{issuer: provider.issuer, claims: ClaimConfig{Subject: "sub", Email: "email", Name: "name", Groups: "groups"}}
	claimsData, _ := json.Marshal(provider.claims)
	var claims map[string]interface{}
	_ = json.Unmarshal(claimsData, &claims)
	proxyID := Identity{Subject: "jwt:" + proxy.issuer + "#" + getStringClaim(claims, proxy.claims.Subject)}

	if id.Subject != proxyID.Subject {
		t.Fatalf("OIDC subject %q != proxy subject %q", id.Subject, proxyID.Subject)
	}
}

func TestOIDCRejectsUnverifiedEmailDomain(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	provider.claims["email_verified"] = false
	auth := provider.authenticator(t, time.Hour, nil, []string{"example.com"}, nil)
	if _, allowed := auth.identityFromClaims(provider.claims); allowed {
		t.Fatal("unverified email domain should not allow sign-in")
	}
}

func TestOIDCProxyRoleCompatibilityForAPIKeys(t *testing.T) {
	issuer := "https://issuer.example.invalid"
	owner := "jwt:" + issuer + "#subject"
	if !ownerValidForMode(owner, AuthModeProxy, "jwt", issuer) {
		t.Fatal("proxy JWT owner should be valid in proxy mode")
	}
	if !ownerValidForMode(owner, AuthModeOIDC, "jwt", issuer) {
		t.Fatal("same issuer and subject should remain valid in OIDC mode")
	}
	if ownerValidForMode("jwt:https://other.example.invalid#subject", AuthModeOIDC, "jwt", issuer) {
		t.Fatal("OIDC mode should reject owners from another issuer")
	}
}

func TestOIDCSessionExpiryAndLogout(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Millisecond, nil, nil, nil)
	id, _ := auth.identityFromClaims(provider.claims)
	cookie, err := auth.mintSession(id)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := auth.verifySession(cookie); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("verifySession error = %v, want expired", err)
	}
	rec := httptest.NewRecorder()
	auth.HandleLogout(rec, httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil))
	if !strings.Contains(rec.Body.String(), provider.server.URL+"/logout") || len(rec.Result().Cookies()) == 0 || rec.Result().Cookies()[0].MaxAge != -1 {
		t.Fatalf("logout response = %s; cookies = %#v", rec.Body.String(), rec.Result().Cookies())
	}
}

func TestOIDCUnauthenticatedHTMLRedirectAndAPI401(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, nil, nil, nil)
	server := oidcTestServer(auth)
	page := httptest.NewRequest(http.MethodGet, "/agents", nil)
	page.Header.Set("Accept", "text/html")
	pageRec := httptest.NewRecorder()
	server.ServeHTTP(pageRec, page)
	if pageRec.Code != http.StatusFound || !strings.HasPrefix(pageRec.Header().Get("Location"), "/api/auth/oidc/login?return=") {
		t.Fatalf("page status/location = %d %q", pageRec.Code, pageRec.Header().Get("Location"))
	}
	api := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	api.Header.Set("Accept", "text/html")
	apiRec := httptest.NewRecorder()
	server.ServeHTTP(apiRec, api)
	if apiRec.Code != http.StatusUnauthorized {
		t.Fatalf("API status = %d, want unauthorized", apiRec.Code)
	}
}

func TestOIDCLoginReturnPathIsSameOrigin(t *testing.T) {
	if got := safeReturnPath("//attacker.example/path"); got != "" {
		t.Fatalf("external return path accepted: %q", got)
	}
	if got := safeReturnPath("/agents?tab=logs"); got != "/agents?tab=logs" {
		t.Fatalf("relative return path = %q", got)
	}
}

func oidcTestServer(auth *OIDCAuthenticator) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/oidc/login" {
			auth.HandleLogin(w, r)
			return
		}
		if r.URL.Path == "/api/auth/oidc/callback" {
			auth.HandleCallback(w, r)
			return
		}
		if r.URL.Path == "/api/auth/me" {
			id, err := auth.Auth(r)
			if err != nil {
				writeError(w, http.StatusUnauthorized, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"subject": id.Subject, "role": id.Role, "via": id.Via})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusUnauthorized, errors.New("unauthorized"))
			return
		}
		if r.Method == http.MethodGet && acceptsHTML(r) {
			target := "/api/auth/oidc/login"
			if value := safeReturnPath(r.URL.RequestURI()); value != "" {
				target += "?return=" + url.QueryEscape(value)
			}
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		http.NotFound(w, r)
	})
}
