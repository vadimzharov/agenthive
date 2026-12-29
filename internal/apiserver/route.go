package apiserver

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/vadimzharov/agenthive/internal/actor"
)

// routeEntry is one registered route with its access level and optional
// sensitive-read flag.
type routeEntry struct {
	pattern         string
	level           AccessLevel
	handler         http.HandlerFunc
	sensitiveRead   bool
	readOnlyAllowed bool
	instanceAllowed bool
	rawBody         bool
}

// routeRaw registers a route whose mutating request body is raw octet-stream.
func (s *Server) routeRaw(pattern string, level AccessLevel, handler http.HandlerFunc) {
	if level == levelUnset {
		panic(fmt.Sprintf("route %q registered without an access level", pattern))
	}
	readOnlyAllowed, classified := readOnlyAllowedPatterns[pattern]
	if !classified {
		panic(fmt.Sprintf("route %q has no read-only scope classification", pattern))
	}
	if _, ok := instanceAllowedPatterns[pattern]; !ok {
		panic(fmt.Sprintf("route %q has no instance scope classification", pattern))
	}
	instanceAllowed := instanceAllowedPatterns[pattern]
	s.routeEntries = append(s.routeEntries, routeEntry{pattern: pattern, level: level, handler: handler, readOnlyAllowed: readOnlyAllowed, instanceAllowed: instanceAllowed, rawBody: true})
	s.mux.Handle(pattern, s.makeMiddleware(pattern, level, false, readOnlyAllowed, instanceAllowed, handler, true))
}

// routeWebhookReceiver registers the signed sender-facing endpoint. Its
// credentials are verified by the handler against the exact raw body.
func (s *Server) routeWebhookReceiver(pattern string, handler http.HandlerFunc) {
	s.routeEntries = append(s.routeEntries, routeEntry{pattern: pattern, level: public, handler: handler})
	receiver := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.authMode == AuthModeNone {
			writeError(w, http.StatusNotFound, errors.New("not found"))
			return
		}
		ctx := withRequestID(r.Context(), generateRequestID())
		id := r.PathValue("id")
		ctx = actor.With(ctx, "webhook:"+id)
		ctx = withResourceTargetHolder(ctx)
		r = r.WithContext(ctx)
		cw := &webhookAuditResponseWriter{ResponseWriter: w, status: http.StatusOK}
		handler(cw, r)
		if s.auditLogger != nil {
			rec := AuditRecord{RequestID: requestIDFromContext(ctx), Client: r.RemoteAddr, Action: "webhook.delivery", Status: cw.status}
			rec.Actor.Subject, rec.Actor.Role, rec.Actor.Via = "webhook:"+id, "webhook", "webhook"
			rec.Target.Kind, rec.Target.ID = "webhook", strings.TrimPrefix(id, "wh-")
			rec.Reason = deliveryAuditReason(cw.status)
			if target := resourceTargetFromContext(ctx); target != nil {
				rec.Target.Owner = target.owner
				if target.reason != "" {
					rec.Reason = target.reason
				}
			}
			s.auditLogger.Log(rec)
		}
	})
	s.mux.Handle(pattern, receiver)
	if s.webhookMux == nil {
		s.webhookMux = http.NewServeMux()
		s.webhookMux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusNotFound, errors.New("not found"))
		})
	}
	s.webhookMux.Handle(pattern, receiver)
}

type webhookAuditResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *webhookAuditResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *webhookAuditResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *webhookAuditResponseWriter) Write(b []byte) (int, error) { return w.ResponseWriter.Write(b) }

// route registers a route with the given access level.
// Panics if level is levelUnset (zero value).
func (s *Server) route(pattern string, level AccessLevel, handler http.HandlerFunc) {
	if level == levelUnset {
		panic(fmt.Sprintf("route %q registered without an access level", pattern))
	}
	readOnlyAllowed, classified := readOnlyAllowedPatterns[pattern]
	if !classified {
		panic(fmt.Sprintf("route %q has no read-only scope classification", pattern))
	}
	if _, ok := instanceAllowedPatterns[pattern]; !ok {
		panic(fmt.Sprintf("route %q has no instance scope classification", pattern))
	}
	instanceAllowed := instanceAllowedPatterns[pattern]
	s.routeEntries = append(s.routeEntries, routeEntry{pattern: pattern, level: level, handler: handler, readOnlyAllowed: readOnlyAllowed, instanceAllowed: instanceAllowed})
	s.mux.Handle(pattern, s.makeMiddleware(pattern, level, false, readOnlyAllowed, instanceAllowed, handler, false))
}

