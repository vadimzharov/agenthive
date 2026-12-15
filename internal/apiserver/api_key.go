package apiserver

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/vadimzharov/agenthive/internal/apikeys"
)

// APIKeyAuthenticator implements Authenticator for API key bearer tokens.
// It is placed first in the authenticator chain so ahk_ tokens are
// resolved before session cookies or proxy JWTs.
type APIKeyAuthenticator struct {
	store            *apikeys.Store
	roleRes          subjectRoleResolver
	adminUsers       []string
	authMode         AuthMode
	proxyTrust       string // "sharedSecret" or "jwt"
	proxyIssuer      string // JWT issuer URL (only meaningful when proxyTrust == "jwt")
	instanceResolver InstanceKeyResolver
	localAndOIDC     bool
}

type InstanceKeyResolution struct {
	Owner, Email, ParentID string
	ChildrenSource         string
	ChildTemplates         []string
	Enabled, Exists        bool
}

type instanceKeyResolutionContextKey struct{}

func withInstanceKeyResolution(ctx context.Context, resolution InstanceKeyResolution, valid bool) context.Context {
	return context.WithValue(ctx, instanceKeyResolutionContextKey{}, struct {
		Resolution InstanceKeyResolution
		Valid      bool
	}{resolution, valid})
}

func instanceKeyResolutionFromContext(ctx context.Context) (InstanceKeyResolution, bool, bool) {
	value, ok := ctx.Value(instanceKeyResolutionContextKey{}).(struct {
		Resolution InstanceKeyResolution
		Valid      bool
	})
	return value.Resolution, value.Valid, ok
}

type InstanceKeyResolver interface {
	ResolveInstanceKey(context.Context, string) (InstanceKeyResolution, error)
}

func (a *APIKeyAuthenticator) SetInstanceResolver(r InstanceKeyResolver) { a.instanceResolver = r }

// NewAPIKeyAuthenticator creates a new API key authenticator.
// Pass localAuth for local mode (role resolved per-request from htpasswd cache).
// Proxy mode uses stored proxy subject/email metadata and the configured admin users.
func NewAPIKeyAuthenticator(store *apikeys.Store, roleRes subjectRoleResolver, adminUsers []string) *APIKeyAuthenticator {
	return &APIKeyAuthenticator{
		store:      store,
		roleRes:    roleRes,
		adminUsers: adminUsers,
	}
}

// SetProxyConfig sets the proxy trust type and issuer for cross-mode key
// validation. Only meaningful when authMode is proxy.
func (a *APIKeyAuthenticator) SetProxyConfig(trust, issuer string) {
	a.proxyTrust = trust
	a.proxyIssuer = issuer
}

func (a *APIKeyAuthenticator) SetAuthMode(mode AuthMode) {
	a.authMode = mode
}

func (a *APIKeyAuthenticator) SetLocalAndOIDC(enabled bool) { a.localAndOIDC = enabled }

// Auth extracts the API key from the Authorization header and validates it.
// Returns ErrNotApplicable when the request does not contain an API key
// (no Authorization header, or non-ahk_ bearer). Returns a terminal error
// for invalid/malformed/expired keys.
func (a *APIKeyAuthenticator) Auth(r *http.Request) (Identity, error) {
	val := r.Header.Get("Authorization")
	if val == "" {
		return Identity{}, ErrNotApplicable
	}

	// Must be "Bearer ahk_..."
	if !strings.HasPrefix(val, "Bearer ") {
		return Identity{}, ErrNotApplicable
	}
	keyValue := strings.TrimPrefix(val, "Bearer ")

	// Must start with ahk_
	if !strings.HasPrefix(keyValue, apikeys.KeyPrefix) {
		return Identity{}, ErrNotApplicable
	}

	id, secret, ok := apikeys.ParseKey(keyValue)
	if !ok {
		return Identity{}, errors.New("invalid API key")
	}

	key, err := a.store.Get(r.Context(), id, secret)
	if err != nil {
		if errors.Is(err, apikeys.ErrNotFound) || errors.Is(err, apikeys.ErrInvalidKey) || errors.Is(err, apikeys.ErrExpired) {
			return Identity{}, errors.New("invalid API key")
		}
		return Identity{}, errors.New("invalid API key")
	}

	instanceID := ""
	if key.Scope == apikeys.ScopeInstance {
		instanceID = key.Instance
		if instanceID == "" || a.instanceResolver == nil {
			return Identity{}, errors.New("invalid API key")
		}
		resolved, err := a.instanceResolver.ResolveInstanceKey(r.Context(), instanceID)
		if err != nil || !resolved.Exists || !resolved.Enabled || resolved.Owner == "" {
			return Identity{}, errors.New("invalid API key")
		}
		key.Owner, key.OwnerEmail = resolved.Owner, resolved.Email
	}

	// Check that the key's owner belongs to the current identity namespace.
	// After an auth.mode switch (or proxy trust/issuer change), keys from the
	// old identity system must be invalidated.
	if !a.ownerValidForMode(key.Owner) {
		log.Printf("api-key: key %s owner %q not valid for auth mode %s", id, key.Owner, a.authMode)
		return Identity{}, errors.New("invalid API key")
	}

	// Resolve role from owner
	role, known := a.resolveRole(key)
	if !known {
		return Identity{}, errors.New("invalid API key")
	}

	return Identity{
		Subject:     key.Owner,
		Email:       key.OwnerEmail,
		Via:         "api-key",
		Role:        role,
		APIKeyID:    id,
		APIKeyScope: string(key.Scope),
		Instance:    instanceID,
	}, nil
}

