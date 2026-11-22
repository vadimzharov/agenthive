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
	roleRes    subjectRoleResolver // local mode: resolves role from subject
	adminUsers []string            // proxy mode: admin users list
}

// NewAPIKeyAuthenticator creates a new API key authenticator.
// Pass localAuth for local mode (role resolved per-request from htpasswd cache).
// Pass nil for proxy mode (role resolved from adminUsers list).
func NewAPIKeyAuthenticator(store *apikeys.Store, roleRes subjectRoleResolver, adminUsers []string) *APIKeyAuthenticator {
	return &APIKeyAuthenticator{
		store:      store,
		roleRes:    roleRes,
		adminUsers: adminUsers,
	}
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
	role, known := a.resolveRole(key.Owner)
	if !known {
		return Identity{}, errors.New("invalid API key")
	}

	return Identity{
		Subject:     key.Owner,
		Via:         "api-key",
		Role:        role,
		APIKeyID:    id,
		APIKeyScope: string(key.Scope),
	}, nil
}

func (a *APIKeyAuthenticator) resolveRole(ownerSubject string) (string, bool) {
	if a.roleRes != nil {
		return a.roleRes.RoleForSubject(ownerSubject)
	}
	// Proxy mode: role is admin only if owner is in adminUsers.
	for _, u := range a.adminUsers {
		if u == ownerSubject {
			return "admin", true
		}
	}
	return "user", true
}
