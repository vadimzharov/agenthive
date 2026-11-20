package apiserver

import (
	"errors"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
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
		stripCallerCredentials(req.Header)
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
	idParam := r.PathValue("id")
	if idParam == "" {
		idParam = r.PathValue("name")
	}

	// Check for tokenized path.
	if tokenStr, _, ok := ExtractTokenFromPath(r.URL.Path); ok {
		s.handleTokenizedTerminal(w, r, idParam, tokenStr)
		return
	}

	// Bare path: use instanceFor to resolve + owner-check.
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}

	id := identityFromContext(r.Context())
	token := mintTokenForMode(s.proxyTokenKey, string(s.authMode), spec.ID, id.Subject, roleFromContext(r.Context()))
	redirectPath := ProxyTokenRedirectPath(r.URL.Path, token)
	http.Redirect(w, r, redirectPath, http.StatusFound)
}

func (s *Server) handleTokenizedTerminal(w http.ResponseWriter, r *http.Request, idParam, tokenStr string) {
	// Token already validated in the middleware; re-extract claims for
	// the instance-ID binding check.
	claims, err := ValidateProxyToken(s.proxyTokenKey, tokenStr)
	if err != nil {
		// Should not reach here (middleware already rejected), but
		// defend against direct calls.
		http.Error(w, ProxyTokenInvalidBody, http.StatusUnauthorized)
		return
	}

	// Resolve instance by ID and check token is bound to it.
	target, err := s.provisioner.ResolveTerminalTargetByID(r.Context(), idParam)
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

	if !TokenBoundToInstance(claims, target.ID) {
		http.Error(w, ProxyTokenWrongInstanceBody, http.StatusForbidden)
		return
	}

	// Owner check on the tokenized subtree: the token's subject must
	// still own the instance, or be an admin.
	tokenID := identityFromContext(r.Context())
	role := roleFromContext(r.Context())
	crossUser := role == "admin" && instances.EffectiveOwner(target.Owner) != instances.EffectiveOwner(tokenID.Subject)
	if role != "admin" && instances.EffectiveOwner(target.Owner) != instances.EffectiveOwner(tokenID.Subject) {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}

	// Stamp audit target for the tokenized path.
	if h := instanceTargetFromContext(r.Context()); h != nil {
		h.id = target.ID
		h.name = target.InstanceName
		h.owner = target.Owner
		h.crossUser = crossUser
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
	proxy.ServeHTTP(w, r)
}
