package apiserver

import (
	"crypto/hmac"
	"errors"
	"log"
	"net/http"
	"strings"
)

// SharedSecretAuthenticator implements Authenticator for auth.mode=proxy
// with trust=sharedSecret. It validates a shared secret from a configured
// header and extracts identity from proxy-injected headers.
type SharedSecretAuthenticator struct {
	secret       []byte
	userHeader   string
	emailHeader  string
	groupsHeader string
	authHeader   string
	adminGroups  []string
	adminUsers   []string
	// Stripped header names for stripCallerCredentials.
	strippedHeaders []string
}

// NewSharedSecretAuthenticator creates a SharedSecretAuthenticator.
func NewSharedSecretAuthenticator(secret []byte, authHeader, userHeader, emailHeader, groupsHeader string, adminGroups, adminUsers []string) *SharedSecretAuthenticator {
	stripped := make([]string, 0, 4)
	stripped = append(stripped, strings.ToLower(authHeader))
	if userHeader != "" {
		stripped = append(stripped, strings.ToLower(userHeader))
	}
	if emailHeader != "" {
		stripped = append(stripped, strings.ToLower(emailHeader))
	}
	if groupsHeader != "" {
		stripped = append(stripped, strings.ToLower(groupsHeader))
	}

	return &SharedSecretAuthenticator{
		secret:          secret,
		authHeader:      authHeader,
		userHeader:      userHeader,
		emailHeader:     emailHeader,
		groupsHeader:    groupsHeader,
		adminGroups:     adminGroups,
		adminUsers:      adminUsers,
		strippedHeaders: stripped,
	}
}

// Auth validates the shared secret and extracts identity from headers.
func (a *SharedSecretAuthenticator) Auth(r *http.Request) (Identity, error) {
	// Verify shared secret.
	authVal := r.Header.Get(a.authHeader)
	if authVal == "" {
		// No credentials is normal (public routes, kubelet probes) and is
		// audited by the middleware when a route needs auth; don't log it.
		return Identity{}, errors.New("missing auth header")
	}

	if !hmac.Equal([]byte(authVal), a.secret) {
		log.Printf("shared-secret auth failed: reason=shared_secret_mismatch")
		return Identity{}, errors.New("invalid auth header")
	}

	// Extract identity from headers.
	user := r.Header.Get(a.userHeader)
	if user == "" {
		log.Printf("shared-secret auth failed: reason=missing_user_header header=%s", a.userHeader)
		return Identity{}, errors.New("missing user header")
	}

	email := r.Header.Get(a.emailHeader)
	groups := parseGroupsHeader(r.Header.Get(a.groupsHeader))

	role := computeProxyRole(user, email, groups, a.adminGroups, a.adminUsers)

	return Identity{
		Subject: "header:" + user,
		Email:   email,
		Groups:  groups,
		Via:     "header",
		Role:    role,
	}, nil
}

// GetStrippedHeaders returns the additional header names that must be
// stripped from requests forwarded to agent pods.
func (a *SharedSecretAuthenticator) GetStrippedHeaders() []string {
	return a.strippedHeaders
}

func parseGroupsHeader(val string) []string {
	if val == "" {
		return nil
	}
	if strings.Contains(val, ",") {
		parts := strings.Split(val, ",")
		groups := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				groups = append(groups, p)
			}
		}
		return groups
	}
	if strings.Contains(val, " ") {
		parts := strings.Split(val, " ")
		groups := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				groups = append(groups, p)
			}
		}
		return groups
	}
	return []string{val}
}
