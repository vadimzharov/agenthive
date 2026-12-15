package apiserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

func readAuditRecords(t *testing.T, data string) []AuditRecord {
	t.Helper()
	var records []AuditRecord
	for _, line := range strings.Split(strings.TrimSpace(data), "\n") {
		if line == "" {
			continue
		}
		var record AuditRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode audit line: %v", err)
		}
		records = append(records, record)
	}
	return records
}

func TestOIDCAuditCallbackOutcomesAndLogout(t *testing.T) {
	for _, test := range []struct{ name, reason string }{{"success", ""}, {"expired", "expired"}, {"provider_error", "provider_error"}, {"not_allowed", "not_allowed"}} {
		t.Run(test.name, func(t *testing.T) {
			provider := newFakeOIDCProvider(t)
			var output bytes.Buffer
			auth := provider.authenticator(t, time.Hour, func() []string {
				if test.name == "not_allowed" {
					return []string{"outsiders"}
				}
				return nil
			}(), nil, nil)
			auth.SetAuditLogger(NewAuditLogger(&output))
			const authorizationCode = "private-authorization-code"
			const state = "private-state-value"
			callback := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?code="+authorizationCode+"&state="+state, nil)
			if test.name == "success" {
				flow := oidcState{State: state, Nonce: "nonce-from-flow", Verifier: "verifier", Expiry: time.Now().Add(time.Minute).Unix()}
				cookie, err := auth.mintState(flow)
				if err != nil {
					t.Fatal(err)
				}
				callback.AddCookie(&http.Cookie{Name: oidcStateCookie, Value: cookie})
				provider.tokenNonce = flow.Nonce
			} else if test.name == "provider_error" {
				callback = httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?error=access_denied", nil)
			} else if test.name == "not_allowed" {
				flow := oidcState{State: state, Nonce: "nonce-from-flow", Verifier: "verifier", Expiry: time.Now().Add(time.Minute).Unix()}
				cookie, err := auth.mintState(flow)
				if err != nil {
					t.Fatal(err)
				}
				callback.AddCookie(&http.Cookie{Name: oidcStateCookie, Value: cookie})
				provider.tokenNonce = flow.Nonce
			}
			rec := httptest.NewRecorder()
			auth.HandleCallback(rec, callback)
			records := readAuditRecords(t, output.String())
			if len(records) != 1 {
				t.Fatalf("got %d audit records: %s", len(records), output.String())
			}
			got := records[0]
			if got.Action != "GET /api/auth/oidc/callback" || got.Status != http.StatusFound || got.Reason != test.reason {
				t.Fatalf("audit record = %#v", got)
			}
			if test.name == "success" {
				if got.Actor.Subject != "jwt:"+provider.issuer+"#user-1" || got.Actor.Role != "user" || got.Actor.Via != "oidc" || got.Target.Kind != "user" || got.Target.Name != got.Actor.Subject {
					t.Fatalf("success audit record = %#v", got)
				}
				var sessionValue string
				for _, cookie := range rec.Result().Cookies() {
					if cookie.Name == "agenthive-session" {
						sessionValue = cookie.Value
					}
				}
				logout := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
				logout.AddCookie(&http.Cookie{Name: "agenthive-session", Value: sessionValue})
				auth.HandleLogout(httptest.NewRecorder(), logout)
				if strings.Contains(output.String(), authorizationCode) || strings.Contains(output.String(), state) || strings.Contains(output.String(), sessionValue) {
					t.Fatalf("audit output leaked authorization data: %s", output.String())
				}
			}
		})
	}
}

