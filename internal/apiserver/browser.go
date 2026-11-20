package apiserver

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
)

// browserPrefix must match exactly what handleInstanceBrowser strips
// before forwarding upstream -- same convention as terminalPrefix.
func browserPrefix(name string) string {
	return "/api/instances/" + name + "/browser"
}

// browserAuthEntry is one cached webauth session for an instance's
// browser sidecar: the value of the `auth` cookie its webauth service
// issued at login, plus when to stop trusting it. The sidecar's tokens
// are valid for 24h (webauth's default); expiring the cache at half
// that keeps a healthy margin without re-logging-in per request.
//
// The namespace rides along so a cache hit needs ZERO Kubernetes API
// calls: resolving the target costs two API reads (instance ConfigMap +
// browser-auth Secret), and doing that per proxied request made the
// noVNC page's ~70 asset fetches serialize behind client-go's
// rate limiter -- the embedded Browser tab took over a minute to show
// a desktop. One resolve per login, not per request.
type browserAuthEntry struct {
	namespace string
	cookie    string
	expires   time.Time
}

// browserAuthCookieName is the cookie jlesage/baseimage-gui's webauth
// service issues on a successful login (`gConfig.TokenCookieName` in its
// source) and checks, via nginx auth_request, on every other request.
const browserAuthCookieName = "auth"

// newBrowserProxy returns a reverse proxy that forwards to the given
// upstream browser sidecar, stripping the caller's credential headers,
// injecting the auth cookie, stripping upstream Set-Cookie, and
// handling stale session redirects.
//
// freshLogin indicates whether the session was just obtained (true) or
// came from cache (false). When false and the upstream redirects to
// /login, the proxy calls invalidateCache() and rewrites the Location
// to retryURL. When true (fresh login just performed), redirects
// to /login are passed through unchanged to avoid infinite loops.
func newBrowserProxy(
	upstream *url.URL,
	prefix string,
	authCookie string,
	freshLogin bool,
	retryURL string,
	invalidateCache func(),
) *httputil.ReverseProxy {
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	baseDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		baseDirector(req)
		req.URL.Path = strings.TrimPrefix(req.URL.Path, prefix)
		if req.URL.Path == "" {
			req.URL.Path = "/"
		}
		req.URL.RawPath = ""
		stripCallerCredentials(req.Header)
		// Replace, not append: the browser's own cookies belong to
		// AgentHive's origin and mean nothing upstream, while a stale
		// upstream-looking cookie could shadow the fresh session.
		req.Header.Set("Cookie", browserAuthCookieName+"="+authCookie)
		req.Header.Del("Referer")
		// Remove Accept-Encoding so we control decompression (needed for
		// HTML injection). See terminal.go Director for rationale.
		req.Header.Del("Accept-Encoding")
	}
	proxy.ModifyResponse = func(resp *http.Response) error {
		modifyProxyResponse(resp, novncShimScript, true)
		// A redirect to the sidecar's own login page means our session
		// cookie wasn't accepted -- webauth regenerates its signing keys
		// on every container restart, so a perfectly cached cookie goes
		// stale whenever the pod rolls. Drop the cache and bounce the
		// client back to the same URL; the retry lands in
		// browserAuthCookie's fresh-login path. Only for CACHED sessions:
		// if a login we just performed still bounces, pass the redirect
		// through rather than looping.
		if !freshLogin && resp.StatusCode == http.StatusFound && strings.HasPrefix(resp.Header.Get("Location"), "/login") {
			invalidateCache()
			resp.Header.Set("Location", retryURL)
		}
		return nil
	}
	return proxy
}

// handleInstanceBrowser reverse-proxies everything under
// /api/instances/{name}/browser/ to that instance's browser sidecar web
// UI (the `browser` Service, port 80, in the instance's namespace), so
// the dashboard can embed it as a tab exactly like the terminal.
//
// The bare path (/api/instances/{name}/browser/) authenticates the
// caller and redirects (302) to the tokenized path. The tokenized path
// uses the token as its sole credential, with CSP sandbox headers.
//
// Same prefix-strip/no-upstream-rewrite approach as the terminal proxy,
// and for the same verified reason: every URL the sidecar's pages
// reference is path-relative (asset hrefs like "app/styles/...", the
// websocket matched by nginx as `location ~ /websockify$` -- confirmed
// against jlesage/baseimage-gui's own nginx config and noVNC index.html
// before writing this), so they all resolve under this prefix in the
// iframe while the direct browserHost URL keeps working unchanged.
//
// The auth difference from the terminal: the sidecar's webauth is a
// login-page+cookie flow, not Basic auth, so there's no header to
// statically inject. Instead the proxy performs that login itself
// (browserAuthCookie below) with the instance's own generated password
// and injects the resulting session cookie on every upstream request --
// the admin never sees the sidecar's login page through this path, same
// as they never see ttyd's Basic-auth prompt through the terminal's.
func (s *Server) handleInstanceBrowser(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	// Check for tokenized path.
	if tokenStr, _, ok := ExtractTokenFromPath(r.URL.Path); ok {
		s.handleTokenizedBrowser(w, r, name, tokenStr)
		return
	}

	// Bare path: authenticate, resolve instance, mint token, redirect.
	id := identityFromContext(r.Context())
	target, err := s.provisioner.ResolveBrowserTarget(r.Context(), name)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
		return
	case errors.Is(err, instances.ErrNoBrowser):
		writeError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		log.Printf("browser proxy for %q: resolve: %v", name, err)
		writeError(w, http.StatusBadGateway, errors.New("couldn't resolve this instance's browser target"))
		return
	}

	token := mintTokenForMode(s.proxyTokenKey, string(s.authMode), target.ID, id.Subject, roleFromContext(r.Context()))
	redirectPath := ProxyTokenRedirectPath(r.URL.Path, token)
	http.Redirect(w, r, redirectPath, http.StatusFound)
}

