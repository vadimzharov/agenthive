package apiserver

import (
	"context"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/surfaceproxy"
	"k8s.io/apimachinery/pkg/types"
)

// surfaceResolver is the subset of the provisioner used by the extension
// surface proxy to resolve the upstream Service and credentials.
type surfaceResolver interface {
	GetStoredSpecByID(context.Context, string) (*instances.StoredSpec, error)
	GetExtensionSecrets(context.Context, string, string) (map[string]string, error)
}

// getCapabilityCR reads the AgentCapability CR by ID from the cluster.
// Returns instances.ErrNotFound when the client is nil (e.g. in tests).
func getCapabilityCR(ctx context.Context, cc capabilityClient, ns, id string) (*v1alpha1.AgentCapability, error) {
	if cc == nil {
		return nil, instances.ErrNotFound
	}
	var cap v1alpha1.AgentCapability
	if err := cc.Get(ctx, types.NamespacedName{Namespace: ns, Name: id}, &cap); err != nil {
		return nil, err
	}
	return &cap, nil
}

// surfaceProxyCSPHeader is the Content-Security-Policy header applied to
// every proxied response from extension surface proxies. The sandbox
// directive gives the iframe an opaque origin (window.origin === null),
// preventing it from accessing the parent or making authenticated requests
// to AgentHive's API. allow-scripts lets the page run its own scripts;
// allow-downloads lets the browser deliver file downloads.
// allow-same-origin is deliberately excluded: the page must not see the
// AgentHive origin.
const surfaceProxyCSPHeader = "sandbox allow-scripts allow-downloads; frame-ancestors 'self'"

// surfaceCSPWriter wraps a ResponseWriter to ensure the sandbox CSP
// header is set on every response from the surface proxy route,
// including errors and redirects.
type surfaceCSPWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *surfaceCSPWriter) WriteHeader(status int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.ResponseWriter.Header().Set("Content-Security-Policy", surfaceProxyCSPHeader)
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *surfaceCSPWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.ResponseWriter.Header().Set("Content-Security-Policy", surfaceProxyCSPHeader)
	}
	return w.ResponseWriter.Write(b)
}