func (a *APIKeyAuthenticator) RoleForSubject(subject string) (string, bool) {
	if a.roleRes != nil {
		return a.roleRes.RoleForSubject(subject)
	}
	return "", false
}

// ownerValidForMode checks whether the key's owner subject belongs to the
// current identity namespace. A key created in one auth mode must not work
// after switching to a different mode (or a different proxy trust/issuer).
func (a *APIKeyAuthenticator) ownerValidForMode(owner string) bool {
	if a.localAndOIDC {
		return strings.HasPrefix(owner, "local:") || ownerValidForMode(owner, AuthModeOIDC, "jwt", a.proxyIssuer)
	}
	return ownerValidForMode(owner, a.authMode, a.proxyTrust, a.proxyIssuer)
}

// ownerValidForMode checks whether the key's owner subject belongs to the
// current identity namespace. A key created in one auth mode must not work
// after switching to a different mode (or a different proxy trust/issuer).
// Returns false for an empty or unknown mode (fail closed), and for proxy
// mode with an empty or unknown trust.
func ownerValidForMode(owner string, authMode AuthMode, proxyTrust, proxyIssuer string) bool {
	if authMode == "" || authMode == AuthModeNone {
		return false
	}
	if authMode == AuthModeLocal {
		return strings.HasPrefix(owner, "local:")
	}
	if authMode == AuthModeOIDC {
		return proxyTrust == "jwt" && proxyIssuer != "" && strings.HasPrefix(owner, "jwt:"+proxyIssuer+"#")
	}
	if authMode == AuthModeProxy {
		if proxyTrust == "jwt" && proxyIssuer != "" {
			prefix := "jwt:" + proxyIssuer + "#"
			return strings.HasPrefix(owner, prefix)
		}
		if proxyTrust == "sharedSecret" {
			return strings.HasPrefix(owner, "header:")
		}
		return false
	}
	return false
}

func (a *APIKeyAuthenticator) resolveRole(key *apikeys.Key) (string, bool) {
	if a.localAndOIDC {
		if strings.HasPrefix(key.Owner, "local:") {
			return a.roleRes.RoleForSubject(key.Owner)
		}
		return resolveOwnerRole(AuthModeOIDC, key.Owner, key.ProxySubject, key.OwnerEmail, key.OwnerEmailVerified, nil, a.adminUsers)
	}
	return resolveOwnerRole(a.authMode, key.Owner, key.ProxySubject, key.OwnerEmail, key.OwnerEmailVerified, a.roleRes, a.adminUsers)
}

// resolveOwnerRole is the single source of current owner roles for personal API keys
// and owner-scoped webhook validation.
func resolveOwnerRole(mode AuthMode, owner, proxySubject, ownerEmail string, emailVerified bool, roleRes subjectRoleResolver, adminUsers []string) (string, bool) {
	if mode == AuthModeNone {
		return "admin", true
	}
	if mode == AuthModeProxy || mode == AuthModeOIDC {
		subject := proxySubject
		if subject == "" {
			if strings.HasPrefix(owner, "header:") {
				subject = strings.TrimPrefix(owner, "header:")
			} else if strings.HasPrefix(owner, "jwt:") {
				if i := strings.LastIndex(owner, "#"); i >= 0 {
					subject = owner[i+1:]
				}
			}
		}
		roleEmail := ownerEmail
		if mode == AuthModeOIDC && !emailVerified {
			roleEmail = ""
		}
		return computeProxyRole(subject, roleEmail, nil, nil, adminUsers), true
	}
	if roleRes != nil {
		return roleRes.RoleForSubject(owner)
	}
	return "user", true
}