func TestOIDCAuditLogoutDispatchInOIDCAndLocalOIDCModes(t *testing.T) {
	for _, localSession := range []bool{false, true} {
		t.Run(map[bool]string{false: "oidc-only", true: "local-plus-oidc-local-logout"}[localSession], func(t *testing.T) {
			provider := newFakeOIDCProvider(t)
			auth := provider.authenticator(t, time.Hour, nil, nil, nil)
			var output bytes.Buffer
			testServer := newTestServer(t)
			testServer.auditLogger = NewAuditLogger(&output)
			testServer.routes()
			testServer.SetOIDCAuth(auth)
			if localSession {
				local := NewLocalAuthenticator(testServer.k8s, testNS, "users", nil, auth.sessionKey, testServer.auditLogger)
				testServer.SetLocalAuth(local)
				testServer.SetOIDCAuth(auth)
			}
			id, _ := auth.identityFromClaims(provider.claims)
			cookieValue, err := auth.mintSession(id)
			if err != nil {
				t.Fatal(err)
			}
			if localSession {
				cookieValue = mintSession("alice", "", auth.sessionKey)
			}
			request := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
			request.AddCookie(&http.Cookie{Name: "agenthive-session", Value: cookieValue})
			rec := httptest.NewRecorder()
			testServer.Handler().ServeHTTP(rec, request)
			records := readAuditRecords(t, output.String())
			if len(records) != 1 {
				t.Fatalf("got %d audit records: %s", len(records), output.String())
			}
			if records[0].Action != "POST /api/auth/logout" || records[0].Status != http.StatusOK && !localSession || localSession && records[0].Status != http.StatusNoContent {
				t.Fatalf("logout audit record = %#v", records[0])
			}
			if !localSession && (records[0].Actor.Subject != id.Subject || records[0].Actor.Via != "oidc") {
				t.Fatalf("OIDC logout audit record = %#v", records[0])
			}
		})
	}
}

type fakeOIDCProvider struct {
	server        *httptest.Server
	key           *rsa.PrivateKey
	issuer        string
	claims        map[string]interface{}
	tokenNonce    string
	tokenAudience string
	tokenExpiry   time.Time
	discoveryUp   atomic.Bool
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
	waitForOIDCDiscovery(t, auth)
	return auth
}

func TestOIDCAdminMappingRequiredUnlessLocalAccountsEnabled(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	config := OIDCConfig{IssuerURL: provider.issuer, ClientID: "agenthive", ClientSecret: "client-secret", RedirectURL: "http://localhost/api/auth/oidc/callback"}
	if _, err := NewOIDCAuthenticator(context.Background(), config, []byte("test-session-key-must-be-32-bytes!!")); err == nil || !strings.Contains(err.Error(), "adminGroups or auth.oidc.adminUsers") {
		t.Fatalf("without admin mapping, err = %v; want validation error", err)
	}
	config.LocalAccountsEnabled = true
	if _, err := NewOIDCAuthenticator(context.Background(), config, []byte("test-session-key-must-be-32-bytes!!")); err != nil {
		t.Fatalf("with local accounts enabled, err = %v; want nil", err)
	}
}

func waitForOIDCDiscovery(t *testing.T, auth *OIDCAuthenticator) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, _, ready := auth.discoverySnapshot(); ready {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("OIDC discovery did not complete")
}