// routeSensitive registers a route with the sensitive-read flag set,
// so the audit logger marks it as a sensitive read.
func (s *Server) routeSensitive(pattern string, level AccessLevel, handler http.HandlerFunc, rawBody ...bool) {
	if level == levelUnset {
		panic(fmt.Sprintf("route %q registered without an access level", pattern))
	}
	readOnlyAllowed, classified := readOnlyAllowedPatterns[pattern]
	if !classified {
		panic(fmt.Sprintf("route %q has no read-only scope classification", pattern))
	}
	if _, ok := instanceAllowedPatterns[pattern]; !ok {
		panic(fmt.Sprintf("route %q has no instance scope classification", pattern))
	}
	instanceAllowed := instanceAllowedPatterns[pattern]
	s.routeEntries = append(s.routeEntries, routeEntry{pattern: pattern, level: level, handler: handler, sensitiveRead: true, readOnlyAllowed: readOnlyAllowed, instanceAllowed: instanceAllowed})
	s.mux.Handle(pattern, s.makeMiddleware(pattern, level, true, readOnlyAllowed, instanceAllowed, handler, rawBody...))
}

// shouldAudit reports whether this request should produce an audit line.
// Audit: mutating methods (POST/PUT/PATCH/DELETE), sensitive routes,
// terminal page/WS, browser page/WS, and auth failures (401/403).
// Do NOT audit plain GET on non-sensitive routes or static assets.
// Login/logout routes are excluded here because the local and OIDC
// authenticators emit their own records with the correct actor and target.
func shouldAudit(r *http.Request, sensitiveRead bool, status int) bool {
	if r.URL.Path == "/api/agent/runs/"+r.PathValue("id")+"/ended" {
		id := identityFromContext(r.Context())
		if id.Via == "api-key" && id.Instance != "" {
			return false
		}
	}
	// Skip login/logout — the handler emits its own audit.
	if r.URL.Path == "/api/auth/login" || r.URL.Path == "/api/auth/logout" {
		return false
	}
	method := r.Method
	// Mutating methods always audited
	if method == http.MethodPost || method == http.MethodPut ||
		method == http.MethodPatch || method == http.MethodDelete {
		return true
	}
	// Auth failures always audited
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return true
	}
	// Terminal, browser and extension surface proxy subtrees: only the page
	// itself and WebSocket upgrades, never the many static assets (ttyd's
	// token/CSS, noVNC's JS) each page load pulls through the same route.
	// Match by route position so a shared folder named "terminal" or
	// "browser" isn't confused with the built-in tabs. Tokenized paths
	// (/terminal/t/<token>/…) are handled the same way.
	if isTerminalProxySubtree(r.URL.Path) {
		return isTerminalPage(r) || isWebSocketUpgrade(r)
	}
	if isBrowserProxySubtree(r.URL.Path) {
		return isBrowserPage(r) || isWebSocketUpgrade(r)
	}
	if isSurfaceProxySubtree(r.URL.Path) {
		return isSurfacePage(r) || isWebSocketUpgrade(r)
	}
	// Other sensitive routes (password, shell, logs, edit-session shell)
	// are always audited.
	if sensitiveRead {
		return true
	}
	// Plain GET on non-sensitive route: no audit
	return false
}

