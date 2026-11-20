package apiserver

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// ProxyTokenLifetime is the duration a proxy token remains valid.
const ProxyTokenLifetime = 12 * time.Hour

// ProxyTokenClaims holds the claims embedded in a proxy token.
type ProxyTokenClaims struct {
	InstanceID string // instance ID the token is bound to
	Subject    string // caller subject (e.g. "none:")
	Expiry     int64  // Unix timestamp
}

// MintProxyToken creates a signed token for the given instance ID and subject.
// Format: base64url(payload).base64url(HMAC-SHA256(key, base64url(payload)))
func MintProxyToken(key []byte, instanceID, subject string) string {
	claims := ProxyTokenClaims{
		InstanceID: instanceID,
		Subject:    subject,
		Expiry:     time.Now().Add(ProxyTokenLifetime).Unix(),
	}
	payload, _ := json.Marshal(claims)
	payloadB64 := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmacSHA256(key, []byte(payloadB64))
	macB64 := base64.RawURLEncoding.EncodeToString(mac)
	return payloadB64 + "." + macB64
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

// ProxyTokenAuthenticator implements Authenticator for the tokenized proxy
// routes (…/terminal/t/<token>/ and …/browser/t/<token>/). It extracts the
// token from the URL path and validates it against the signing key.
type ProxyTokenAuthenticator struct {
	key []byte
}

func NewProxyTokenAuthenticator(key []byte) *ProxyTokenAuthenticator {
	return &ProxyTokenAuthenticator{key: key}
}

func (a *ProxyTokenAuthenticator) Auth(r *http.Request) (Identity, error) {
	token := r.PathValue("token")
	if token == "" {
		return Identity{}, errors.New("no token in path")
	}

	claims, err := ValidateProxyToken(a.key, token)
	if err != nil {
		if errors.Is(err, ErrTokenExpired) {
			return Identity{}, err
		}
		return Identity{}, errors.New("invalid token")
	}

	return Identity{
		Subject: claims.Subject,
		Via:     "proxy-token",
	}, nil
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
