package apiserver

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/surfaceproxy"
)

const (
	surfaceStateCookie   = "__Host-agenthive-surface-state"
	surfaceSessionCookie = "__Host-agenthive-surface"
	surfaceStateTTL      = 5 * time.Minute
	surfaceCodeTTL       = time.Minute
	surfaceSessionTTL    = time.Hour
)

type surfaceStateClaims struct {
	Purpose, Host, Value string
	Expiry               int64
}
type surfaceCodeClaims struct {
	Purpose, Host, InstanceID, Part, Subject, Role, Path, StateHash string
	Expiry                                                          int64
}
type surfaceSessionClaims struct {
	Purpose, Host, InstanceID, Part, Subject, Role string
	Expiry                                         int64
}

func (s *Server) surfaceKey() []byte {
	return hmacSHA256(s.proxyTokenKey, []byte("agenthive/surface-sign-in/v1"))
}

func signSurfaceValue(key []byte, value any) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmacSHA256(key, []byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac), nil
}

func verifySurfaceValue(key []byte, token string, out any) error {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return errors.New("invalid signed value")
	}
	provided, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return errors.New("invalid signed value")
	}
	want := hmacSHA256(key, []byte(parts[0]))
	if !hmac.Equal(provided, want) {
		return errors.New("invalid signed value")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(payload, out) != nil {
		return errors.New("invalid signed value")
	}
	return nil
}

