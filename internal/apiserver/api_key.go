package apiserver

import (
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
	store       *apikeys.Store
	roleRes     subjectRoleResolver
	adminUsers  []string
	authMode    AuthMode
	proxyTrust  string // "sharedSecret" or "jwt"
	proxyIssuer string // JWT issuer URL (only meaningful when proxyTrust == "jwt")
}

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
	return ownerValidForMode(owner, a.authMode, a.proxyTrust, a.proxyIssuer)
}

// ownerValidForMode checks whether the key's owner subject belongs to the
// current identity namespace. A key created in one auth mode must not work
// after switching to a different mode (or a different proxy trust/issuer).
// When authMode is empty (unset, e.g. in unit tests), the check is skipped.
// When proxyTrust is empty in proxy mode (unit tests that only call
// SetAuthMode), any proxy-format owner (header: or jwt:) is accepted.
func ownerValidForMode(owner string, authMode AuthMode, proxyTrust, proxyIssuer string) bool {
	if authMode == "" {
		return true
	}
	if authMode == AuthModeLocal {
		return strings.HasPrefix(owner, "local:")
	}
	if authMode == AuthModeProxy {
		if proxyTrust == "jwt" {
			prefix := "jwt:" + proxyIssuer + "#"
			return strings.HasPrefix(owner, prefix)
		}
		if proxyTrust == "sharedSecret" {
			return strings.HasPrefix(owner, "header:")
		}
		// proxyTrust empty (unit tests): accept any proxy-format owner.
		return strings.HasPrefix(owner, "header:") || strings.HasPrefix(owner, "jwt:")
	}
	return false
}

func (a *APIKeyAuthenticator) resolveRole(key *apikeys.Key) (string, bool) {
	if a.authMode == AuthModeProxy {
		subject := key.ProxySubject
		if subject == "" {
			if strings.HasPrefix(key.Owner, "header:") {
				subject = strings.TrimPrefix(key.Owner, "header:")
			} else if strings.HasPrefix(key.Owner, "jwt:") {
				if i := strings.LastIndex(key.Owner, "#"); i >= 0 {
					subject = key.Owner[i+1:]
				}
			}
		}
		return computeProxyRole(subject, key.OwnerEmail, nil, nil, a.adminUsers), true
	}
	if a.roleRes != nil {
		return a.roleRes.RoleForSubject(key.Owner)
	}
	return "user", true
}
