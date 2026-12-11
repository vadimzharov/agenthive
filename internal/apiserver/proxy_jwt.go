package apiserver

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

// JWTAuthenticator implements Authenticator for auth.mode=proxy with
// trust=jwt. It verifies a signed JWT from a configured header using
// go-oidc's verifier (OIDC discovery or explicit JWKS URL).
type JWTAuthenticator struct {
	header      string
	issuer      string
	audience    string
	verifier    *oidc.IDTokenVerifier
	keySet      *refreshingKeySet
	claims      ClaimConfig
	adminGroups []string
	adminUsers  []string
	// Configured header name (lowercase) for stripCallerCredentials.
	strippedHeader string
}

// ClaimConfig holds the dotted claim paths for identity extraction.
type ClaimConfig struct {
	Subject string
	Email   string
	Name    string
	Groups  string
}

// NewJWTAuthenticator creates a JWTAuthenticator.
// If jwksURL is set, it skips OIDC discovery and uses the explicit JWKS URL.
// If issuerURL is set without jwksURL, it performs OIDC discovery.
func NewJWTAuthenticator(ctx context.Context, issuerURL, jwksURL, audience, header string, claims ClaimConfig, adminGroups, adminUsers []string) (*JWTAuthenticator, error) {
	if issuerURL == "" && jwksURL == "" {
		return nil, errors.New("one of issuerURL or jwksURL is required for JWT proxy auth")
	}

	// Discovery is used only to find jwks_uri; the key set is ours either
	// way so JWKS refetches are rate-limited (see refreshingKeySet).
	if jwksURL == "" {
		provider, err := oidc.NewProvider(ctx, issuerURL)
		if err != nil {
			return nil, fmt.Errorf("OIDC discovery failed for %s: %w", issuerURL, err)
		}
		var meta struct {
			JWKSURL string `json:"jwks_uri"`
		}
		if err := provider.Claims(&meta); err != nil || meta.JWKSURL == "" {
			return nil, fmt.Errorf("OIDC discovery for %s returned no jwks_uri", issuerURL)
		}
		jwksURL = meta.JWKSURL
	}
	keySet := newRefreshingKeySet(jwksURL, nil)
	verifier := oidc.NewVerifier(issuerURL, keySet, &oidc.Config{
		ClientID: audience,
		SupportedSigningAlgs: []string{
			"RS256", "RS384", "RS512",
			"ES256", "ES384", "ES512",
			"PS256", "PS384", "PS512",
		},
	})

	return &JWTAuthenticator{
		header:         header,
		issuer:         issuerURL,
		audience:       audience,
		verifier:       verifier,
		keySet:         keySet,
		claims:         claims,
		adminGroups:    adminGroups,
		adminUsers:     adminUsers,
		strippedHeader: strings.ToLower(header),
	}, nil
}

// Auth extracts and verifies the JWT from the configured header.
func (a *JWTAuthenticator) Auth(r *http.Request) (Identity, error) {
	token := extractJWTToken(r, a.header)
	if token == "" {
		// No credentials is normal (public routes, kubelet probes) and is
		// audited by the middleware when a route needs auth; don't log it.
		return Identity{}, errors.New("missing JWT header")
	}

	idToken, err := a.verifier.Verify(r.Context(), token)
	if err != nil {
		reason := jwtFailureReason(err)
		log.Printf("JWT auth failed: reason=%s err=%v", reason, err)
		return Identity{}, errors.New("invalid JWT token")
	}

	var claims map[string]interface{}
	if err := idToken.Claims(&claims); err != nil {
		log.Printf("JWT auth failed: reason=claim_parse_error err=%v", err)
		return Identity{}, errors.New("failed to parse JWT claims")
	}
	return a.identityFromClaims(claims)
}

func (a *JWTAuthenticator) identityFromClaims(claims map[string]interface{}) (Identity, error) {
	sub := getStringClaim(claims, a.claims.Subject)
	if sub == "" {
		log.Printf("JWT auth failed: reason=missing_subject")
		return Identity{}, errors.New("missing subject claim")
	}
	email := getStringClaim(claims, a.claims.Email)
	name := getStringClaim(claims, a.claims.Name)
	groups := getGroupsClaim(claims, a.claims.Groups)
	role := computeProxyRole(sub, email, groups, a.adminGroups, a.adminUsers)
	return Identity{
		Subject: "jwt:" + a.issuer + "#" + sub,
		Email:   email,
		Name:    name,
		Groups:  groups,
		Via:     "jwt",
		Role:    role,
	}, nil
}