func validSurfacePath(value string) bool {
	if !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.Contains(value, "\\") {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func (s *Server) mainSessionIdentity(r *http.Request) (Identity, bool) {
	var id Identity
	var err error
	switch s.authMode {
	case AuthModeLocal:
		if s.localAuth != nil {
			id, err = s.localAuth.Auth(r)
		}
	case AuthModeOIDC:
		if s.localAuth != nil {
			id, err = s.localAuth.Auth(r)
		}
		if (s.localAuth == nil || err != nil) && s.oidcAuth != nil {
			id, err = s.oidcAuth.Auth(r)
		}
	case AuthModeProxy:
		if s.proxyAuth != nil {
			id, err = s.proxyAuth.Auth(r)
		}
	default:
		return Identity{}, false
	}
	return id, err == nil && id.Subject != "" && id.Via != "api-key"
}

func (s *Server) handleSurfaceAuthStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	host := normalizeSurfaceHost(r.URL.Query().Get("host"))
	path := r.URL.Query().Get("path")
	stateToken := r.URL.Query().Get("state")
	if host == "" || !validSurfacePath(path) {
		s.auditSurfaceEvent(r, surfaceHostTarget{}, Identity{}, "surface.signin.refused", http.StatusNotFound, "invalid_return")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	target, ok, err := s.surfaceTargetForHost(r.Context(), host)
	if err != nil {
		s.auditSurfaceEvent(r, surfaceHostTarget{}, Identity{}, "surface.signin.refused", http.StatusServiceUnavailable, "surface_lookup_failed")
		http.Error(w, "surface lookup unavailable", http.StatusServiceUnavailable)
		return
	}
	if !ok {
		s.auditSurfaceEvent(r, surfaceHostTarget{}, Identity{}, "surface.signin.refused", http.StatusNotFound, "unknown_or_ambiguous_host")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	state := surfaceStateClaims{}
	if verifySurfaceValue(s.surfaceKey(), stateToken, &state) != nil || state.Purpose != "state" || state.Host != host || state.Expiry < time.Now().Unix() {
		s.auditSurfaceEvent(r, target, Identity{}, "surface.signin.refused", http.StatusNotFound, "invalid_state")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	id, authenticated := s.mainSessionIdentity(r)
	if !authenticated {
		ret := "/api/surface-auth/start?" + r.URL.RawQuery
		if s.authMode == AuthModeOIDC && s.oidcAuth != nil && s.localAuth == nil {
			http.Redirect(w, r, "/api/auth/oidc/login?return="+url.QueryEscape(ret), http.StatusFound)
			return
		}
		http.Redirect(w, r, "/login?return="+url.QueryEscape(ret), http.StatusFound)
		return
	}
	if !s.surfaceUserAllowed(r.Context(), target.Spec, id) {
		s.auditSurfaceEvent(r, target, id, "surface.signin.refused", http.StatusNotFound, "access_denied")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	code := surfaceCodeClaims{Purpose: "code", Host: host, InstanceID: target.Spec.ID, Part: string(target.Part), Subject: id.Subject, Role: roleFor(id, s.authMode), Path: path, StateHash: hashSurfaceState(state.Value), Expiry: time.Now().Add(surfaceCodeTTL).Unix()}
	value, err := signSurfaceValue(s.surfaceKey(), code)
	if err != nil {
		http.Error(w, "sign-in unavailable", http.StatusInternalServerError)
		return
	}
	s.surfaceCodesMu.Lock()
	for key, prior := range s.surfaceCodes {
		if prior.Expiry < time.Now().Unix() {
			delete(s.surfaceCodes, key)
		}
	}
	if len(s.surfaceCodes) > 4096 {
		s.surfaceCodesMu.Unlock()
		http.Error(w, "sign-in unavailable", http.StatusServiceUnavailable)
		return
	}
	s.surfaceCodes[value] = code
	s.surfaceCodesMu.Unlock()
	s.auditSurfaceEvent(r, target, id, "surface.signin.started", http.StatusFound, "")
	callback := (&url.URL{Scheme: "https", Host: host, Path: "/.agenthive/callback", RawQuery: "code=" + url.QueryEscape(value)}).String()
	http.Redirect(w, r, callback, http.StatusFound)
}

func hashSurfaceState(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (s *Server) surfaceUserAllowed(ctx context.Context, spec instances.StoredSpec, id Identity) bool {
	if id.Subject == "" {
		return false
	}
	allowed, err := s.proxyAccessAllowed(ctx, ProxyTokenClaims{InstanceID: spec.ID, Subject: id.Subject, Role: id.Role})
	return err == nil && allowed
}

func (s *Server) auditSurfaceEvent(r *http.Request, target surfaceHostTarget, id Identity, action string, status int, reason string) {
	if s.auditLogger == nil {
		return
	}
	rec := AuditRecord{RequestID: requestIDFromContext(r.Context()), Client: r.RemoteAddr, Action: action, Status: status, Reason: reason}
	rec.Actor.Subject, rec.Actor.Role, rec.Actor.Via = id.Subject, roleFor(id, s.authMode), id.Via
	if target.Spec.ID != "" {
		rec.Target.Kind, rec.Target.Name, rec.Target.ID = "agent", target.Spec.Name, target.Spec.ID
	}
	s.auditLogger.Log(rec)
}

func (s *Server) handleSurfaceRequest(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/.agenthive" || strings.HasPrefix(r.URL.Path, "/.agenthive/") {
		http.NotFound(w, r)
		return
	}
	target, ok, err := s.surfaceTargetForHost(r.Context(), r.Host)
	if err != nil {
		s.auditSurfaceEvent(r, surfaceHostTarget{}, Identity{}, "surface.request.refused", http.StatusServiceUnavailable, "surface_lookup_failed")
		http.Error(w, "surface lookup unavailable", http.StatusServiceUnavailable)
		return
	}
	if !ok {
		s.auditSurfaceEvent(r, surfaceHostTarget{}, Identity{}, "surface.request.refused", http.StatusNotFound, "unknown_or_ambiguous_host")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeSurfaceFramePolicy(w, s.surfaceFrameOrigin(r.Context(), target))
	cookie, err := r.Cookie(surfaceSessionCookie)
	claims := surfaceSessionClaims{}
	if err != nil || verifySurfaceValue(s.surfaceKey(), cookie.Value, &claims) != nil || claims.Purpose != "session" || claims.Host != target.Host || claims.InstanceID != target.Spec.ID || claims.Part != string(target.Part) || claims.Expiry < time.Now().Unix() {
		if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") {
			s.auditSurfaceEvent(r, target, Identity{}, "surface.request.refused", http.StatusUnauthorized, "session_required")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		s.startSurfaceSignIn(w, r, target)
		return
	}
	id := Identity{Subject: claims.Subject, Role: claims.Role}
	if !s.surfaceUserAllowed(r.Context(), target.Spec, id) {
		s.auditSurfaceEvent(r, target, id, "surface.request.refused", http.StatusNotFound, "access_denied")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if (r.Method != http.MethodGet && r.Method != http.MethodHead || isHTTPUpgrade(r)) && r.Header.Get("Origin") != "https://"+target.Host {
		s.auditSurfaceEvent(r, target, id, "surface.request.refused", http.StatusUnauthorized, "origin_mismatch")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.forwardSurface(w, r, target, id)
}

func isHTTPUpgrade(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") || r.Header.Get("Upgrade") != ""
}

func (s *Server) startSurfaceSignIn(w http.ResponseWriter, r *http.Request, target surfaceHostTarget) {
	writeSurfaceFramePolicy(w, s.surfaceFrameOrigin(r.Context(), target))
	if s.publicURL == "" || s.authMode == AuthModeNone {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	stateValue, err := randomURLToken(32)
	if err != nil {
		http.Error(w, "sign-in unavailable", http.StatusInternalServerError)
		return
	}
	state := surfaceStateClaims{Purpose: "state", Host: target.Host, Value: stateValue, Expiry: time.Now().Add(surfaceStateTTL).Unix()}
	signed, err := signSurfaceValue(s.surfaceKey(), state)
	if err != nil {
		http.Error(w, "sign-in unavailable", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: surfaceStateCookie, Value: signed, Path: "/", MaxAge: int(surfaceStateTTL.Seconds()), Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	query := url.Values{"host": {target.Host}, "path": {r.URL.RequestURI()}, "state": {signed}}
	http.Redirect(w, r, s.publicURL+"/api/surface-auth/start?"+query.Encode(), http.StatusFound)
}

func (s *Server) handleSurfaceCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	target, ok, err := s.surfaceTargetForHost(r.Context(), r.Host)
	if err != nil {
		s.auditSurfaceEvent(r, surfaceHostTarget{}, Identity{}, "surface.signin.refused", http.StatusServiceUnavailable, "surface_lookup_failed")
		http.Error(w, "surface lookup unavailable", http.StatusServiceUnavailable)
		return
	}
	if !ok {
		s.auditSurfaceEvent(r, surfaceHostTarget{}, Identity{}, "surface.signin.refused", http.StatusNotFound, "unknown_or_ambiguous_host")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeSurfaceFramePolicy(w, s.surfaceFrameOrigin(r.Context(), target))
	codeValue := r.URL.Query().Get("code")
	code := surfaceCodeClaims{}
	if verifySurfaceValue(s.surfaceKey(), codeValue, &code) != nil || code.Purpose != "code" || code.Host != target.Host || code.Expiry < time.Now().Unix() || code.InstanceID != target.Spec.ID || code.Part != string(target.Part) {
		s.auditSurfaceEvent(r, target, Identity{}, "surface.signin.refused", http.StatusNotFound, "invalid_code")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	stateCookie, err := r.Cookie(surfaceStateCookie)
	state := surfaceStateClaims{}
	if err != nil || verifySurfaceValue(s.surfaceKey(), stateCookie.Value, &state) != nil || state.Purpose != "state" || state.Host != target.Host || state.Expiry < time.Now().Unix() || subtle.ConstantTimeCompare([]byte(code.StateHash), []byte(hashSurfaceState(state.Value))) != 1 {
		s.auditSurfaceEvent(r, target, Identity{}, "surface.signin.refused", http.StatusNotFound, "invalid_state")
		restartSurfaceSignIn(w)
		return
	}
	s.surfaceCodesMu.Lock()
	stored, exists := s.surfaceCodes[codeValue]
	delete(s.surfaceCodes, codeValue)
	s.surfaceCodesMu.Unlock()
	if !exists || stored != code {
		s.auditSurfaceEvent(r, target, Identity{}, "surface.signin.refused", http.StatusNotFound, "used_code")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	id := Identity{Subject: code.Subject, Role: code.Role}
	if !s.surfaceUserAllowed(r.Context(), target.Spec, id) {
		s.auditSurfaceEvent(r, target, id, "surface.signin.refused", http.StatusNotFound, "access_denied")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	session := surfaceSessionClaims{Purpose: "session", Host: code.Host, InstanceID: code.InstanceID, Part: code.Part, Subject: code.Subject, Role: code.Role, Expiry: time.Now().Add(surfaceSessionTTL).Unix()}
	value, err := signSurfaceValue(s.surfaceKey(), session)
	if err != nil {
		http.Error(w, "sign-in unavailable", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: surfaceSessionCookie, Value: value, Path: "/", MaxAge: int(surfaceSessionTTL.Seconds()), Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.SetCookie(w, &http.Cookie{Name: surfaceStateCookie, Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(0, 0), Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	s.auditSurfaceEvent(r, target, id, "surface.signin.completed", http.StatusFound, "")
	w.Header().Set("Location", code.Path)
	w.WriteHeader(http.StatusFound)
}

func restartSurfaceSignIn(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Location", "/")
	w.WriteHeader(http.StatusFound)
}

func (s *Server) forwardSurface(w http.ResponseWriter, r *http.Request, target surfaceHostTarget, id Identity) {
	var serviceName, namespace, authHeader string
	forwardCookies := false
	if strings.HasPrefix(string(target.Part), "surfaces:") {
		parts := strings.SplitN(strings.TrimPrefix(string(target.Part), "surfaces:"), ":", 2)
		if len(parts) != 2 || !instances.CapabilityMapEnables(target.Spec.Capabilities, parts[0]) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		cap, err := getCapabilityCR(r.Context(), s.capabilityClient, s.agentSettings.Namespace(), parts[0])
		if err != nil || cap.Spec.Agent == nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		var surface v1alpha1.SurfaceSpec
		found := false
		for _, candidate := range cap.Spec.Agent.Surfaces {
			if candidate.Key == parts[1] && candidate.SignIn != nil && candidate.SignIn.Method == "basic" {
				surface, forwardCookies, found = candidate, candidate.SignIn.ForwardCookies, true
				break
			}
		}
		if !found {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		extension, err := resolveExtensionSurface(r.Context(), s.provisioner, target.Spec.ID, parts[0], parts[1], surface)
		if err != nil || extension.AuthHeader == "" {
			http.Error(w, "surface sign-in credentials are unavailable", http.StatusBadGateway)
			return
		}
		serviceName, namespace, authHeader = extension.ServiceName, extension.Namespace, "Basic "+extension.AuthHeader
	} else {
		upstream, err := surfaceproxy.Resolve(r.Context(), s.provisioner, target.Spec.ID, surfaceproxy.Part(target.Part))
		if err != nil || upstream.AuthHeader == "" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		serviceName, namespace, authHeader = upstream.ServiceName, upstream.Namespace, upstream.AuthHeader
	}
	base, _ := url.Parse("http://" + serviceName + "." + namespace + ".svc:80")
	proxy := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		rewriteSurfaceProxyRequest(pr, base, r.Host, authHeader, forwardCookies)
	}}
	proxy.ModifyResponse = func(resp *http.Response) error {
		if err := checkCodeServerGateResponse(string(target.Part), resp); err != nil {
			return err
		}
		if (strings.HasPrefix(string(target.Part), "surfaces:") || target.Part == surfaceproxy.WebUI) && resp.StatusCode == http.StatusUnauthorized {
			return errors.New("upstream rejected surface sign-in credentials")
		}
		return modifySurfaceProxyResponse(resp, s.surfaceFrameOrigin(r.Context(), target))
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, req *http.Request, err error) {
		if errors.Is(err, errCodeServerGateMissing) {
			writeCodeServerGateError(w)
			return
		}
		if !errors.Is(err, context.Canceled) {
			capability := string(target.Part)
			if strings.HasPrefix(capability, "surfaces:") {
				capability = strings.SplitN(strings.TrimPrefix(capability, "surfaces:"), ":", 2)[0]
			}
			log.Printf("surface proxy for agent %q capability %q: upstream request failed", target.Spec.ID, capability)
		}
		http.Error(w, "The protected surface could not be reached.", http.StatusBadGateway)
	}
	s.serveSurfaceProxyWithLifetime(w, r, proxy, 12*time.Hour, func(checkCtx context.Context) (bool, error) {
		current, found, lookupErr := s.surfaceTargetForHost(checkCtx, r.Host)
		if lookupErr != nil {
			return false, lookupErr
		}
		if !found || current.Spec.ID != target.Spec.ID || current.Part != target.Part {
			return false, nil
		}
		return s.surfaceUserAllowed(checkCtx, current.Spec, id), nil
	}, func() {
		s.auditSurfaceEvent(r, target, id, "surface.connection.open", http.StatusSwitchingProtocols, "")
	})
}

var errCodeServerGateMissing = errors.New("code-server password gate header is missing")

func checkCodeServerGateResponse(part string, resp *http.Response) error {
	if part != instances.SurfacePartName("code-server", "ide") {
		return nil
	}
	if resp.Header.Get("X-AgentHive-Password-Check") != "1" {
		return errCodeServerGateMissing
	}
	resp.Header.Del("X-AgentHive-Password-Check")
	return nil
}

func writeCodeServerGateError(w http.ResponseWriter) {
	http.Error(w, "The IDE isn't ready for AgentHive sign-in. If the agent shows a pending restart, restart it. Otherwise update the code-server image or choose Password.", http.StatusBadGateway)
}

func rewriteSurfaceProxyRequest(pr *httputil.ProxyRequest, base *url.URL, host, authHeader string, forwardCookies bool) {
	pr.SetURL(base)
	cookies := pr.In.Header.Values("Cookie")
	surfaceproxy.StripCallerCredentials(pr.Out.Header)
	if forwardCookies {
		for _, cookie := range cookies {
			if filtered := filterSurfaceCookies(cookie); filtered != "" {
				pr.Out.Header.Add("Cookie", filtered)
			}
		}
	}
	pr.Out.Header.Del("Forwarded")
	for header := range pr.Out.Header {
		if strings.HasPrefix(strings.ToLower(header), "x-forwarded-") {
			pr.Out.Header.Del(header)
		}
	}
	pr.Out.Header["X-Forwarded-For"] = nil
	pr.Out.Header.Set("Authorization", authHeader)
	pr.Out.Header.Set("X-Forwarded-Host", host)
	pr.Out.Header.Set("X-Forwarded-Proto", "https")
	pr.Out.Host = base.Host
}

func filterSurfaceCookies(header string) string {
	var kept []string
	for _, item := range strings.Split(header, ";") {
		item = strings.TrimSpace(item)
		name, _, ok := strings.Cut(item, "=")
		if ok && !strings.HasPrefix(name, "__Host-agenthive-") {
			kept = append(kept, item)
		}
	}
	return strings.Join(kept, "; ")
}

func modifySurfaceProxyResponse(resp *http.Response, frameOrigin string) error {
	resp.Header.Del("Access-Control-Allow-Origin")
	resp.Header.Add("Content-Security-Policy", surfaceFramePolicy(frameOrigin))
	cookies := resp.Header.Values("Set-Cookie")
	resp.Header.Del("Set-Cookie")
	for _, cookie := range cookies {
		if !strings.HasPrefix(strings.TrimSpace(cookie), "__Host-agenthive-") {
			resp.Header.Add("Set-Cookie", cookie)
		}
	}
	return nil
}

func (s *Server) surfaceFrameOrigin(ctx context.Context, target surfaceHostTarget) string {
	if string(target.Part) != instances.SurfacePartName("code-server", "ide") || s.authMode == AuthModeNone || s.publicURL == "" {
		return ""
	}
	mainURL, err := url.Parse(s.publicURL)
	if err != nil || mainURL.Scheme != "https" || !sameRegistrableDomain(target.Host, mainURL.Hostname()) {
		return ""
	}
	if s.agentSettings != nil {
		image, err := s.agentSettings.ResolvedCodeServerImage(ctx)
		if err != nil || !instances.CodeServerImageSupportsSignIn(image) {
			return ""
		}
	}
	return mainURL.Scheme + "://" + mainURL.Host
}

func surfaceFramePolicy(frameOrigin string) string {
	if frameOrigin == "" {
		return "frame-ancestors 'none'"
	}
	return "frame-ancestors 'self' " + frameOrigin
}

func writeSurfaceFramePolicy(w http.ResponseWriter, frameOrigin string) {
	w.Header().Set("Content-Security-Policy", surfaceFramePolicy(frameOrigin))
}