// makeMiddleware builds the middleware chain for a route.
func (s *Server) makeMiddleware(pattern string, level AccessLevel, sensitiveRead, readOnlyAllowed, instanceAllowed bool, handler http.HandlerFunc, rawBody ...bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(pattern, "GET /api/webhooks") || strings.HasPrefix(pattern, "POST /api/webhooks") || strings.HasPrefix(pattern, "PUT /api/webhooks") || strings.HasPrefix(pattern, "DELETE /api/webhooks") {
			if s.authMode == AuthModeNone {
				writeError(w, http.StatusNotFound, errors.New("not found"))
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && s.definitionsReadySet.Load() && !s.definitionsReady.Load() {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "starting: agent definitions not loaded yet"})
			return
		}
		// 0. CSRF Content-Type check for mutating methods.
		// Every POST/PUT/PATCH/DELETE that has a body OR any Content-Type
		// header must have Content-Type: application/json, else 415.
		// A request with neither body nor Content-Type passes (e.g. curl
		// DELETE without -H). This prevents cross-site form POSTs (which
		// always send a form Content-Type) while allowing scripts.
		if r.Method == http.MethodPost || r.Method == http.MethodPut ||
			r.Method == http.MethodPatch || r.Method == http.MethodDelete {
			ct := r.Header.Get("Content-Type")
			// r.Body is never nil (httptest always sets it), so check
			// ContentLength > 0 for actual body presence. A request with
			// no Content-Type header and no body is allowed through.
			hasBody := r.ContentLength > 0
			if hasBody || ct != "" {
				isRaw := len(rawBody) > 0 && rawBody[0]
				// Octet-stream cannot be sent by a cross-site HTML form without CORS preflight.
				valid := strings.HasPrefix(ct, "application/json")
				if isRaw {
					media := strings.TrimSpace(strings.Split(ct, ";")[0])
					// Multipart needs a header no HTML form can send: agents'
					// pages are on the same site as AgentHive, and a form from
					// one would carry the SameSite=Lax session cookie.
					valid = strings.EqualFold(media, "application/octet-stream") ||
						strings.EqualFold(media, "multipart/form-data") && r.Header.Get(uploadHeader) == "1"
				}
				if !valid {
					msg := "Content-Type must be application/json for mutating requests"
					if isRaw {
						msg = "Content-Type must be application/octet-stream for this upload route, or multipart/form-data with the header " + uploadHeader + ": 1"
					}
					writeError(w, http.StatusUnsupportedMediaType, errors.New(msg))
					if s.auditLogger != nil {
						s.auditLogger.Log(s.auditRecord(r, pattern, Identity{}, "", http.StatusUnsupportedMediaType, sensitiveRead))
					}
					return
				}
			}
		}

		// 1. Authenticate — tokenized terminal/browser paths use the token
		// as their sole credential (the iframe has no cookies or headers).
		var id Identity
		part, tokenStr, _, hasProxyToken := extractProxyTokenPath(r.URL.Path)
		if hasProxyToken && isProxySubtreePattern(pattern) {
			claims, err := ValidateProxyToken(s.proxyTokenKey, tokenStr)
			switch {
			case errors.Is(err, ErrTokenExpired):
				writeError(w, http.StatusUnauthorized, errors.New("proxy token expired — reload the tab"))
				if s.auditLogger != nil {
					s.auditLogger.Log(s.auditRecord(r, pattern, id, "", http.StatusUnauthorized, sensitiveRead))
				}
				return
			case err != nil:
				writeError(w, http.StatusUnauthorized, errors.New("invalid proxy token"))
				if s.auditLogger != nil {
					s.auditLogger.Log(s.auditRecord(r, pattern, id, "", http.StatusUnauthorized, sensitiveRead))
				}
				return
			}
			if claims.Part == "" || claims.Part != part {
				writeError(w, http.StatusUnauthorized, errors.New("invalid proxy token"))
				if s.auditLogger != nil {
					s.auditLogger.Log(s.auditRecord(r, pattern, id, "", http.StatusUnauthorized, sensitiveRead))
				}
				return
			}
			id = Identity{Subject: claims.Subject, Via: "proxy-token"}
			// Local auth resolves the current role per request; proxy and OIDC
			// roles are embedded in short-lived tokens.
			if strings.HasPrefix(claims.Subject, "local:") {
				if s.localAuth == nil {
					writeError(w, http.StatusUnauthorized, errors.New("invalid proxy token"))
					if s.auditLogger != nil {
						s.auditLogger.Log(s.auditRecord(r, pattern, id, "", http.StatusUnauthorized, sensitiveRead))
					}
					return
				}
				if s.localAuth != nil {
					role, known := s.localAuth.RoleForSubject(claims.Subject)
					if !known {
						writeError(w, http.StatusUnauthorized, errors.New("invalid proxy token"))
						if s.auditLogger != nil {
							s.auditLogger.Log(s.auditRecord(r, pattern, id, "", http.StatusUnauthorized, sensitiveRead))
						}
						return
					}
					id.Role = role
				}
			} else if claims.Role != "" {
				// Proxy and OIDC modes: role is embedded in the short-lived token.
				id.Role = claims.Role
			}
			// A token without "r" falls back to a user role (fail closed).
		} else {
			id, _ = s.authenticator.Auth(r)
		}

		// 2. Compute role
		role := roleFor(id, s.authMode)

		// 3. Generate request ID
		reqID := generateRequestID()

		// 4. Build context with identity, role, request ID, actor, and
		// mutable instance target holder (filled by instanceFor in the
		// handler, read by auditRecord when the audit fires).
		ctx := withRequestID(r.Context(), reqID)
		ctx = withIdentity(ctx, id, role)
		ctx = actor.With(ctx, id.Subject)
		ctx = actor.WithRole(ctx, role)
		ctx = withInstanceTargetHolder(ctx)
		ctx = withResourceTargetHolder(ctx)
		ctx = withAPIKeyTargetHolder(ctx)
		r = r.WithContext(ctx)

		// 5. Check user level requires identity
		if level != public && id.Subject == "" {
			writeError(w, http.StatusUnauthorized, errors.New("unauthorized"))
			if s.auditLogger != nil {
				s.auditLogger.Log(s.auditRecord(r, pattern, id, role, http.StatusUnauthorized, sensitiveRead))
			}
			return
		}

		// 6. Authorize
		if !authorize(level, role) {
			writeError(w, http.StatusForbidden, errors.New("forbidden"))
			if s.auditLogger != nil {
				s.auditLogger.Log(s.auditRecord(r, pattern, id, role, http.StatusForbidden, sensitiveRead))
			}
			return
		}

		// 6b. Scope enforcement for read-only API keys.
		if id.Via == "api-key" && id.APIKeyScope == "instance" && instanceAllowed && s.instanceKeyResolver != nil {
			resolved, err := s.instanceKeyResolver.ResolveInstanceKey(r.Context(), id.Instance)
			r = r.WithContext(withInstanceKeyResolution(r.Context(), resolved, err == nil))
			if err != nil || !instanceKeyRouteAllowed(pattern, resolved) {
				instanceAllowed = false
			} else if resolved.HasAccess && resolved.ChildrenSource == "templates" {
				switch pattern {
				case "GET /api/credentials", "GET /api/repositories", "GET /api/custom-skills", "GET /api/saved-configs":
					instanceAllowed = false
				}
			}
		}
		if !scopeEnforcement(r, id, readOnlyAllowed, instanceAllowed) {
			// Hide the key's own instance for owner-only subroutes and
			// mutations, matching instanceFor's 404 for non-self reads. The
			// rotate route remains an explicit 403 while phase one is disabled.
			if id.Via == "api-key" && id.APIKeyScope == "instance" &&
				r.PathValue("id") == id.Instance && r.URL.Path != "/api/instances/"+id.Instance+"/agenthive-access/rotate" {
				writeError(w, http.StatusNotFound, errors.New("not found"))
				return
			}
			writeError(w, http.StatusForbidden, scopeDeniedError())
			if s.auditLogger != nil {
				s.auditLogger.Log(s.auditRecord(r, pattern, id, role, http.StatusForbidden, sensitiveRead))
			}
			return
		}

		// Remember who signed in, so an admin can find a user's current
		// subject when moving ownership to it (issue #275). Async, best
		// effort, at most one write per user per hour.
		s.knownUsers.Seen(id)

		if (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete) && !restoreExemptPattern(r.Pattern) {
			if blocked, reason := s.restoreBlocked(r.Context()); blocked {
				writeRestoreBlocked(w, reason)
				return
			}
		}

		// 7. Wrap ResponseWriter with onStart callback
		var mu sync.Mutex
		var emitted bool
		onStart := func(status int) {
			mu.Lock()
			defer mu.Unlock()
			if emitted {
				return
			}
			emitted = true
			if s.auditLogger != nil && shouldAudit(r, sensitiveRead, status) {
				s.auditLogger.Log(s.auditRecord(r, pattern, id, role, status, sensitiveRead))
			}
		}
		srw := &statusResponseWriter{
			ResponseWriter: w,
			recorded:       false,
			onStart:        onStart,
		}

		// 8. Run handler
		handler(srw, r)

		// 9. If handler returned without writing (e.g., 204 No Content),
		// emit audit if needed.
		if !srw.recorded {
			// Handler didn't write anything — check if we should audit
			// (only for mutating methods that return 204)
			if shouldAudit(r, sensitiveRead, http.StatusNoContent) {
				onStart(http.StatusNoContent)
			}
		}
	})
}