func (w *surfaceCSPWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// handleInstanceSurface reverse-proxies extension surfaces (web-share,
// code-server, etc.) through AgentHive's own URL. The bare path
// (/api/instances/{id}/surfaces/{capability}/{key}/) authenticates the
// caller and redirects (302) to a short-lived tokenized iframe URL. The
// tokenized path uses the token as its sole credential, with CSP sandbox
// headers to give the iframe an opaque origin.
//
// A surface without proxy:true, a disabled capability, a task agent,
// an unknown key or an unknown capability all return 404.
func (s *Server) handleInstanceSurface(w http.ResponseWriter, r *http.Request) {
	// Wrap the response writer to ensure CSP header on all responses.
	w = &surfaceCSPWriter{ResponseWriter: w}

	capability := r.PathValue("capability")
	key := r.PathValue("key")
	idParam := r.PathValue("id")
	if idParam == "" {
		idParam = r.PathValue("name")
	}

	// Check for tokenized path.
	part, tokenStr, _, ok := extractProxyTokenPath(r.URL.Path)
	if ok && strings.HasPrefix(part, "surfaces:") {
		s.handleTokenizedSurface(w, r, idParam, capability, key, part, tokenStr)
		return
	}

	// Bare path: use instanceFor to resolve + owner-check.
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}

	// Task agents have no surfaces.
	if spec.Mode == "task" {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}

	// Check the capability is actually enabled on this instance (null value
	// means the capability is off).
	if !instances.CapabilityMapEnables(spec.Capabilities, capability) {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}

	// Resolve the capability and check proxy is enabled.
	cap, err := getCapabilityCR(r.Context(), s.capabilityClient, s.agentSettings.Namespace(), capability)
	if err != nil {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}
	if cap.Spec.Agent == nil {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}

	// Find the surface with the matching key and proxy:true.
	var found bool
	for _, surf := range cap.Spec.Agent.Surfaces {
		if surf.Key == key && surf.Proxy {
			found = true
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}

	id := identityFromContext(r.Context())
	token := mintTokenForSurface(s.proxyTokenKey, string(s.authMode), spec.ID, id.Subject, roleFromContext(r.Context()), s.localAuth != nil, "surfaces:"+capability+":"+key)

	// Redirect to the ID form (tokenized handler resolves by ID only).
	barePath := "/api/instances/" + spec.ID + "/surfaces/" + capability + "/" + key + "/"
	redirectPath := ProxyTokenRedirectPath(barePath, token)
	http.Redirect(w, r, redirectPath, http.StatusFound)
}

func (s *Server) handleTokenizedSurface(w http.ResponseWriter, r *http.Request, idParam, capability, key, part, tokenStr string) {
	// Token already validated in the middleware; re-extract claims for
	// the instance-ID binding check.
	claims, err := ValidateProxyToken(s.proxyTokenKey, tokenStr)
	if err != nil || claims.Part != part {
		http.Error(w, ProxyTokenInvalidBody, http.StatusUnauthorized)
		return
	}

	// Existence, token binding and ownership first -- before resolving the
	// upstream -- so a foreign or unknown ID gets the same 404.
	spec, ok := s.tokenizedInstanceFor(w, r, idParam, claims)
	if !ok {
		return
	}

	// Task agents have no surfaces.
	if spec.Mode == "task" {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}

	// Check the capability is actually enabled on this instance (null value
	// means the capability is off).
	if !instances.CapabilityMapEnables(spec.Capabilities, capability) {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}

	// Resolve the capability and verify proxy is enabled.
	cap, err := getCapabilityCR(r.Context(), s.capabilityClient, s.agentSettings.Namespace(), capability)
	if err != nil {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}
	if cap.Spec.Agent == nil {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}

	// Find the surface with the matching key and proxy:true.
	var surface v1alpha1.SurfaceSpec
	var found bool
	for _, surf := range cap.Spec.Agent.Surfaces {
		if surf.Key == key && surf.Proxy {
			surface = surf
			found = true
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return
	}

	// Resolve the upstream Service and password.
	target, err := resolveExtensionSurface(r.Context(), s.provisioner, idParam, capability, key, surface)
	if err != nil {
		switch {
		case errors.Is(err, instances.ErrNotFound):
			writeError(w, http.StatusNotFound, instances.ErrNotFound)
		case errors.Is(err, instances.ErrNoSurface):
			writeError(w, http.StatusNotFound, instances.ErrNotFound)
		default:
			log.Printf("surface proxy for %q/%s/%s: resolving upstream: %v", idParam, capability, key, err)
			writeError(w, http.StatusBadGateway, errors.New("couldn't resolve this surface"))
		}
		return
	}

	upstream, err := url.Parse("http://" + target.ServiceName + "." + target.Namespace + ".svc.cluster.local")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	// The prefix to strip is the full tokenized path.
	tokenizedPrefix := "/api/instances/" + idParam + "/surfaces/" + capability + "/" + key + "/t/" + tokenStr

	proxy := newSurfaceProxy(upstream, tokenizedPrefix, target.AuthHeader)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("surface proxy for %q/%s/%s: %v", idParam, capability, key, err)
		writeError(w, http.StatusBadGateway, errors.New("couldn't reach this surface -- it may still be starting up"))
	}
	s.serveSurfaceProxy(w, r, claims, proxy)
}

// extensionSurfaceTarget describes the upstream for a proxied extension surface.
type extensionSurfaceTarget struct {
	Namespace   string
	ServiceName string
	AuthHeader  string
}

// resolveExtensionSurface resolves the upstream Service and password for
// an extension surface. The Service name is the capability ID (from
// surfaceName), and the password is read from the extension Secret.
func resolveExtensionSurface(ctx context.Context, p surfaceResolver, id, capability, key string, surface v1alpha1.SurfaceSpec) (extensionSurfaceTarget, error) {
	spec, err := p.GetStoredSpecByID(ctx, id)
	if err != nil {
		return extensionSurfaceTarget{}, err
	}

	// Check the capability is actually enabled on this instance (null value
	// means the capability is off).
	if !instances.CapabilityMapEnables(spec.Capabilities, capability) {
		return extensionSurfaceTarget{}, instances.ErrNoSurface
	}

	// Service name is the capability ID (all surfaces of a capability
	// share one Service -- see surfaceName).
	serviceName := capability

	// Read the surface password from the extension Secret.
	secrets, err := p.GetExtensionSecrets(ctx, spec.Namespace, capability)
	if err != nil {
		return extensionSurfaceTarget{}, err
	}
	pwKey := "surface-" + key + "-password"
	password, hasPassword := secrets[pwKey]

	// Build auth credentials; rclone web serve uses HTTP Basic (user:password).
	// The username comes from the surface definition.
	// newSurfaceProxy adds the "Basic " prefix itself, so we return only the
	// base64-encoded credentials here.
	var authHeader string
	if hasPassword && password != "" {
		authHeader = base64.StdEncoding.EncodeToString([]byte(surface.Username + ":" + password))
	}

	return extensionSurfaceTarget{
		Namespace:   spec.Namespace,
		ServiceName: serviceName,
		AuthHeader:  authHeader,
	}, nil
}

// newSurfaceProxy returns a reverse proxy that forwards to the given
// upstream extension surface, stripping the caller's credential headers,
// injecting the surface's HTTP Basic auth, and setting CSP sandbox headers.
func newSurfaceProxy(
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
		// Also strip the prefix from RawPath so that %2F in file names is
		// preserved (the share needs the encoded form to distinguish a file
		// "a/b" from a subdirectory "a/b/").
		if req.URL.RawPath != "" {
			req.URL.RawPath = strings.TrimPrefix(req.URL.RawPath, prefix)
			if req.URL.RawPath == "" {
				req.URL.RawPath = "/"
			}
		}
		surfaceproxy.StripCallerCredentials(req.Header)
		// Inject HTTP Basic auth for the upstream surface (rclone, etc.).
		if basicAuth != "" {
			req.Header.Set("Authorization", "Basic "+basicAuth)
		}
		req.Header.Del("Referer")
		// Remove Accept-Encoding so we control decompression.
		req.Header.Del("Accept-Encoding")
	}
	proxy.ModifyResponse = func(resp *http.Response) error {
		// Strip upstream security headers so AgentHive's headers take effect.
		stripUpstreamSecurityHeaders(resp.Header)
		// Set sandbox CSP for extension surfaces.
		resp.Header.Set("Content-Security-Policy", surfaceProxyCSPHeader)
		resp.Header.Set("Access-Control-Allow-Origin", "*")
		resp.Header.Set("Referrer-Policy", "no-referrer")
		// Strip upstream Set-Cookie: extension surfaces served through
		// AgentHive are read-only (web-share) and must not set cookies
		// that could interact with the AgentHive session.
		resp.Header.Del("Set-Cookie")
		// Strip WWW-Authenticate so the upstream's login prompt doesn't
		// reach the user — the proxy handles auth server-side.
		resp.Header.Del("WWW-Authenticate")
		// Rewrite Location headers on redirects so they stay under the
		// tokenized prefix. The share may redirect /dir to /dir/; we need
		// that to become <prefix>/dir/ instead of /dir/ (which would leave
		// the tab). Absolute paths (starting with /) and upstream-host
		// redirects are rewritten; relative paths are left alone; redirects
		// to any other host (including protocol-relative //host/…) are
		// dropped.
		if location := resp.Header.Get("Location"); location != "" {
			if resp.StatusCode >= 300 && resp.StatusCode < 400 {
				if u, err := url.Parse(location); err == nil {
					if u.Host == "" && strings.HasPrefix(location, "/") {
						// Absolute path (no host, starts with /): rewrite to prefix + path.
						// Preserve the query string and the original escaping.
						locationPath := u.Path
						if u.RawPath != "" {
							locationPath = u.RawPath
						}
						newLoc := prefix + locationPath
						if u.RawQuery != "" {
							newLoc += "?" + u.RawQuery
						}
						resp.Header.Set("Location", newLoc)
					} else if u.Host == upstream.Host {
						// Upstream host: rewrite to prefix + path.
						locationPath := u.Path
						if u.RawPath != "" {
							locationPath = u.RawPath
						}
						newLoc := prefix + locationPath
						if u.RawQuery != "" {
							newLoc += "?" + u.RawQuery
						}
						resp.Header.Set("Location", newLoc)
					} else if strings.HasPrefix(location, "//") || (u.Host != "" && u.Scheme != "") {
						// Other host or protocol-relative URL: drop Location entirely.
						resp.Header.Del("Location")
					}
					// Relative paths (no leading /, no host) are left as-is.
				}
			}
		}
		// Answer an upstream 401 with 502 — the proxy handles auth server-side,
		// so a 401 from the upstream means something is misconfigured.
		if resp.StatusCode == http.StatusUnauthorized {
			resp.StatusCode = http.StatusBadGateway
		}
		return nil
	}
	return proxy
}
