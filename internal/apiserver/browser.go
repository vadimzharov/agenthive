package apiserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
)

// browserPrefix must match exactly what handleInstanceBrowser strips
// before forwarding upstream -- same convention as terminalPrefix.
func browserPrefix(name string) string {
	return "/api/instances/" + name + "/browser"
}

// browserAuthEntry caches the browser credentials for an instance so we
// don't hit the Kubernetes API on every proxied request. The agenthive-browser
// image uses HTTP Basic auth (websockify --web-auth), so we just cache the
// username:password string and the namespace.
type browserAuthEntry struct {
	namespace string
	basicAuth string // base64(username:password)
}

// newBrowserProxy returns a reverse proxy that forwards to the given
// upstream browser sidecar, stripping the caller's credential headers,
// injecting HTTP Basic auth, and handling the noVNC websocket upgrade.
func newBrowserProxy(
	upstream *url.URL,
	prefix string,
	basicAuth string,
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
		// Inject HTTP Basic auth for websockify's --web-auth.
		req.Header.Set("Authorization", "Basic "+basicAuth)
		req.Header.Del("Referer")
		// Remove Accept-Encoding so we control decompression (needed for
		// HTML injection). See terminal.go Director for rationale.
		req.Header.Del("Accept-Encoding")
	}
	proxy.ModifyResponse = func(resp *http.Response) error {
		// Rewrite the browser image's redirect from resize=remote to
		// resize=scale so noVNC fills the iframe pane (issue #317).
		if loc := resp.Header.Get("Location"); loc != "" && strings.Contains(loc, "resize=remote") {
			resp.Header.Set("Location", strings.Replace(loc, "resize=remote", "resize=scale", 1))
		}
		modifyProxyResponse(resp, novncShimScript, true)
		// The published agenthive-browser image redirects with a
		// <meta http-equiv="refresh"> in its noVNC index.html, not an
		// HTTP 302, so the Location rewrite above never sees it. Rewrite
		// the HTML body as well: resize=scale makes noVNC fit the
		// desktop to the Browser tab's pane instead of overflowing it.
		rewriteNoVNCResize(resp)
		// Strip the WWW-Authenticate header so the client doesn't see
		// the upstream's 401 challenges.
		resp.Header.Del("WWW-Authenticate")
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
// reference is path-relative (asset hrefs, the websocket matched by
// websockify), so they all resolve under this prefix in the iframe.
//
// Auth: the agenthive-browser image uses HTTP Basic auth (websockify
// --web-auth). The proxy injects the stored credentials on every
// upstream request -- the admin never sees a login prompt through this
// path, same as they never see ttyd's Basic-auth prompt through the
// terminal's.
func (s *Server) handleInstanceBrowser(w http.ResponseWriter, r *http.Request) {
	idParam := r.PathValue("id")
	if idParam == "" {
		idParam = r.PathValue("name")
	}

	// Check for tokenized path.
	if tokenStr, _, ok := ExtractTokenFromPath(r.URL.Path); ok {
		s.handleTokenizedBrowser(w, r, idParam, tokenStr)
		return
	}

	// Bare path: use instanceFor to resolve + owner-check.
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}

	id := identityFromContext(r.Context())
	token := mintTokenForIdentity(s.proxyTokenKey, string(s.authMode), spec.ID, id.Subject, roleFromContext(r.Context()), s.localAuth != nil)
	// Redirect to the ID form even when the caller used the deprecated
	// name form (/api/instances/<name>/...): the tokenized handler
	// resolves instances by ID only, so keeping the name in the path
	// would 404 (bookmarks and tabs from before v0.5.2 use names).
	redirectPath := ProxyTokenRedirectPath(browserPrefix(spec.ID)+"/", token)
	http.Redirect(w, r, redirectPath, http.StatusFound)
}