// authorize checks whether the caller's role meets the route's access level.
// For owner and userFiltered, this only gates admin vs non-admin at the
// middleware level. The actual per-instance ownership check is done by
// s.instanceFor() in the handler (approval point 3).
func acceptsHTML(r *http.Request) bool {
	for _, accept := range strings.Split(r.Header.Get("Accept"), ",") {
		mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(accept, ";", 2)[0]))
		if mediaType == "text/html" || mediaType == "application/xhtml+xml" {
			return true
		}
	}
	return false
}

func authorize(level AccessLevel, role string) bool {
	switch level {
	case public:
		return true
	case user:
		return true
	case userFiltered:
		// Non-admin users can reach the handler; the handler filters
		// to their own instances.
		return true
	case owner:
		// Non-admin users can reach the handler; the handler checks
		// ownership via s.instanceFor().
		return true
	case admin:
		return role == "admin"
	default:
		return false
	}
}

// statusResponseWriter wraps http.ResponseWriter to capture the status code
// and support Hijack, Flush, Unwrap, and early audit emission.
type statusResponseWriter struct {
	http.ResponseWriter
	status   int
	recorded bool
	onStart  func(status int)
}

func (sr *statusResponseWriter) WriteHeader(code int) {
	if sr.recorded {
		return
	}
	sr.status = code
	sr.recorded = true
	if sr.onStart != nil {
		sr.onStart(code)
	}
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusResponseWriter) Write(b []byte) (int, error) {
	if !sr.recorded {
		sr.status = http.StatusOK
		sr.recorded = true
		if sr.onStart != nil {
			sr.onStart(http.StatusOK)
		}
	}
	return sr.ResponseWriter.Write(b)
}

