package apiserver

import (
	"context"
	"errors"
	"net/http"

	rolepkg "github.com/vadimzharov/agenthive/internal/role"
)

// AuthMode is the authentication mode configured for this AgentHive instance.
type AuthMode string

const (
	AuthModeNone AuthMode = "none"
	// AuthModeLocal and AuthModeProxy are reserved for future issues (#224, #225).
	AuthModeLocal AuthMode = "local"
	AuthModeProxy AuthMode = "proxy"
)

// Identity is the authenticated caller, produced by an Authenticator.
// Role is NOT part of Identity — it is computed per-request by roleFor().
type Identity struct {
	Subject     string   // stable identity string, e.g. "none:", "local:admin", "proxy:uuid"
	Email       string   // display email, may be empty
	Name        string   // display name, may be empty
	Groups      []string // group memberships (proxy mode)
	Via         string   // how the caller authenticated: "none", "local", "proxy-jwt", "proxy-secret", "api-key"
	Role        string   // pre-computed role from authenticator (used by roleFor in local/proxy mode)
	APIKeyID    string   // key ID when Via == "api-key"
	APIKeyScope string   // scope ("full" or "read-only") when Via == "api-key"
}

// Authenticator produces an Identity from an HTTP request.
type Authenticator interface {
	Auth(r *http.Request) (Identity, error)
}

// ErrNotApplicable is returned by an authenticator when the request does
// not contain credentials for that authenticator (e.g. no cookie, no
// matching header). The chain should try the next authenticator.
var ErrNotApplicable = errors.New("authenticator not applicable")

// NoneAuthenticator is the authenticator for auth.mode=none: every
// caller is an admin with no identity.
type NoneAuthenticator struct{}

func (a *NoneAuthenticator) Auth(r *http.Request) (Identity, error) {
	return Identity{Subject: "none:", Via: "none"}, nil
}

// AuthenticatorChain runs authenticators in order until one succeeds.
// If an authenticator returns an error that is NOT ErrNotApplicable, the
// chain treats it as a terminal failure (invalid credentials for that
// authenticator type) and returns the error immediately. This prevents
// fallback from an invalid API key to a session cookie.
type AuthenticatorChain struct {
	authenticators []Authenticator
}

func (c *AuthenticatorChain) RoleForSubject(subject string) (string, bool) {
	for _, authenticator := range c.authenticators {
		if resolver, ok := authenticator.(subjectRoleResolver); ok {
			if role, known := resolver.RoleForSubject(subject); known {
				return role, true
			}
		}
	}
	return "", false
}

func (c *AuthenticatorChain) Auth(r *http.Request) (Identity, error) {
	for _, a := range c.authenticators {
		id, err := a.Auth(r)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, ErrNotApplicable) {
			// Invalid credentials for this authenticator — terminal failure.
			return Identity{}, err
		}
		// Not applicable — try next authenticator.
	}
	return Identity{}, nil
}

// AccessLevel is the minimum role required for a route.
type AccessLevel int

const (
	levelUnset   = iota // zero value — invalid, causes panic on registration
	public              // no authentication required
	user                // authenticated identity required (any role)
	userFiltered        // admin passes; non-admin gets 403 until route's filter exists (#226)
	owner               // admin passes; non-admin gets 403 until owner checker registered (#226)
	admin               // admin role required
)

// roleFor computes the caller's role from their identity and the current
// auth mode. In "none" mode every caller is admin. In "local" mode the
// role comes from the adminUsers config (checked by the LocalAuthenticator
// at login time and stored in the session). In "proxy" mode (not yet
// implemented) the role comes from adminGroups config.
func roleFor(id Identity, mode AuthMode) string {
	switch mode {
	case AuthModeNone:
		return "admin"
	default:
		if id.Role != "" {
			return id.Role
		}
		return "user"
	}
}

// context keys (unexported to avoid collisions)
type contextKey int

const (
	contextKeyIdentity contextKey = iota
	contextKeyRole
)

func withIdentity(ctx context.Context, id Identity, role string) context.Context {
	ctx = context.WithValue(ctx, contextKeyIdentity, id)
	ctx = context.WithValue(ctx, contextKeyRole, role)
	return rolepkg.With(ctx, role)
}

func identityFromContext(ctx context.Context) Identity {
	if id, ok := ctx.Value(contextKeyIdentity).(Identity); ok {
		return id
	}
	return Identity{}
}

func roleFromContext(ctx context.Context) string {
	if role, ok := ctx.Value(contextKeyRole).(string); ok {
		return role
	}
	return ""
}

// ActorFrom returns the actor string for audit/stamp purposes.
// Returns "" for background writers (no identity in context).
func ActorFrom(ctx context.Context) string {
	id := identityFromContext(ctx)
	if id.Subject == "" {
		return ""
	}
	return id.Subject
}
