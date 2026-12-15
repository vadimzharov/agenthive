package apiserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	oidcStateCookie   = "agenthive-oidc-state"
	oidcIDTokenCookie = "agenthive-oidc-idt"
	oidcStateLifetime = 10 * time.Minute
)

type OIDCConfig struct {
	LocalAccountsEnabled bool
	DisplayName          string
	IssuerURL            string
	ClientID             string
	ClientSecret         string
	RedirectURL          string
	Scopes               []string
	SessionTTL           time.Duration
	Claims               ClaimConfig
	AdminGroups          []string
	AdminUsers           []string
	AllowedGroups        []string
	AllowedEmailDomains  []string
	CABundleFile         string
}

type OIDCAuthenticator struct {
	config         OIDCConfig
	oauth          oauth2.Config
	verifier       *oidc.IDTokenVerifier
	endSessionURL  string
	audit          *AuditLogger
	sessionKey     []byte
	discoveryMu    sync.RWMutex
	discoveryReady bool
	httpClient     *http.Client
}

type oidcState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Return   string `json:"r,omitempty"`
	Expiry   int64  `json:"e"`
}

func isLocalHostname(host string) bool {
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func buildOIDCClient(bundleFile string) (*http.Client, error) {
	if bundleFile == "" {
		return nil, nil
	}
	data, err := os.ReadFile(bundleFile)
	if err != nil {
		return nil, fmt.Errorf("reading OIDC CA bundle %s: %w", bundleFile, err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("OIDC CA bundle %s contains no PEM certificates", bundleFile)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: pool}
	return &http.Client{Transport: transport}, nil
}

func NewOIDCAuthenticator(ctx context.Context, config OIDCConfig, sessionKey []byte) (*OIDCAuthenticator, error) {
	if config.IssuerURL == "" || config.ClientID == "" || config.ClientSecret == "" || config.RedirectURL == "" {
		return nil, errors.New("oidc issuer URL, client ID, client secret and redirect URL are required")
	}
	issuer, err := url.Parse(config.IssuerURL)
	if err != nil || !issuer.IsAbs() || issuer.Host == "" || (issuer.Scheme != "https" && !isLocalHostname(issuer.Hostname())) {
		return nil, errors.New("OIDC issuer URL must be HTTPS (HTTP is allowed only for localhost)")
	}
	redirect, err := url.Parse(config.RedirectURL)
	if err != nil || !redirect.IsAbs() || redirect.Host == "" || (redirect.Scheme != "https" && !isLocalHostname(redirect.Hostname())) {
		return nil, errors.New("OIDC redirect URL must be HTTPS (HTTP is allowed only for localhost)")
	}
	if config.SessionTTL <= 0 {
		config.SessionTTL = 12 * time.Hour
	}
	if len(config.Scopes) == 0 {
		config.Scopes = []string{oidc.ScopeOpenID, "email", "profile"}
	}
	if config.Claims.Subject == "" {
		config.Claims.Subject = "sub"
	}
	if config.Claims.Email == "" {
		config.Claims.Email = "email"
	}
	if config.Claims.Name == "" {
		config.Claims.Name = "name"
	}
	if config.Claims.Groups == "" {
		config.Claims.Groups = "groups"
	}
	if !config.LocalAccountsEnabled && len(config.AdminGroups) == 0 && len(config.AdminUsers) == 0 {
		return nil, errors.New("auth.oidc.adminGroups or auth.oidc.adminUsers must contain at least one administrator")
	}
	httpClient, err := buildOIDCClient(config.CABundleFile)
	if err != nil {
		return nil, err
	}
	auth := &OIDCAuthenticator{
		config: config,
		oauth: oauth2.Config{
			ClientID:     config.ClientID,
			ClientSecret: config.ClientSecret,
			RedirectURL:  config.RedirectURL,
			Scopes:       config.Scopes,
		},
		sessionKey: sessionKey,
		httpClient: httpClient,
	}
	go auth.discoverWithBackoff(ctx)
	return auth, nil
}

func (a *OIDCAuthenticator) discoverWithBackoff(ctx context.Context) {
	backoff := time.Second
	for {
		if err := a.discover(ctx); err == nil {
			return
		} else {
			log.Printf("oidc: discovery failed: %v", err)
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < time.Minute {
			backoff *= 2
			if backoff > time.Minute {
				backoff = time.Minute
			}
		}
	}
}

func (a *OIDCAuthenticator) discover(ctx context.Context) error {
	ctx2 := ctx
	if a.httpClient != nil {
		ctx2 = oidc.ClientContext(ctx, a.httpClient)
	}
	provider, err := oidc.NewProvider(ctx2, a.config.IssuerURL)
	if err != nil {
		return fmt.Errorf("OIDC discovery failed: %w", err)
	}
	var metadata struct {
		EndSessionEndpoint string `json:"end_session_endpoint"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return fmt.Errorf("reading OIDC provider metadata: %w", err)
	}
	a.discoveryMu.Lock()
	a.oauth.Endpoint = provider.Endpoint()
	a.verifier = provider.Verifier(&oidc.Config{ClientID: a.config.ClientID})
	a.endSessionURL = metadata.EndSessionEndpoint
	a.discoveryReady = true
	a.discoveryMu.Unlock()
	return nil
}

func (a *OIDCAuthenticator) discoverySnapshot() (oauth2.Config, *oidc.IDTokenVerifier, string, bool) {
	a.discoveryMu.RLock()
	defer a.discoveryMu.RUnlock()
	return a.oauth, a.verifier, a.endSessionURL, a.discoveryReady
}

func (a *OIDCAuthenticator) Auth(r *http.Request) (Identity, error) {
	cookie, err := r.Cookie("agenthive-session")
	if err != nil {
		return Identity{}, ErrNotApplicable
	}
	if sessionType(cookie.Value, a.sessionKey) == "local" {
		return Identity{}, errors.New("session belongs to another sign-in method")
	}
	return a.verifySession(cookie.Value)
}

// SetAuditLogger enables audit records for OIDC sign-in and sign-out.
func (a *OIDCAuthenticator) SetAuditLogger(audit *AuditLogger) { a.audit = audit }

func (a *OIDCAuthenticator) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if _, _, _, ready := a.discoverySnapshot(); !ready {
		a.callbackErrorCode(w, r, "unavailable", "The identity provider can't be reached right now.", "", "", "")
		return
	}
	state, err := randomURLToken(32)
	if err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}
	nonce, err := randomURLToken(32)
	if err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}
	verifier := oauth2.GenerateVerifier()
	flow := oidcState{State: state, Nonce: nonce, Verifier: verifier, Return: safeReturnPath(r.URL.Query().Get("return")), Expiry: time.Now().Add(oidcStateLifetime).Unix()}
	value, err := a.mintState(flow)
	if err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oidcStateCookie, Value: value, Path: "/api/auth/oidc/callback", MaxAge: int(oidcStateLifetime.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	url := a.oauth.AuthCodeURL(state, oauth2.AccessTypeOnline, oauth2.SetAuthURLParam("nonce", nonce), oauth2.S256ChallengeOption(verifier))
	http.Redirect(w, r, url, http.StatusFound)
}

func (a *OIDCAuthenticator) HandleCallback(w http.ResponseWriter, r *http.Request) {
	clearOIDCStateCookie(w)
	oauth, verifier, _, ready := a.discoverySnapshot()
	if !ready {
		a.callbackErrorCode(w, r, "unavailable", "The identity provider can't be reached right now.", "", "", "")
		return
	}
	if providerErr := r.URL.Query().Get("error"); providerErr != "" {
		providerDescription := r.URL.Query().Get("error_description")
		reason := "The identity provider could not sign you in."
		if providerDescription != "" {
			reason += " " + providerDescription
		}
		a.callbackErrorCode(w, r, "provider_error", reason, providerErr, providerDescription, "")
		return
	}
	stateCookie, err := r.Cookie(oidcStateCookie)
	if err != nil {
		a.callbackErrorCode(w, r, "expired", "Sign-in expired or could not be verified.", "", "", "")
		return
	}
	flow, err := a.verifyState(stateCookie.Value)
	if err != nil || subtle.ConstantTimeCompare([]byte(flow.State), []byte(r.URL.Query().Get("state"))) != 1 {
		a.callbackErrorCode(w, r, "expired", "Sign-in expired or could not be verified.", "", "", "")
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		a.callbackErrorCode(w, r, "failed", "The identity provider did not return an authorization code.", "", "", "")
		return
	}
	ctx := r.Context()
	if a.httpClient != nil {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, a.httpClient)
	}
	token, err := oauth.Exchange(ctx, code, oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		a.callbackErrorCode(w, r, "failed", "The authorization code could not be exchanged.", "", "", "")
		return
	}
	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		a.callbackErrorCode(w, r, "failed", "The identity provider did not return an ID token.", "", "", "")
		return
	}
	idToken, err := verifier.Verify(ctx, rawIDToken)
	if err != nil {
		a.callbackErrorCode(w, r, "failed", "The ID token could not be verified.", "", "", "")
		return
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(flow.Nonce)) != 1 {
		a.callbackErrorCode(w, r, "expired", "Sign-in expired or could not be verified.", "", "", idToken.Subject)
		return
	}
	var claims map[string]interface{}
	if err := idToken.Claims(&claims); err != nil {
		a.callbackErrorCode(w, r, "failed", "The ID token claims could not be read.", "", "", idToken.Subject)
		return
	}
	identity, allowed := a.identityFromClaims(claims)
	if !allowed {
		a.callbackErrorCode(w, r, "not_allowed", "Your account is not allowed to sign in to this AgentHive installation.", "", "", getStringClaim(claims, a.config.Claims.Subject))
		return
	}
	cookieValue, err := a.mintSession(identity)
	if err != nil {
		a.callbackErrorCode(w, r, "failed", "Could not create a sign-in session.", "", "", getStringClaim(claims, a.config.Claims.Subject))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "agenthive-session", Value: cookieValue, Path: "/", MaxAge: int(a.config.SessionTTL.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	if len(rawIDToken) <= 3500 {
		http.SetCookie(w, &http.Cookie{Name: oidcIDTokenCookie, Value: rawIDToken, Path: "/api/auth/logout", MaxAge: int(a.config.SessionTTL.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	}
	returnPath := flow.Return
	if returnPath == "" {
		returnPath = "/"
	}
	a.emitAudit(r, identity, http.StatusFound, "", identity.Subject)
	http.Redirect(w, r, returnPath, http.StatusFound)
}

func (a *OIDCAuthenticator) HandleLogout(w http.ResponseWriter, r *http.Request) {
	id := identityFromContext(r.Context())
	if id.Subject == "" {
		if cookie, err := r.Cookie("agenthive-session"); err == nil && sessionType(cookie.Value, a.sessionKey) != "local" {
			id, _ = a.verifySession(cookie.Value)
		}
	}
	clearSessionCookie(w)
	clearOIDCIDTokenCookie(w)
	logoutURL := ""
	_, _, endSessionURL, _ := a.discoverySnapshot()
	if endSessionURL != "" {
		if endpoint, err := url.Parse(endSessionURL); err == nil && endpoint.IsAbs() {
			redirect := ""
			if callback, err := url.Parse(a.config.RedirectURL); err == nil && callback.IsAbs() {
				redirect = callback.Scheme + "://" + callback.Host + "/"
			}
			query := endpoint.Query()
			query.Set("client_id", a.config.ClientID)
			if idTokenHint, err := r.Cookie(oidcIDTokenCookie); err == nil {
				query.Set("id_token_hint", idTokenHint.Value)
			}
			if redirect != "" {
				query.Set("post_logout_redirect_uri", redirect)
			}
			endpoint.RawQuery = query.Encode()
			logoutURL = endpoint.String()
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"logoutURL": logoutURL})
	a.emitAudit(r, id, http.StatusOK, "", id.Subject)
}

func (a *OIDCAuthenticator) emitAudit(r *http.Request, id Identity, status int, reason, targetSubject string) {
	if a.audit == nil {
		return
	}
	rec := AuditRecord{RequestID: requestIDFromContext(r.Context()), Client: r.RemoteAddr, Action: r.Method + " /api/auth/" + strings.TrimPrefix(r.URL.Path, "/api/auth/"), Status: status, Reason: reason}
	if id.Subject != "" {
		rec.Actor.Subject, rec.Actor.Role, rec.Actor.Via = id.Subject, id.Role, "oidc"
	}
	if targetSubject != "" {
		rec.Target.Kind, rec.Target.Name = "user", targetSubject
	}
	a.audit.Log(rec)
}

func (a *OIDCAuthenticator) identityFromClaims(claims map[string]interface{}) (Identity, bool) {
	sub := getStringClaim(claims, a.config.Claims.Subject)
	if sub == "" {
		return Identity{}, false
	}
	email := getStringClaim(claims, a.config.Claims.Email)
	name := getStringClaim(claims, a.config.Claims.Name)
	groups := getGroupsClaim(claims, a.config.Claims.Groups)
	if !a.isAllowed(claims, groups, email) {
		return Identity{}, false
	}
	emailVerified, _ := resolveClaimPath(claims, "email_verified").(bool)
	roleEmail := email
	if !emailVerified {
		roleEmail = ""
	}
	return Identity{Subject: "jwt:" + a.config.IssuerURL + "#" + sub, Email: email, EmailVerified: emailVerified, Name: name, Groups: groups, Via: "oidc", Role: computeProxyRole(sub, roleEmail, groups, a.config.AdminGroups, a.config.AdminUsers)}, true
}

func (a *OIDCAuthenticator) isAllowed(claims map[string]interface{}, groups []string, email string) bool {
	if len(a.config.AllowedGroups) == 0 && len(a.config.AllowedEmailDomains) == 0 {
		return true
	}
	for _, group := range groups {
		for _, allowed := range a.config.AllowedGroups {
			if group == allowed {
				return true
			}
		}
	}
	// A missing email_verified claim is not proof of ownership; IdPs such as Entra ID should use allowedGroups instead.
	verified, _ := resolveClaimPath(claims, "email_verified").(bool)
	if verified && email != "" {
		at := strings.LastIndex(email, "@")
		if at >= 0 {
			domain := strings.ToLower(email[at+1:])
			for _, allowed := range a.config.AllowedEmailDomains {
				if domain == strings.ToLower(strings.TrimPrefix(allowed, "@")) {
					return true
				}
			}
		}
	}
	return false
}

func (a *OIDCAuthenticator) RoleForSubject(subject string) (string, bool) {
	prefix := "jwt:" + a.config.IssuerURL + "#"
	if !strings.HasPrefix(subject, prefix) {
		return "", false
	}
	return "user", true
}

func (a *OIDCAuthenticator) callbackErrorCode(w http.ResponseWriter, r *http.Request, code, reason, providerCode, providerDescription, subject string) {
	log.Printf("oidc: sign-in refused sub=%q reason=%q error=%q error_description=%q", subject, reason, providerCode, providerDescription)
	targetSubject := ""
	if subject != "" {
		targetSubject = "jwt:" + a.config.IssuerURL + "#" + subject
	}
	a.emitAudit(r, Identity{}, http.StatusFound, code, targetSubject)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", "/?signin_error="+code)
	w.WriteHeader(http.StatusFound)
}

func (a *OIDCAuthenticator) mintSession(id Identity) (string, error) {
	return mintOIDCSession(id, a.config.SessionTTL, a.sessionKey)
}

func (a *OIDCAuthenticator) verifySession(value string) (Identity, error) {
	payload, err := verifySignedSession(value, a.sessionKey)
	if err != nil {
		return Identity{}, err
	}
	var session oidcSessionPayload
	if err := json.Unmarshal(payload, &session); err != nil || session.Subject == "" || session.Via != "oidc" {
		return Identity{}, errors.New("invalid session cookie payload")
	}
	if time.Now().Unix() > session.Expiry {
		return Identity{}, errors.New("session expired")
	}
	return Identity{Subject: session.Subject, Email: session.Email, EmailVerified: session.EmailVerified, Name: session.Name, Groups: session.Groups, Role: session.Role, Via: "oidc"}, nil
}

func (a *OIDCAuthenticator) mintState(state oidcState) (string, error) {
	payload, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	return signSessionPayload(payload, a.sessionKey), nil
}

func (a *OIDCAuthenticator) verifyState(value string) (oidcState, error) {
	payload, err := verifySignedSession(value, a.sessionKey)
	if err != nil {
		return oidcState{}, err
	}
	var state oidcState
	if err := json.Unmarshal(payload, &state); err != nil || state.State == "" || state.Nonce == "" || state.Verifier == "" {
		return oidcState{}, errors.New("invalid OIDC state")
	}
	if time.Now().Unix() > state.Expiry {
		return oidcState{}, errors.New("OIDC state expired")
	}
	return state, nil
}

type oidcSessionPayload struct {
	Subject       string   `json:"s"`
	Email         string   `json:"m,omitempty"`
	EmailVerified bool     `json:"mv,omitempty"`
	Name          string   `json:"n,omitempty"`
	Groups        []string `json:"g,omitempty"`
	Role          string   `json:"r"`
	Via           string   `json:"v"`
	Expiry        int64    `json:"e"`
}

func mintOIDCSession(id Identity, ttl time.Duration, key []byte) (string, error) {
	payload, err := json.Marshal(oidcSessionPayload{Subject: id.Subject, Email: id.Email, EmailVerified: id.EmailVerified, Name: id.Name, Groups: id.Groups, Role: id.Role, Via: "oidc", Expiry: time.Now().Add(ttl).Unix()})
	if err != nil {
		return "", err
	}
	return signSessionPayload(payload, key), nil
}

func signSessionPayload(payload []byte, key []byte) string {
	payloadB64 := base64.RawURLEncoding.EncodeToString(payload)
	macB64 := base64.RawURLEncoding.EncodeToString(hmacSHA256(key, []byte(payloadB64)))
	return payloadB64 + "." + macB64
}

func verifySignedSession(value string, key []byte) ([]byte, error) {
	dot := strings.IndexByte(value, '.')
	if dot < 0 {
		return nil, errors.New("invalid session cookie format")
	}
	payloadB64, macB64 := value[:dot], value[dot+1:]
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return nil, errors.New("invalid session cookie payload")
	}
	mac, err := base64.RawURLEncoding.DecodeString(macB64)
	if err != nil || subtle.ConstantTimeCompare(hmacSHA256(key, []byte(payloadB64)), mac) != 1 {
		return nil, errors.New("invalid session cookie MAC")
	}
	return payload, nil
}

func randomURLToken(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func safeReturnPath(value string) string {
	if value == "" || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.Contains(value, "\\") {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.IsAbs() || parsed.Host != "" {
		return ""
	}
	return value
}

func clearOIDCStateCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: oidcStateCookie, Value: "", Path: "/api/auth/oidc/callback", Expires: time.Unix(0, 0), MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: "agenthive-session", Value: "", Path: "/", Expires: time.Unix(0, 0), MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

func clearOIDCIDTokenCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: oidcIDTokenCookie, Value: "", Path: "/api/auth/logout", Expires: time.Unix(0, 0), MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}