func TestOIDCDiscoveryRetriesWithoutBlockingStartup(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	provider.discoveryUp.Store(false)
	config := OIDCConfig{IssuerURL: provider.issuer, ClientID: "agenthive", ClientSecret: "client-secret", RedirectURL: "http://localhost/api/auth/oidc/callback", SessionTTL: time.Hour, AdminUsers: []string{"admin@example.com"}}
	auth, err := NewOIDCAuthenticator(context.Background(), config, []byte("test-session-key-must-be-32-bytes!!"))
	if err != nil {
		t.Fatalf("startup should not depend on provider availability: %v", err)
	}
	var auditOutput bytes.Buffer
	auth.SetAuditLogger(NewAuditLogger(&auditOutput))
	login := httptest.NewRecorder()
	auth.HandleLogin(login, httptest.NewRequest(http.MethodGet, "/api/auth/oidc/login", nil))
	if login.Code != http.StatusFound || login.Header().Get("Location") != "/?signin_error=unavailable" {
		t.Fatalf("unavailable login redirect = %d %q", login.Code, login.Header().Get("Location"))
	}
	loginRecords := readAuditRecords(t, auditOutput.String())
	if len(loginRecords) != 1 || loginRecords[0].Action != "GET /api/auth/oidc/login" || loginRecords[0].Reason != "unavailable" || loginRecords[0].Status != http.StatusFound {
		t.Fatalf("unavailable login audit = %#v", loginRecords)
	}
	provider.discoveryUp.Store(true)
	waitForOIDCDiscovery(t, auth)
	login = httptest.NewRecorder()
	auth.HandleLogin(login, httptest.NewRequest(http.MethodGet, "/api/auth/oidc/login", nil))
	if login.Code != http.StatusFound {
		t.Fatalf("login after discovery status = %d, want redirect", login.Code)
	}
	if got := len(readAuditRecords(t, auditOutput.String())); got != 1 {
		t.Fatalf("normal provider redirect wrote an audit record; got %d", got)
	}
}

func TestOIDCEndToEndLoginAndMe(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, []string{"users"}, nil, []string{"admins"})
	server := oidcHTTPServer(t, auth)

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

func TestOIDCSessionMissingGroupsAndEmailRejectedWhenRestricted(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, []string{"engineering"}, []string{"trusted.example"}, nil)
	delete(provider.claims, "groups")
	provider.claims["email_verified"] = true
	provider.claims["email"] = "person@untrusted.example"
	if _, allowed := auth.identityFromClaims(provider.claims); allowed {
		t.Fatal("identity without an allowed group or email domain was accepted")
	}
}