func (sr *statusResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if !sr.recorded {
		sr.status = http.StatusSwitchingProtocols
		sr.recorded = true
	}
	if sr.onStart != nil {
		sr.onStart(http.StatusSwitchingProtocols)
	}
	return sr.ResponseWriter.(http.Hijacker).Hijack()
}

func (sr *statusResponseWriter) Flush() {
	f, ok := sr.ResponseWriter.(http.Flusher)
	if ok {
		f.Flush()
	}
}

// Unwrap returns the underlying ResponseWriter for http.NewResponseController.
func (sr *statusResponseWriter) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

// auditRecord builds an AuditRecord from the request and route info.
// The action is the route pattern (e.g. "PUT /api/instances/{name}"),
// not the raw request path.
func (s *Server) auditRecord(r *http.Request, pattern string, id Identity, role string, status int, sensitive bool) AuditRecord {
	rec := AuditRecord{
		RequestID: requestIDFromContext(r.Context()),
		Client:    r.RemoteAddr,
		Action:    pattern,
		Status:    status,
		Sensitive: sensitive,
	}
	rec.Actor.Subject = id.Subject
	rec.Actor.Role = role
	rec.Actor.Via = id.Via
	rec.Actor.APIKeyID = id.APIKeyID
	if id.Via == "api-key" && id.APIKeyScope == "instance" {
		rec.Actor.Instance = id.Instance
	}
	if pattern == "POST /api/instances" && id.APIKeyScope == "instance" {
		rec.ParentID = id.Instance
	}

	// Derive target from path.
	targetKind := ""
	targetName := ""
	targetID := ""

	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, "/api/instances/"):
		targetKind = "instance"
		// Try the instance target holder first (filled by instanceFor).
		if h := instanceTargetFromContext(r.Context()); h != nil && h.id != "" {
			targetID = h.id
			targetName = h.name
			rec.Target.Owner = h.owner
			rec.ParentID = h.parentID
			rec.CrossUser = h.crossUser
		} else {
			// Fallback: extract from path.
			pathVal := r.PathValue("id")
			if pathVal == "" {
				pathVal = r.PathValue("name")
			}
			targetName = pathVal
		}
	case strings.HasPrefix(path, "/api/instance-backups/"):
		// The path holds the download token: never log it.
		targetKind = "instance"
		if h := resourceTargetFromContext(r.Context()); h != nil && h.kind == targetKind {
			targetID, targetName = h.id, h.name
		}
	case strings.HasPrefix(path, "/api/saved-configs"):
		targetKind = "saved-config"
		targetName = r.PathValue("name")
	case strings.HasPrefix(path, "/api/credentials"):
		targetKind = "credential"
		if h := resourceTargetFromContext(r.Context()); h != nil && h.kind == targetKind {
			targetID, targetName = h.id, h.name
			rec.Target.Owner, rec.CrossUser = h.owner, h.crossUser
		} else {
			targetID = r.PathValue("id")
			targetName = r.PathValue("name")
		}
	case strings.HasPrefix(path, "/api/custom-skills"):
		targetKind = "custom-skill"
		targetName = r.PathValue("name")
	case strings.HasPrefix(path, "/api/repositories"):
		targetKind = "repository"
		if h := resourceTargetFromContext(r.Context()); h != nil && h.kind == targetKind {
			targetID, targetName = h.id, h.name
			rec.Target.Owner, rec.CrossUser = h.owner, h.crossUser
		} else {
			targetID = r.PathValue("id")
		}
	case strings.HasPrefix(path, "/api/owners"):
		// Bulk owner re-key (issue #275): the target is the identity
		// whose objects move, named "<from> -> <to>".
		targetKind = "owner"
		if h := resourceTargetFromContext(r.Context()); h != nil && h.kind == targetKind {
			targetName = h.name
			rec.Target.Owner, rec.CrossUser = h.owner, h.crossUser
		}
	case strings.HasPrefix(path, "/api/settings"):
		targetKind = "setting"
		targetName = strings.TrimPrefix(path, "/api/settings/")
	case strings.HasPrefix(path, "/api/images"):
		targetKind = "image-recipe"
		targetName = r.PathValue("name")
	case strings.HasPrefix(path, "/api/auth/keys"):
		targetKind = "api-key"
		targetID = r.PathValue("id")
		if targetID == "" {
			if h := apiKeyTargetFromContext(r.Context()); h != nil && h.id != "" {
				targetID = h.id
			}
		}
	case strings.HasPrefix(path, "/api/webhooks"):
		targetKind = "webhook"
		targetID = r.PathValue("id")
		if strings.HasPrefix(targetID, "wh-") {
			targetID = strings.TrimPrefix(targetID, "wh-")
		}
		if h := resourceTargetFromContext(r.Context()); h != nil {
			if h.id != "" {
				targetID = h.id
			}
			if h.owner != "" {
				rec.Target.Owner = h.owner
			}
			rec.Reason = h.reason
		}
	}

	if targetKind != "" {
		rec.Target.Kind = targetKind
		rec.Target.Name = targetName
		rec.Target.ID = targetID
	}

	return rec
}

