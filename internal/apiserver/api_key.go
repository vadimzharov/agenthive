package apiserver

import (
	"errors"
	"net/http"
	"strings"

	"github.com/vadimzharov/agenthive/internal/apikeys"
)

// APIKeyAuthenticator implements Authenticator for API key bearer tokens.
// It is placed first in the authenticator chain so ahk_ tokens are
// resolved before session cookies or proxy JWTs.
type APIKeyAuthenticator struct {
	store      *apikeys.Store
	roleRes    subjectRoleResolver
	adminUsers []string
	authMode   AuthMode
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
