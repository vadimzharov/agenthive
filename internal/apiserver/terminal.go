package apiserver

import (
	"errors"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/surfaceproxy"
)

// terminalPrefix must match exactly what handleInstanceTerminal strips
// before forwarding upstream -- see that function.
func terminalPrefix(id string) string {
	return "/api/instances/" + id + "/terminal"
}

// newTerminalProxy returns a reverse proxy that forwards to the given
// upstream ttyd process, stripping the caller's credential headers and
// injecting the upstream Authorization header. The prefix is the full
// path to strip (e.g. /api/instances/foo/terminal/t/<token>).
func newTerminalProxy(upstream *url.URL, prefix, authHeader string) *httputil.ReverseProxy {
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	baseDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		baseDirector(req)
		req.URL.Path = strings.TrimPrefix(req.URL.Path, prefix)
		if req.URL.Path == "" {
			req.URL.Path = "/"
		}
		req.URL.RawPath = ""
		// Path was just hand-edited above -- clear RawPath so Go
		// re-derives the escaped form from Path instead of forwarding a
		// now-mismatched one (http.Request docs: RawPath is only a hint
		// when it doesn't correspond to EscapedPath(Path)).
		surfaceproxy.StripCallerCredentials(req.Header)
		req.Header.Set("Authorization", authHeader)
		req.Header.Del("Referer")
		// Remove Accept-Encoding so we control decompression (needed for
		// HTML injection). The upstream still sends the body; we handle
		// gzip in modifyProxyResponse and pass through encodings we can't
		// decode (e.g. br) without injecting.
		req.Header.Del("Accept-Encoding")
	}
	proxy.ModifyResponse = func(resp *http.Response) error {
		return modifyProxyResponse(resp, ttydHookScript, false)
	}
	return proxy
}

// handleInstanceTerminal reverse-proxies everything under
// /api/instances/{name}/terminal/ straight to that instance's own ttyd
// process (one of the chart's two Services, port 80, in the instance's
// own namespace -- see instances.ResolveTerminalTarget for which one),
// so the dashboard can embed it in an <iframe> instead of sending the
// admin to a separate public URL.
//
// The bare path (/api/instances/{name}/terminal/) authenticates the
// caller as usual and redirects (302) to the tokenized path
// (/api/instances/{name}/terminal/t/<token>/). The tokenized path uses
// the token as its sole credential, with CSP sandbox headers to give
// the iframe an opaque origin.
//
// No path rewriting needed on ttyd's side (no --base-path flag, no chart
// change at all): ttyd's own bundled JS computes its token/websocket URLs
// from the BROWSER's window.location.pathname, not from any server-side
// base-path config, confirmed against a real ttyd binary before writing
// this -- so stripping this prefix on the way upstream (ttyd keeps
// thinking it's being reached at "/", same as it always has been for the
// existing direct-URL/Ingress path) and leaving it in place on the way
// back to the browser is all that's required for both access paths to
// keep working side by side, unmodified.
//
// The Authorization header is injected here, from the password fleet-
// manager itself generated (ResolveTerminalTarget) -- the admin never
// sees or re-enters ttyd's own basic-auth prompt going through this path,
// same as they're never asked to separately log into code-server.
func (s *Server) handleInstanceTerminal(w http.ResponseWriter, r *http.Request) {
	if !validTerminalSessionArg(w, r) {
		return
	}
	idParam := r.PathValue("id")
	if idParam == "" {
		idParam = r.PathValue("name")
	}

	// Check for tokenized path.
	if _, tokenStr, _, ok := extractProxyTokenPath(r.URL.Path); ok {
		s.handleTokenizedTerminal(w, r, idParam, tokenStr)
		return
	}

	// Bare path: use instanceFor to resolve + owner-check.
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}

	id := identityFromContext(r.Context())
	token := mintTokenForSurface(s.proxyTokenKey, string(s.authMode), spec.ID, id.Subject, roleFromContext(r.Context()), s.localAuth != nil, "terminal")
	// Redirect to the ID form even when the caller used the deprecated
	// name form (/api/instances/<name>/...): the tokenized handler
	// resolves instances by ID only, so keeping the name in the path
	// would 404 (bookmarks and tabs from before v0.5.2 use names).
	redirectPath := ProxyTokenRedirectPath(terminalPrefix(spec.ID)+"/", token)
	// Keep the (already validated) tab name: ttyd reads ?arg= from its
	// WebSocket URL, which its page builds from the page's own query, so
	// a redirect that drops it attaches every tab to the default session.
	if arg := r.URL.Query().Get("arg"); arg != "" {
		redirectPath += "?" + url.Values{"arg": {arg}}.Encode()
	}
	http.Redirect(w, r, redirectPath, http.StatusFound)
}

func (s *Server) handleTokenizedTerminal(w http.ResponseWriter, r *http.Request, idParam, tokenStr string) {
	if !validTerminalSessionArg(w, r) {
		return
	}
	// Token already validated in the middleware; re-extract claims for
	// the instance-ID binding check.
	claims, err := ValidateProxyToken(s.proxyTokenKey, tokenStr)
	if err != nil || claims.Part != "terminal" {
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

	// Resolve the terminal upstream.
	target, err := surfaceproxy.Resolve(r.Context(), s.provisioner, idParam, surfaceproxy.Terminal)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
		return
	case errors.Is(err, instances.ErrNoTerminal):
		writeError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	// Namespace is the instance's own hive-<id> namespace; ServiceName is
	// either the agent's own Service (e.g. "claude-01" -- Claude's/Codex's
	// only Service, which IS its ttyd) or "<workload>-terminal" (opencode's
	// dedicated terminal Service -- see instances.ResolveTerminalTarget).
	upstream, err := url.Parse("http://" + target.ServiceName + "." + target.Namespace + ".svc.cluster.local")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	// The prefix to strip is the full tokenized path:
	// /api/instances/{id}/terminal/t/<token>/
	tokenizedPrefix := terminalPrefix(idParam) + "/t/" + tokenStr
	proxy := newTerminalProxy(upstream, tokenizedPrefix, target.AuthHeader)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("terminal proxy for %q: %v", idParam, err)
		writeError(w, http.StatusBadGateway, errors.New("couldn't reach this instance's terminal -- it may still be starting up"))
	}
	s.serveSurfaceProxy(w, r, claims, proxy)
}

func validTerminalSessionArg(w http.ResponseWriter, r *http.Request) bool {
	if values, present := r.URL.Query()["arg"]; present && (len(values) != 1 || !validSessionName.MatchString(values[0])) {
		writeError(w, http.StatusBadRequest, errors.New("invalid terminal session name"))
		return false
	}
	return true
}