func (s *Server) handleTokenizedBrowser(w http.ResponseWriter, r *http.Request, name, tokenStr string) {
	// Token already validated in the middleware; re-extract claims for
	// the instance-ID binding check.
	claims, err := ValidateProxyToken(s.proxyTokenKey, tokenStr)
	if err != nil {
		// Should not reach here (middleware already rejected), but
		// defend against direct calls.
		http.Error(w, ProxyTokenInvalidBody, http.StatusUnauthorized)
		return
	}

	// Resolve instance and check token is bound to it.
	target, err := s.provisioner.ResolveBrowserTarget(r.Context(), name)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
		return
	case errors.Is(err, instances.ErrNoBrowser):
		writeError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		log.Printf("browser proxy for %q: resolve: %v", name, err)
		writeError(w, http.StatusBadGateway, errors.New("couldn't resolve this instance's browser target"))
		return
	}

	if !TokenBoundToInstance(claims, target.ID) {
		http.Error(w, ProxyTokenWrongInstanceBody, http.StatusForbidden)
		return
	}

	entry, freshLogin, err := s.browserSession(r.Context(), name)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
		return
	case errors.Is(err, instances.ErrNoBrowser):
		writeError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		log.Printf("browser proxy for %q: webauth login: %v", name, err)
		writeError(w, http.StatusBadGateway, errors.New("couldn't log into this instance's browser UI -- it may still be starting up"))
		return
	}

	upstream, err := url.Parse("http://browser." + entry.namespace + ".svc.cluster.local")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	authCookie := entry.cookie

	// The prefix to strip is the full tokenized path.
	tokenizedPrefix := browserPrefix(name) + "/t/" + tokenStr
	retryURL := r.URL.RequestURI()

	proxy := newBrowserProxy(upstream, tokenizedPrefix, authCookie, freshLogin, retryURL, func() {
		s.browserAuthMu.Lock()
		delete(s.browserAuth, name)
		s.browserAuthMu.Unlock()
	})
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		// An unreachable upstream also invalidates the cached session:
		// the instance may have been deleted (or be mid-recreate), and
		// the next request should go back through the full resolve --
		// which answers 404/400 truthfully instead of 502ing off a
		// cached namespace forever.
		s.browserAuthMu.Lock()
		delete(s.browserAuth, name)
		s.browserAuthMu.Unlock()
		log.Printf("browser proxy for %q: %v", name, err)
		writeError(w, http.StatusBadGateway, errors.New("couldn't reach this instance's browser -- it may still be starting up"))
	}
	proxy.ServeHTTP(w, r)
}

// browserSession returns a usable webauth session (upstream namespace +
// session cookie) for name's browser sidecar -- the cached one when
// still fresh (fresh == false), otherwise by resolving the instance's
// browser target and performing the sidecar's own login flow
// (fresh == true): POST the credentials to /login/login carrying the
// two redirect-URL cookies the login page would normally have set
// client-side (webauth 400s without them -- confirmed against its
// source and a live sidecar), then keep the `auth` cookie the 302
// response sets. Resolve errors pass through unwrapped so the caller
// can map ErrNotFound/ErrNoBrowser to their proper status codes.
func (s *Server) browserSession(ctx context.Context, name string) (entry browserAuthEntry, fresh bool, err error) {
	s.browserAuthMu.Lock()
	cached, ok := s.browserAuth[name]
	s.browserAuthMu.Unlock()
	if ok && time.Now().Before(cached.expires) {
		return cached, false, nil
	}

	target, err := s.provisioner.ResolveBrowserTarget(ctx, name)
	if err != nil {
		return browserAuthEntry{}, false, err
	}
	loginURL := "http://browser." + target.Namespace + ".svc.cluster.local/login/login"

	form := url.Values{"username": {target.Username}, "password": {target.Password}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, loginURL, strings.NewReader(form.Encode()))
	if err != nil {
		return browserAuthEntry{}, false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "login_success_url", Value: "/"})
	req.AddCookie(&http.Cookie{Name: "login_failure_url", Value: "/login/"})

	client := &http.Client{
		Timeout: 10 * time.Second,
		// The login response IS the redirect -- never follow it.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return browserAuthEntry{}, false, err
	}
	defer resp.Body.Close()

	// Success redirects to login_success_url ("/"); bad credentials
	// redirect back to /login/ instead, with no auth cookie.
	for _, c := range resp.Cookies() {
		if c.Name == browserAuthCookieName && c.Value != "" {
			entry := browserAuthEntry{namespace: target.Namespace, cookie: c.Value, expires: time.Now().Add(12 * time.Hour)}
			s.browserAuthMu.Lock()
			s.browserAuth[name] = entry
			s.browserAuthMu.Unlock()
			return entry, true, nil
		}
	}
	return browserAuthEntry{}, false, fmt.Errorf("login rejected (status %d, redirect to %q)", resp.StatusCode, resp.Header.Get("Location"))
}
