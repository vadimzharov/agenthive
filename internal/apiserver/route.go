package apiserver

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/vadimzharov/agenthive/internal/actor"
)

// routeEntry is one registered route with its access level and optional
// sensitive-read flag.
type routeEntry struct {
	pattern       string
	level         AccessLevel
	handler       http.HandlerFunc
	sensitiveRead bool
}

// route registers a route with the given access level.
// Panics if level is levelUnset (zero value).
func (s *Server) route(pattern string, level AccessLevel, handler http.HandlerFunc) {
	if level == levelUnset {
		panic(fmt.Sprintf("route %q registered without an access level", pattern))
	}
	s.routeEntries = append(s.routeEntries, routeEntry{pattern: pattern, level: level, handler: handler})
	s.mux.Handle(pattern, s.makeMiddleware(pattern, level, false, handler))
}

// routeSensitive registers a route with the sensitive-read flag set,
// so the audit logger marks it as a sensitive read.
func (s *Server) routeSensitive(pattern string, level AccessLevel, handler http.HandlerFunc) {
	if level == levelUnset {
		panic(fmt.Sprintf("route %q registered without an access level", pattern))
	}
	s.routeEntries = append(s.routeEntries, routeEntry{pattern: pattern, level: level, handler: handler, sensitiveRead: true})
	s.mux.Handle(pattern, s.makeMiddleware(pattern, level, true, handler))
}

// makeMiddleware builds the middleware chain for a route.
func (s *Server) makeMiddleware(pattern string, level AccessLevel, sensitiveRead bool, handler http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. Authenticate
		id, _ := s.authenticator.Auth(r)

		// 2. Compute role
		role := roleFor(id, s.authMode)

		// 3. Generate request ID
		reqID := generateRequestID()

		// 4. Build context with identity, role, request ID, and actor
		ctx := withRequestID(r.Context(), reqID)
		ctx = withIdentity(ctx, id, role)
		ctx = actor.With(ctx, id.Subject)
		r = r.WithContext(ctx)

		// 5. Authorize
		if !authorize(level, role) {
			writeError(w, http.StatusForbidden, errors.New("forbidden"))
			if s.auditLogger != nil {
				s.auditLogger.Log(s.auditRecord(r, id, role, http.StatusForbidden, sensitiveRead))
			}
			return
		}

		// 6. Wrap ResponseWriter
		srw := &statusResponseWriter{ResponseWriter: w, recorded: false}

		// 7. Run handler
		handler(srw, r)

		// 8. Audit (if not already emitted by Hijack)
		if srw.status > 0 && !srw.audited {
			if s.auditLogger != nil {
				s.auditLogger.Log(s.auditRecord(r, id, role, srw.status, sensitiveRead))
			}
		}
	})
}

// authorize checks whether the caller's role meets the route's access level.
func authorize(level AccessLevel, role string) bool {
	switch level {
	case public:
		return true
	case user:
		return true
	case userFiltered:
		return role == "admin"
	case owner:
		return role == "admin"
	case admin:
		return role == "admin"
	default:
		return false
	}
}

// statusResponseWriter wraps http.ResponseWriter to capture the status code
// and support Hijack, Flush, Unwrap, and ReadFrom.
type statusResponseWriter struct {
	http.ResponseWriter
	status   int
	recorded bool
	audited  bool
}

func (sr *statusResponseWriter) WriteHeader(code int) {
	if sr.recorded {
		return
	}
	sr.status = code
	sr.recorded = true
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusResponseWriter) Write(b []byte) (int, error) {
	if !sr.recorded {
		sr.status = http.StatusOK
		sr.recorded = true
	}
	return sr.ResponseWriter.Write(b)
}

func (sr *statusResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if !sr.recorded {
		sr.status = http.StatusSwitchingProtocols
		sr.recorded = true
	}
	sr.audited = true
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

// ReadFrom delegates to the underlying writer if it implements io.ReaderFrom.
func (sr *statusResponseWriter) ReadFrom(r interface{}) (int64, error) {
	type readerFrom interface {
		ReadFrom(interface{}) (int64, error)
	}
	if rf, ok := sr.ResponseWriter.(readerFrom); ok {
		return rf.ReadFrom(r)
	}
	return 0, fmt.Errorf("ReadFrom not supported")
}

// auditRecord builds an AuditRecord from the request and route info.
func (s *Server) auditRecord(r *http.Request, id Identity, role string, status int, sensitive bool) AuditRecord {
	rec := AuditRecord{
		RequestID: requestIDFromContext(r.Context()),
		Client:    r.RemoteAddr,
		Action:    fmt.Sprintf("%s %s", r.Method, r.URL.Path),
		Status:    status,
		Sensitive: sensitive,
	}
	rec.Actor.Subject = id.Subject
	rec.Actor.Role = role
	rec.Actor.Via = id.Via

	// Derive target from path.
	targetKind := ""
	targetName := ""
	targetID := ""

	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, "/api/instances/"):
		targetKind = "instance"
		targetName = r.PathValue("name")
	case strings.HasPrefix(path, "/api/saved-configs"):
		targetKind = "saved-config"
		targetName = r.PathValue("name")
	case strings.HasPrefix(path, "/api/credentials"):
		targetKind = "credential"
		targetName = r.PathValue("name")
	case strings.HasPrefix(path, "/api/custom-skills"):
		targetKind = "custom-skill"
		targetName = r.PathValue("name")
	case strings.HasPrefix(path, "/api/repositories"):
		targetKind = "repository"
		targetID = r.PathValue("id")
	case strings.HasPrefix(path, "/api/settings"):
		targetKind = "setting"
		targetName = strings.TrimPrefix(path, "/api/settings/")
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

// isTerminalPage reports whether the request is for the terminal page itself
// (exact path …/terminal/) rather than a ttyd asset.
func isTerminalPage(r *http.Request) bool {
	return strings.HasSuffix(r.URL.Path, "/terminal/")
}

// isBrowserPage reports whether the request is for the browser page itself
// (exact path …/browser/) rather than a noVNC asset.
func isBrowserPage(r *http.Request) bool {
	return strings.HasSuffix(r.URL.Path, "/browser/")
}