// isWebSocketUpgrade reports whether the request is a WebSocket upgrade.
func isWebSocketUpgrade(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") &&
		strings.ToLower(r.Header.Get("Upgrade")) == "websocket"
}

// isTerminalProxySubtree reports whether the path is within the terminal
// proxy subtree, matched by route position: /api/instances/{id}/terminal/…
// A shared folder named "terminal" is not matched.
func isTerminalProxySubtree(path string) bool {
	idx := strings.Index(path, "/instances/")
	if idx < 0 {
		return false
	}
	rest := path[idx+len("/instances/"):]
	// After /instances/ the next segment is the ID, then /terminal/.
	if slashIdx := strings.Index(rest, "/terminal/"); slashIdx >= 0 {
		// The segment before /terminal/ must be the ID (no slashes).
		before := rest[:slashIdx]
		return !strings.Contains(before, "/")
	}
	return false
}

// isBrowserProxySubtree reports whether the path is within the browser
// proxy subtree, matched by route position: /api/instances/{id}/browser/…
func isBrowserProxySubtree(path string) bool {
	idx := strings.Index(path, "/instances/")
	if idx < 0 {
		return false
	}
	rest := path[idx+len("/instances/"):]
	if slashIdx := strings.Index(rest, "/browser/"); slashIdx >= 0 {
		before := rest[:slashIdx]
		return !strings.Contains(before, "/")
	}
	return false
}