func TestOIDCCallbackProviderErrorRedirectsWithFixedCode(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, nil, nil, nil)
	rec := httptest.NewRecorder()
	auth.HandleCallback(rec, httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?error=access_denied", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?signin_error=provider_error" {
		t.Fatalf("provider error redirect = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	malicious := httptest.NewRecorder()
	auth.HandleCallback(malicious, httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?error=%3Cscript%3E&error_description=%3Cscript%3E", nil))
	if malicious.Code != http.StatusFound || malicious.Header().Get("Location") != "/?signin_error=provider_error" || strings.Contains(malicious.Header().Get("Location"), "script") {
		t.Fatalf("provider details were exposed: %d %q", malicious.Code, malicious.Header().Get("Location"))
	}
	if strings.Contains(malicious.Body.String(), "script") {
		t.Fatalf("provider details appeared in body: %s", malicious.Body.String())
	}
}

func TestOIDCCallbackExpiredRedirectCode(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, nil, nil, nil)
	rec := httptest.NewRecorder()
	auth.HandleCallback(rec, httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?signin_error=expired" {
		t.Fatalf("missing state redirect = %d %q", rec.Code, rec.Header().Get("Location"))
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
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?signin_error=expired" {
				t.Fatalf("callback redirect = %d %q", rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}

func TestOIDCCallbackNoValidTokenRedirectsWithGenericCode(t *testing.T) {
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
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?signin_error=failed" {
		t.Fatalf("callback redirect = %d %q", rec.Code, rec.Header().Get("Location"))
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
			want := "/?signin_error=failed"
			if test.name == "not allowed" {
				want = "/?signin_error=not_allowed"
			}
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
				t.Fatalf("callback redirect = %d %q, want %q", rec.Code, rec.Header().Get("Location"), want)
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

func TestOIDCAdminUsersRequiresVerifiedEmail(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	provider.claims["groups"] = []interface{}{"users"}
	auth := provider.authenticator(t, time.Hour, nil, nil, nil)
	auth.config.AdminGroups = nil
	auth.config.AdminUsers = []string{"alice@example.com"}

	for _, test := range []struct {
		name     string
		verified interface{}
		present  bool
		wantRole string
	}{
		{name: "verified email", verified: true, present: true, wantRole: "admin"},
		{name: "unverified email", verified: false, present: true, wantRole: "user"},
		{name: "missing verification claim", wantRole: "user"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.present {
				provider.claims["email_verified"] = test.verified
			} else {
				delete(provider.claims, "email_verified")
			}
			id, allowed := auth.identityFromClaims(provider.claims)
			if !allowed || id.Role != test.wantRole {
				t.Fatalf("identity = %#v, allowed = %v; want role %q", id, allowed, test.wantRole)
			}
		})
	}

	provider.claims["email_verified"] = false
	auth.config.AdminUsers = []string{"user-1"}
	id, allowed := auth.identityFromClaims(provider.claims)
	if !allowed || id.Role != "admin" {
		t.Fatalf("subject match identity = %#v, allowed = %v; want admin", id, allowed)
	}
}

func TestOIDCSessionPreservesVerifiedEmail(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, nil, nil, nil)
	id, allowed := auth.identityFromClaims(provider.claims)
	if !allowed || !id.EmailVerified {
		t.Fatalf("identity = %#v, allowed = %v; expected verified email", id, allowed)
	}
	cookie, err := auth.mintSession(id)
	if err != nil {
		t.Fatal(err)
	}
	session, err := auth.verifySession(cookie)
	if err != nil || !session.EmailVerified {
		t.Fatalf("session = %#v, err = %v; expected verified email", session, err)
	}

	// Sessions minted before the marker existed decode safely as unverified.
	legacyPayload := []byte(fmt.Sprintf(`{"s":%q,"m":%q,"r":"user","v":"oidc","e":%d}`, "jwt:"+provider.issuer+"#user-1", "alice@example.com", time.Now().Add(time.Hour).Unix()))
	legacyCookie := signSessionPayload(legacyPayload, auth.sessionKey)
	legacySession, err := auth.verifySession(legacyCookie)
	if err != nil || legacySession.EmailVerified {
		t.Fatalf("legacy session = %#v, err = %v; expected unverified email", legacySession, err)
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
	proxyID, err := proxy.identityFromClaims(provider.claims)
	if err != nil {
		t.Fatal(err)
	}

	if id.Subject != proxyID.Subject {
		t.Fatalf("OIDC subject %q != proxy subject %q", id.Subject, proxyID.Subject)
	}
}

func TestOIDCRejectsUnverifiedEmailDomain(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, nil, []string{"example.com"}, nil)
	for _, verified := range []interface{}{false, nil} {
		if verified == nil {
			delete(provider.claims, "email_verified")
		} else {
			provider.claims["email_verified"] = verified
		}
		if _, allowed := auth.identityFromClaims(provider.claims); allowed {
			t.Fatalf("email_verified=%v should not allow sign-in", verified)
		}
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
	logoutRequest := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logoutRequest.AddCookie(&http.Cookie{Name: oidcIDTokenCookie, Value: "raw-id-token"})
	auth.HandleLogout(rec, logoutRequest)
	var logout struct {
		LogoutURL string `json:"logoutURL"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &logout); err != nil {
		t.Fatal(err)
	}
	parsedLogout, err := url.Parse(logout.LogoutURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsedLogout.Query().Get("id_token_hint") != "raw-id-token" || parsedLogout.Query().Get("client_id") != "agenthive" || parsedLogout.Query().Get("post_logout_redirect_uri") != "http://localhost/" {
		t.Fatalf("logout query = %v", parsedLogout.Query())
	}
	cookies := rec.Result().Cookies()
	cleared := map[string]bool{}
	for _, cookie := range cookies {
		if cookie.MaxAge == -1 {
			cleared[cookie.Name+"|"+cookie.Path] = true
		}
	}
	if !cleared["agenthive-session|/"] || !cleared[oidcIDTokenCookie+"|/api/auth/logout"] {
		t.Fatalf("logout response = %s; cookies = %#v", rec.Body.String(), rec.Result().Cookies())
	}
	noHint := httptest.NewRecorder()
	auth.HandleLogout(noHint, httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil))
	var noHintResponse struct {
		LogoutURL string `json:"logoutURL"`
	}
	if err := json.Unmarshal(noHint.Body.Bytes(), &noHintResponse); err != nil {
		t.Fatal(err)
	}
	noHintURL, err := url.Parse(noHintResponse.LogoutURL)
	if err != nil {
		t.Fatal(err)
	}
	if noHintURL.Query().Has("id_token_hint") {
		t.Fatalf("logout URL unexpectedly has id_token_hint: %s", noHintResponse.LogoutURL)
	}
}

func TestOIDCCallbackStoresIDTokenCookieWithinSizeLimit(t *testing.T) {
	for _, oversized := range []bool{false, true} {
		t.Run(map[bool]string{false: "normal", true: "oversized"}[oversized], func(t *testing.T) {
			provider := newFakeOIDCProvider(t)
			if oversized {
				provider.claims["padding"] = strings.Repeat("x", 4000)
			}
			auth := provider.authenticator(t, time.Hour, nil, nil, nil)
			flow := oidcState{State: "callback-state", Nonce: "nonce-from-flow", Verifier: "verifier", Expiry: time.Now().Add(time.Minute).Unix()}
			state, err := auth.mintState(flow)
			if err != nil {
				t.Fatal(err)
			}
			callback := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?code=test-code&state=callback-state", nil)
			callback.AddCookie(&http.Cookie{Name: oidcStateCookie, Value: state})
			rec := httptest.NewRecorder()
			auth.HandleCallback(rec, callback)
			if rec.Code != http.StatusFound {
				t.Fatalf("callback status = %d, body = %s", rec.Code, rec.Body.String())
			}
			var idTokenCookie *http.Cookie
			for _, cookie := range rec.Result().Cookies() {
				if cookie.Name == oidcIDTokenCookie {
					idTokenCookie = cookie
				}
			}
			if oversized {
				if idTokenCookie != nil {
					t.Fatalf("oversized ID token set logout cookie of %d bytes", len(idTokenCookie.Value))
				}
				return
			}
			if idTokenCookie == nil {
				t.Fatal("successful callback did not set ID token cookie")
			}
			if idTokenCookie.Path != "/api/auth/logout" || idTokenCookie.MaxAge != int(time.Hour.Seconds()) || !idTokenCookie.HttpOnly || !idTokenCookie.Secure || idTokenCookie.SameSite != http.SameSiteLaxMode {
				t.Fatalf("ID token cookie attributes = %#v", idTokenCookie)
			}
		})
	}
}

func TestOIDCUnauthenticatedHTMLServesSignInAppAndAPI401(t *testing.T) {
	provider := newFakeOIDCProvider(t)
	auth := provider.authenticator(t, time.Hour, nil, nil, nil)
	server := newTestServer(t).Server
	server.routes()
	server.SetOIDCAuth(auth)
	server.webDir = t.TempDir()
	if err := os.WriteFile(server.webDir+"/index.html", []byte("AgentHive sign-in app"), 0644); err != nil {
		t.Fatal(err)
	}
	page := httptest.NewRequest(http.MethodGet, "/agents", nil)
	page.Header.Set("Accept", "text/html")
	pageRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(pageRec, page)
	if pageRec.Code != http.StatusOK || !strings.Contains(pageRec.Body.String(), "AgentHive sign-in app") {
		t.Fatalf("page status/body = %d %q", pageRec.Code, pageRec.Body.String())
	}
	api := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	api.Header.Set("Accept", "text/html")
	apiRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(apiRec, api)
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

func oidcHTTPServer(t *testing.T, auth *OIDCAuthenticator) http.Handler {
	t.Helper()
	server := newTestServer(t).Server
	server.routes()
	server.SetOIDCAuth(auth)
	return server.Handler()
}
