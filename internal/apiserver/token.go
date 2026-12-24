package apiserver

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ProxyTokenLifetime is the default duration a proxy token remains valid.
const ProxyTokenLifetime = 12 * time.Hour

// ProxyTokenLifetimeProxyMode is the shorter token lifetime for proxy mode.
// In proxy mode the role is frozen in the token for its lifetime, so a
// shorter window means role changes (e.g. removal from admin group) take
// effect faster. The UI re-mints on every tab open, so this is invisible.
const ProxyTokenLifetimeProxyMode = 1 * time.Hour

// ProxyTokenClaims holds the claims embedded in a proxy token.
// JSON tags use compact field names to keep the token small.
type ProxyTokenClaims struct {
	InstanceID string `json:"i"`           // instance ID the token is bound to
	Subject    string `json:"s"`           // caller subject (e.g. "none:")
	Expiry     int64  `json:"e"`           // Unix timestamp
	Role       string `json:"r,omitempty"` // caller role (proxy mode only)
	Part       string `json:"p,omitempty"` // terminal or browser surface
}

// MintProxyToken creates a signed token for the given instance ID and subject.
// Format: base64url(payload).base64url(HMAC-SHA256(key, base64url(payload)))
func MintProxyToken(key []byte, instanceID, subject string) string {
	return MintProxyTokenWithRole(key, instanceID, subject, "", ProxyTokenLifetime)
}

// MintProxyTokenWithRole creates a signed token with an explicit role and lifetime.
// Used by proxy mode to freeze the caller's role in the token.
func MintProxyTokenWithRole(key []byte, instanceID, subject, role string, lifetime time.Duration) string {
	return mintProxyToken(key, instanceID, subject, role, lifetime, "")
}

func mintProxyToken(key []byte, instanceID, subject, role string, lifetime time.Duration, part string) string {
	claims := ProxyTokenClaims{
		InstanceID: instanceID,
		Subject:    subject,
		Expiry:     time.Now().Add(lifetime).Unix(),
		Role:       role,
		Part:       part,
	}
	payload, _ := json.Marshal(claims)
	payloadB64 := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmacSHA256(key, []byte(payloadB64))
	macB64 := base64.RawURLEncoding.EncodeToString(mac)
	return payloadB64 + "." + macB64
}

// mintTokenForMode creates a token with the correct lifetime and role
// for the given auth mode. In proxy and OIDC modes the role is frozen in
// the token and the lifetime is shorter (1h vs 12h).
func mintTokenForMode(key []byte, authMode string, instanceID, subject, role string) string {
	return mintTokenForIdentity(key, authMode, instanceID, subject, role, false)
}

func mintTokenForIdentity(key []byte, authMode string, instanceID, subject, role string, localAccountsEnabled bool) string {
	return mintTokenForSurface(key, authMode, instanceID, subject, role, localAccountsEnabled, "")
}

func mintTokenForSurface(key []byte, authMode string, instanceID, subject, role string, localAccountsEnabled bool, part string) string {
	if authMode == "oidc" && localAccountsEnabled && strings.HasPrefix(subject, "local:") {
		return mintProxyToken(key, instanceID, subject, "", ProxyTokenLifetime, part)
	}
	if authMode == "proxy" || authMode == "oidc" {
		return mintProxyToken(key, instanceID, subject, role, ProxyTokenLifetimeProxyMode, part)
	}
	return mintProxyToken(key, instanceID, subject, "", ProxyTokenLifetime, part)
}

// ValidateProxyToken verifies the token signature and returns the claims.
// Returns ErrTokenExpired if the token has expired, or a generic error for
// other validation failures (bad format, wrong MAC, etc.).
var ErrTokenExpired = errors.New("proxy token expired")