// isSurfaceProxySubtree reports whether the path is within the extension
// surface proxy subtree, matched by route position:
// /api/instances/{id}/surfaces/{capability}/{key}/…
func isSurfaceProxySubtree(path string) bool {
	idx := strings.Index(path, "/instances/")
	if idx < 0 {
		return false
	}
	rest := path[idx+len("/instances/"):]
	if slashIdx := strings.Index(rest, "/surfaces/"); slashIdx >= 0 {
		before := rest[:slashIdx]
		return !strings.Contains(before, "/")
	}
	return false
}

// isTerminalPage reports whether the request is for the terminal page itself
// (exact path …/terminal/ or …/terminal/t/<token>/) rather than a ttyd asset.
func isTerminalPage(r *http.Request) bool {
	path := r.URL.Path
	return strings.HasSuffix(path, "/terminal/") ||
		isTokenizedPage(path, "/terminal/t/")
}

// isBrowserPage reports whether the request is for the browser page itself
// (exact path …/browser/ or …/browser/t/<token>/) rather than a noVNC asset.
func isBrowserPage(r *http.Request) bool {
	path := r.URL.Path
	return strings.HasSuffix(path, "/browser/") ||
		isTokenizedPage(path, "/browser/t/")
}

// isSurfacePage reports whether the request is for an extension surface page
// itself (exact path …/surfaces/{capability}/{key}/ or its tokenized form)
// rather than a file within the share. It matches by route position so that
// a folder named "terminal" in the share content isn't confused with the
// terminal tab.
func isSurfacePage(r *http.Request) bool {
	path := r.URL.Path
	// Bare path: /api/instances/{id}/surfaces/{capability}/{key}/
	if idx := strings.Index(path, "/surfaces/"); idx >= 0 {
		rest := path[idx+len("/surfaces/"):]
		parts := strings.SplitN(rest, "/", 3)
		if len(parts) >= 3 && parts[0] != "" && parts[1] != "" {
			afterKey := parts[2]
			if afterKey == "" || afterKey == "/" {
				return true
			}
			// Tokenized page: /surfaces/{capability}/{key}/t/{token}/
			// After SplitN, the leading / is consumed, so afterKey starts with "t/".
			if strings.HasPrefix(afterKey, "t/") || strings.HasPrefix(afterKey, "/t/") {
				tokenPrefix := afterKey
				if strings.HasPrefix(tokenPrefix, "/") {
					tokenPrefix = tokenPrefix[1:]
				}
				tokenRest := tokenPrefix[2:] // skip "t/"
				slashIdx := strings.Index(tokenRest, "/")
				if slashIdx < 0 || tokenRest[slashIdx:] == "/" {
					return true
				}
			}
		}
	}
	return false
}

// isTokenizedPage reports whether the path is the page request for a
// tokenized proxy (…/terminal/t/<token>/ or …/browser/t/<token>/).
func isTokenizedPage(path, prefix string) bool {
	idx := strings.Index(path, prefix)
	if idx < 0 {
		return false
	}
	rest := path[idx+len(prefix):]
	// The page request has the token followed by "/" or nothing.
	slashIdx := strings.Index(rest, "/")
	if slashIdx < 0 {
		return true
	}
	return rest[slashIdx:] == "/"
}

// isProxySubtreePattern reports whether pattern is one of the proxy
// subtree routes (terminal, browser, surfaces) whose tokenized paths are
// authenticated by the path token alone. Every other route ignores a
// "/terminal/t/" or "/browser/t/" segment in its path.
func isProxySubtreePattern(pattern string) bool {
	return pattern == "GET /api/instances/{id}/terminal/" ||
		pattern == "GET /api/instances/{id}/browser/" ||
		pattern == "GET /api/instances/{id}/surfaces/{capability}/{key}/"
}

// subjectRoleResolver is implemented by authenticators that can compute a
// subject's current role without a request credential -- used for the
// terminal/browser path tokens (#242), which carry only the subject.
// known is false when the subject no longer exists.
type subjectRoleResolver interface {
	RoleForSubject(subject string) (role string, known bool)
}

func restoreExemptPattern(pattern string) bool {
	switch pattern {
	case "POST /api/auth/login", "POST /api/auth/logout", "POST /api/restores", "POST /api/restores/{id}/preview", "POST /api/restores/{id}/apply", "GET /api/restores/{id}", "GET /api/restores/current", "DELETE /api/restores/{id}", "GET /api/restore-status":
		return true
	default:
		return false
	}
}