// GetStrippedHeaders returns the additional header names that must be
// stripped from requests forwarded to agent pods.
func (a *JWTAuthenticator) GetStrippedHeaders() []string {
	return []string{a.strippedHeader}
}

func extractJWTToken(r *http.Request, header string) string {
	val := r.Header.Get(header)
	if val == "" {
		return ""
	}
	// For "Authorization" header, strip "Bearer " prefix.
	if strings.EqualFold(header, "Authorization") && strings.HasPrefix(val, "Bearer ") {
		return strings.TrimPrefix(val, "Bearer ")
	}
	return val
}

func getStringClaim(claims map[string]interface{}, path string) string {
	val := resolveClaimPath(claims, path)
	if val == nil {
		return ""
	}
	switch v := val.(type) {
	case string:
		return v
	case float64:
		return fmt.Sprintf("%g", v)
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", v)
	}
}

func getGroupsClaim(claims map[string]interface{}, path string) []string {
	val := resolveClaimPath(claims, path)
	if val == nil {
		return nil
	}

	switch v := val.(type) {
	case []interface{}:
		groups := make([]string, 0, len(v))
		for _, g := range v {
			if s, ok := g.(string); ok {
				groups = append(groups, s)
			}
		}
		return groups
	case string:
		// Comma-separated or space-separated.
		if strings.Contains(v, ",") {
			parts := strings.Split(v, ",")
			groups := make([]string, 0, len(parts))
			for _, p := range parts {
				p = strings.TrimSpace(p)
				if p != "" {
					groups = append(groups, p)
				}
			}
			return groups
		}
		if strings.Contains(v, " ") {
			parts := strings.Split(v, " ")
			groups := make([]string, 0, len(parts))
			for _, p := range parts {
				p = strings.TrimSpace(p)
				if p != "" {
					groups = append(groups, p)
				}
			}
			return groups
		}
		return []string{v}
	}
	return nil
}

// resolveClaimPath traverses a dotted path (e.g. "realm_access.roles")
// through the claims map.
func resolveClaimPath(claims map[string]interface{}, path string) interface{} {
	if path == "" {
		return nil
	}
	parts := strings.Split(path, ".")
	current := interface{}(claims)
	for _, part := range parts {
		switch m := current.(type) {
		case map[string]interface{}:
			current = m[part]
		default:
			return nil
		}
		if current == nil {
			return nil
		}
	}
	return current
}

func computeProxyRole(sub, email string, groups []string, adminGroups, adminUsers []string) string {
	// Check adminGroups.
	for _, g := range groups {
		for _, ag := range adminGroups {
			if g == ag {
				return "admin"
			}
		}
	}
	// Check adminUsers (case-insensitive email comparison).
	emailLower := strings.ToLower(email)
	for _, au := range adminUsers {
		if strings.ToLower(au) == emailLower {
			return "admin"
		}
	}
	// Also check subject against adminUsers (for shared-secret mode where email may be empty).
	subLower := strings.ToLower(sub)
	for _, au := range adminUsers {
		if strings.ToLower(au) == subLower {
			return "admin"
		}
	}
	return "user"
}

// jwtFailureReason maps a go-oidc verification error to a log reason, by the
// error type or go-oidc v3.21's messages (verify.go:244-322). Never matches on
// short substrings like "exp", which also appear in "expected"/"unexpected".
func jwtFailureReason(err error) string {
	var expired *oidc.TokenExpiredError
	msg := err.Error()
	switch {
	case errors.As(err, &expired):
		return "token_expired"
	case strings.Contains(msg, "issued by a different provider"):
		return "issuer_mismatch"
	case strings.Contains(msg, "expected audience"):
		return "audience_mismatch"
	case strings.Contains(msg, "before the nbf"):
		return "not_yet_valid"
	case strings.Contains(msg, "signature algorithm"), strings.Contains(msg, "not signed"):
		return "algorithm_not_allowed"
	case strings.Contains(msg, "malformed jwt"):
		return "malformed"
	case strings.Contains(msg, "rate-limited"):
		return "jwks_refetch_rate_limited"
	default:
		return "signature_invalid"
	}
}
