package apiserver

import (
	"net/http"
	"strings"
)

// stripHeaders is the list of caller credential headers that must never
// reach an agent pod through the terminal or browser proxies.
//
// This is the fixed list; #225 will append configured header names
// (e.g. auth.proxy.sharedSecret.userHeader) at runtime.
var stripHeaders = []string{
	"cookie",
	"authorization",
	"proxy-authorization",
	"x-forwarded-user",
	"x-forwarded-email",
	"x-forwarded-groups",
	"x-forwarded-preferred-username",
	"x-forwarded-access-token",
	"remote-user",
	"remote-email",
	"remote-groups",
	"remote-name",
	"cf-access-jwt-assertion",
	"cf-access-authenticated-user-email",
	"x-pomerium-jwt-assertion",
	"x-agenthive-proxy-auth",
}

// stripPrefixes are header name prefixes (lowercase) that indicate
// caller credentials and must be stripped.
var stripPrefixes = []string{
	"x-auth-request-",
	"tailscale-user-",
}

// stripCallerCredentials removes caller-sent credential, identity, and
// session headers from h so they never leak to an upstream agent pod.
// Call this after the reverse proxy's baseDirector has cloned the
// request headers, and before injecting upstream auth.
//
// X-Forwarded-For is intentionally NOT stripped (standard proxy
// behavior, carries client IP). Forwarded, X-Forwarded-Host and
// X-Forwarded-Proto are not credentials and are also left alone.
func stripCallerCredentials(h http.Header) {
	for _, name := range stripHeaders {
		h.Del(name)
	}
	for key := range h {
		lower := strings.ToLower(key)
		for _, prefix := range stripPrefixes {
			if strings.HasPrefix(lower, prefix) {
				h.Del(key)
				break
			}
		}
	}
}