func ValidateProxyToken(key []byte, token string) (ProxyTokenClaims, error) {
	var claims ProxyTokenClaims

	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return claims, errors.New("invalid token format")
	}

	payloadB64, macB64 := parts[0], parts[1]

	// Verify MAC first (constant-time comparison).
	expectedMAC := hmacSHA256(key, []byte(payloadB64))
	actualMAC, err := base64.RawURLEncoding.DecodeString(macB64)
	if err != nil {
		return claims, errors.New("invalid token format")
	}
	if !hmac.Equal(expectedMAC, actualMAC) {
		return claims, errors.New("invalid token signature")
	}

	// Decode payload.
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return claims, errors.New("invalid token format")
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return claims, errors.New("invalid token payload")
	}

	// Check expiry.
	if time.Now().Unix() > claims.Expiry {
		return claims, ErrTokenExpired
	}

	return claims, nil
}

// hmacSHA256 returns the HMAC-SHA256 of msg using key.
func hmacSHA256(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(msg)
	return mac.Sum(nil)
}

// ExtractTokenFromPath finds the token in a path like
// /api/instances/{name}/terminal/t/<token>/… or
// /api/instances/{name}/browser/t/<token>/….
// Returns the token and the remaining subpath after stripping it.
func ExtractTokenFromPath(path string) (token, subpath string, ok bool) {
	for _, kind := range []string{"/terminal/t/", "/browser/t/"} {
		idx := strings.Index(path, kind)
		if idx < 0 {
			continue
		}
		start := idx + len(kind)
		rest := path[start:]
		slashIdx := strings.Index(rest, "/")
		if slashIdx < 0 {
			token = rest
			subpath = "/"
			return token, subpath, true
		}
		token = rest[:slashIdx]
		subpath = rest[slashIdx:]
		if subpath == "" {
			subpath = "/"
		}
		return token, subpath, true
	}
	return "", "", false
}

func proxyTokenPart(path string) string {
	for _, part := range []string{"terminal", "browser"} {
		if strings.Contains(path, "/"+part+"/t/") {
			return part
		}
	}
	return ""
}

// ProxyTokenRedirectPath builds the 302 redirect URL from a bare path like
// /api/instances/{name}/terminal/ to /api/instances/{name}/terminal/t/<token>/.
func ProxyTokenRedirectPath(barePath, token string) string {
	for _, kind := range []string{"/terminal/", "/browser/"} {
		idx := strings.Index(barePath, kind)
		if idx < 0 {
			continue
		}
		prefix := barePath[:idx+len(kind)-1] // strip trailing slash
		return prefix + "/t/" + token + "/"
	}
	return ""
}

// TokenBoundToInstance checks that the token is bound to the correct instance.
func TokenBoundToInstance(claims ProxyTokenClaims, instanceID string) bool {
	return claims.InstanceID == instanceID
}

// ProxyTokenExpiredBody is the plain-text body returned when a token has
// expired (401). It tells the user to reload the tab.
const ProxyTokenExpiredBody = "Proxy token expired. Reload the tab to get a fresh token."

// ProxyTokenInvalidBody is the plain-text body returned when a token is
// invalid (401).
const ProxyTokenInvalidBody = "Invalid proxy token."

// ProxyTokenWrongInstanceBody is the plain-text body returned when a token
// is valid but not bound to this instance (403).
const ProxyTokenWrongInstanceBody = "Proxy token is not valid for this instance."

// stripTokenFromPath removes the /t/<token> segment from a tokenized path,
// returning the bare path for forwarding to the upstream.
func stripTokenFromPath(path string) string {
	for _, kind := range []string{"/terminal/t/", "/browser/t/"} {
		idx := strings.Index(path, kind)
		if idx < 0 {
			continue
		}
		// bareKind is "/terminal/" or "/browser/" (len(kind)-2 chars)
		bareKind := kind[:len(kind)-2]
		before := path[:idx] + bareKind
		rest := path[idx+len(kind):]
		slashIdx := strings.Index(rest, "/")
		if slashIdx < 0 {
			return before
		}
		// rest[slashIdx] is '/' — skip it to avoid double slash
		return before + rest[slashIdx+1:]
	}
	return path
}