func (s *Server) handleTokenizedBrowser(w http.ResponseWriter, r *http.Request, idParam, tokenStr string) {
	// Token already validated in the middleware; re-extract claims for
	// the instance-ID binding check.
	claims, err := ValidateProxyToken(s.proxyTokenKey, tokenStr)
	if err != nil {
		// Should not reach here (middleware already rejected), but
		// defend against direct calls.
		http.Error(w, ProxyTokenInvalidBody, http.StatusUnauthorized)
		return
	}

	// Existence, token binding and ownership first -- before resolving the
	// upstream -- so a foreign or unknown ID gets the same 404.
	if _, ok := s.tokenizedInstanceFor(w, r, idParam, claims); !ok {
		return
	}

	entry, err := s.browserSessionByID(r.Context(), idParam)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
		return
	case errors.Is(err, instances.ErrNoBrowser):
		writeError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		log.Printf("browser proxy for %q: resolving credentials: %v", idParam, err)
		writeError(w, http.StatusBadGateway, errors.New("couldn't resolve this instance's browser credentials"))
		return
	}

	upstream, err := url.Parse("http://browser." + entry.namespace + ".svc.cluster.local")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	// The prefix to strip is the full tokenized path.
	tokenizedPrefix := browserPrefix(idParam) + "/t/" + tokenStr

	proxy := newBrowserProxy(upstream, tokenizedPrefix, entry.basicAuth)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		// An unreachable upstream also invalidates the cached session:
		// the instance may have been deleted (or be mid-recreate), and
		// the next request should go back through the full resolve --
		// which answers 404/400 truthfully instead of 502ing off a
		// cached namespace forever.
		s.browserAuthMu.Lock()
		delete(s.browserAuth, idParam)
		s.browserAuthMu.Unlock()
		log.Printf("browser proxy for %q: %v", idParam, err)
		writeError(w, http.StatusBadGateway, errors.New("couldn't reach this instance's browser -- it may still be starting up"))
	}
	proxy.ServeHTTP(w, r)
}

// browserSessionByID returns the cached browser auth entry for id,
// resolving from the Kubernetes API on a cache miss. Uses HTTP Basic
// auth credentials (username:password) for the agenthive-browser image.
func (s *Server) browserSessionByID(ctx context.Context, id string) (entry browserAuthEntry, err error) {
	s.browserAuthMu.Lock()
	cached, ok := s.browserAuth[id]
	s.browserAuthMu.Unlock()
	if ok {
		return cached, nil
	}

	target, err := s.provisioner.ResolveBrowserTargetByID(ctx, id)
	if err != nil {
		return browserAuthEntry{}, err
	}

	// Build the Basic auth string: base64(username:password).
	credentials := target.Username + ":" + target.Password
	basicAuth := base64.StdEncoding.EncodeToString([]byte(credentials))

	entry = browserAuthEntry{
		namespace: target.Namespace,
		basicAuth: basicAuth,
	}
	s.browserAuthMu.Lock()
	s.browserAuth[id] = entry
	s.browserAuthMu.Unlock()
	return entry, nil
}

// dynamicResizeMarker is in the index.html of browser images whose X
// server follows the viewer's size (agents/browser/index.html).
var dynamicResizeMarker = []byte(`name="agenthive-browser-resize" content="remote"`)

// rewriteNoVNCResize replaces noVNC's resize=remote with resize=scale in an
// HTML body. modifyProxyResponse has already decompressed and buffered HTML
// pages, so the body is plain bytes here. Non-HTML responses (the
// websocket, scripts, images) are left alone.
func rewriteNoVNCResize(resp *http.Response) {
	if !isHTMLPage(resp) || resp.Body == nil {
		return
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		resp.Body = io.NopCloser(bytes.NewReader(nil))
		return
	}
	// Browser images built for dynamic resolution (TigerVNC Xvnc with
	// SetDesktopSize, issue #429) mark their index.html and must keep
	// resize=remote, so noVNC resizes the desktop to the pane. Older
	// images (browser-v0.1.0: Xvfb + x11vnc at a fixed 1280x800) can't
	// resize and still need resize=scale, so the rewrite stays for them
	// until they are updated.
	if bytes.Contains(body, dynamicResizeMarker) {
		resp.Body = io.NopCloser(bytes.NewReader(body))
		return
	}
	if bytes.Contains(body, []byte("resize=remote")) {
		body = bytes.ReplaceAll(body, []byte("resize=remote"), []byte("resize=scale"))
		resp.ContentLength = int64(len(body))
		resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
}
