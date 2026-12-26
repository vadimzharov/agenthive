// Package surfaceproxy contains the shared upstream resolution and request
// credential handling used by AgentHive's proxied agent surfaces.
package surfaceproxy

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
)

type Part string

const (
	Terminal Part = "terminal"
	Browser  Part = "browser"
	WebUI    Part = "web-ui"
)

// Target describes the Service and generated credentials needed to proxy a
// surface request. The terminal and browser resolve independently in the
// provisioner because their credentials and Services are stored differently.
type Target struct {
	Namespace   string
	ServiceName string
	AuthHeader  string
}

type resolver interface {
	ResolveTerminalTargetByID(context.Context, string) (instances.TerminalTarget, error)
	ResolveBrowserTargetByID(context.Context, string) (instances.BrowserTarget, error)
	ResolveWebUITargetByID(context.Context, string) (instances.TerminalTarget, error)
}

// Resolve finds the requested surface's upstream and generated credentials.
func Resolve(ctx context.Context, p resolver, id string, part Part) (Target, error) {
	switch part {
	case Terminal:
		t, err := p.ResolveTerminalTargetByID(ctx, id)
		return Target{Namespace: t.Namespace, ServiceName: t.ServiceName, AuthHeader: t.AuthHeader}, err
	case Browser:
		t, err := p.ResolveBrowserTargetByID(ctx, id)
		credentials := base64.StdEncoding.EncodeToString([]byte(t.Username + ":" + t.Password))
		return Target{Namespace: t.Namespace, ServiceName: "browser", AuthHeader: "Basic " + credentials}, err
	case WebUI:
		t, err := p.ResolveWebUITargetByID(ctx, id)
		return Target{Namespace: t.Namespace, ServiceName: t.ServiceName, AuthHeader: t.AuthHeader}, err
	default:
		return Target{}, instances.ErrNotFound
	}
}

var fixedCredentialHeaders = []string{
	"cookie", "authorization", "proxy-authorization", "x-forwarded-user",
	"x-forwarded-email", "x-forwarded-groups", "x-forwarded-preferred-username",
	"x-forwarded-access-token", "remote-user", "remote-email", "remote-groups",
	"remote-name", "cf-access-jwt-assertion", "cf-access-authenticated-user-email",
	"x-pomerium-jwt-assertion", "x-agenthive-proxy-auth",
}

var credentialPrefixes = []string{"x-auth-request-", "tailscale-user-"}
var extraCredentialHeaders []string

// SetExtraCredentialHeaders adds identity headers from the configured
// authenticator to the shared stripping policy.
func SetExtraCredentialHeaders(headers []string) {
	extraCredentialHeaders = append([]string(nil), headers...)
}

// StripCallerCredentials removes caller credentials before forwarding upstream.
func StripCallerCredentials(h http.Header) {
	for _, name := range fixedCredentialHeaders {
		h.Del(name)
	}
	for _, name := range extraCredentialHeaders {
		h.Del(name)
	}
	for key := range h {
		lower := strings.ToLower(key)
		for _, prefix := range credentialPrefixes {
			if strings.HasPrefix(lower, prefix) {
				h.Del(key)
				break
			}
		}
	}
}
