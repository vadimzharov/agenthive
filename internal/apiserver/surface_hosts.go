package apiserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/surfaceproxy"
	"golang.org/x/net/publicsuffix"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type surfaceHostTarget struct {
	Spec instances.StoredSpec
	Part surfaceproxy.Part
	Host string
}

type surfaceHostCacheEntry struct {
	Target surfaceHostTarget
	Claims int
}

// writeInstance writes one agent with its URL protection details, so every
// response that returns an agent reports them the same way.
func (s *Server) writeInstance(w http.ResponseWriter, r *http.Request, status int, inst *instances.Instance) {
	s.addSurfaceAuthIssues(r.Context(), inst)
	writeJSON(w, status, inst)
}

func (s *Server) addSurfaceAuthIssues(ctx context.Context, inst *instances.Instance) {
	if inst == nil {
		return
	}
	instances.DefaultSurfaceAuthModes(&inst.Spec)
	inst.Capabilities = inst.Spec.Capabilities
	inst.SurfaceAuthIssues = nil
	inst.SurfaceAuthAvailable = s.authMode != AuthModeNone && s.publicURL != ""
	if s.authMode == AuthModeNone {
		inst.SurfaceAuthReasonCode = "auth-mode-none"
		inst.SurfaceAuthReason = "AgentHive sign-in is unavailable because authentication is disabled."
	} else if s.publicURL == "" {
		inst.SurfaceAuthReasonCode = "public-url-missing"
		inst.SurfaceAuthReason = "AgentHive sign-in is unavailable because the public URL is not configured."
	} else {
		inst.SurfaceAuthReasonCode = ""
		inst.SurfaceAuthReason = ""
	}
	ideSignInWorks := false
	for _, part := range instances.AgentHiveProtectedSurfaces(inst.Spec) {
		if !part.External || part.Host == "" {
			continue
		}
		code, reason := "", ""
		supported, supportErr := true, error(nil)
		if s.authMode != AuthModeNone && s.publicURL != "" {
			supported, supportErr = s.surfaceSignInSupported(ctx, part)
		}
		if supportErr != nil {
			continue
		}
		imageUnsupported := false
		if supported && part.Capability == "code-server" && s.agentSettings != nil {
			image, imageErr := s.agentSettings.ResolvedCodeServerImage(ctx)
			if imageErr != nil {
				continue
			}
			imageUnsupported = !instances.CodeServerImageSupportsSignIn(image)
		}
		switch {
		case s.authMode == AuthModeNone:
			code = "auth-mode-none"
			reason = "AgentHive sign-in is unavailable because authentication is disabled."
		case s.publicURL == "":
			code = "public-url-missing"
			reason = "AgentHive sign-in is unavailable because the public URL is not configured."
		case !supported:
			code = "sign-in-unsupported"
			reason = "This capability definition does not support AgentHive sign-in for this URL. Choose Password or restore a definition with sign-in support."
		case imageUnsupported:
			code = "image-unsupported"
			reason = "This IDE image does not support AgentHive sign-in. Update the image on the Harness page or choose Password."
		case normalizeSurfaceHost(part.Host) == normalizeSurfaceHost(s.publicURLHost):
			code = "host-reserved"
			reason = "This host is AgentHive's own URL."
		case normalizeSurfaceHost(part.Host) == normalizeSurfaceHost(s.webhookPublicHost):
			code = "host-reserved"
			reason = "This host is reserved for webhooks."
		default:
			target, ok, err := s.surfaceTargetForHost(ctx, part.Host)
			if err != nil {
				code = "host-conflict"
				reason = "AgentHive could not verify this host."
			} else if !ok || target.Spec.ID != inst.Spec.ID || string(target.Part) != surfacePartName(part) {
				code = "host-conflict"
				reason = "This host is used by more than one agent or part."
			}
		}
		if reason != "" {
			inst.SurfaceAuthIssues = append(inst.SurfaceAuthIssues, instances.SurfaceAuthIssue{Capability: part.Capability, Key: part.Key, Code: code, Reason: reason})
		} else if part.Capability == "code-server" && part.Key == "ide" {
			ideSignInWorks = true
		}
	}
	s.setSurfaceFrameOrigins(inst, ideSignInWorks)
}

// setSurfaceFrameOrigins marks the code-server IDE as embeddable only when
// AgentHive sign-in is available and no per-surface sign-in issue applies.
// The registrable-domain check is kept in sameRegistrableDomain so the
// public-suffix-list rule is shared and testable.
func (s *Server) setSurfaceFrameOrigins(inst *instances.Instance, ideSignInWorks bool) {
	mainURL, err := url.Parse(s.publicURL)
	if err != nil || mainURL.Scheme != "https" || mainURL.Host == "" || !inst.SurfaceAuthAvailable || !ideSignInWorks {
		return
	}
	origin := mainURL.Scheme + "://" + mainURL.Host
	for i := range inst.SurfaceURLs {
		surface := &inst.SurfaceURLs[i]
		if surface.Capability != "code-server" || surface.Key != "ide" || surface.URL == "" || surface.Auth != "agenthive" {
			continue
		}
		surfaceURL, err := url.Parse(surface.URL)
		if err != nil || !sameRegistrableDomain(surfaceURL.Hostname(), mainURL.Hostname()) {
			continue
		}
		blocked := false
		for _, issue := range inst.SurfaceAuthIssues {
			if issue.Capability == surface.Capability && issue.Key == surface.Key {
				blocked = true
				break
			}
		}
		if !blocked {
			surface.FrameOrigin = origin
		}
	}
}

// sameRegistrableDomain compares hosts using the public suffix list, including
// its private section. IPs, single-label names, and public suffixes do not
// match another host; identical normalized hosts do match.
func sameRegistrableDomain(a, b string) bool {
	a, b = normalizeSurfaceHost(a), normalizeSurfaceHost(b)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if net.ParseIP(a) != nil || net.ParseIP(b) != nil || !strings.Contains(a, ".") || !strings.Contains(b, ".") {
		return false
	}
	aDomain, aErr := publicsuffix.EffectiveTLDPlusOne(a)
	bDomain, bErr := publicsuffix.EffectiveTLDPlusOne(b)
	return aErr == nil && bErr == nil && aDomain == bDomain
}

const surfaceHostCacheTTL = 5 * time.Second

// surfaceTargetForHost resolves only the agent host from an HTTP Host header.
// Stored specs are read from the provisioner's cached AgentInstance store.
func (s *Server) surfaceTargetForHost(ctx context.Context, requestHost string) (surfaceHostTarget, bool, error) {
	host := normalizeSurfaceHost(requestHost)
	if host == "" || s.authMode == AuthModeNone || s.publicURLHost == "" || host == normalizeSurfaceHost(s.webhookPublicHost) || host == normalizeSurfaceHost(s.publicURLHost) {
		return surfaceHostTarget{}, false, nil
	}
	s.surfaceHostCacheMu.Lock()
	if time.Since(s.surfaceHostCacheAt) >= surfaceHostCacheTTL || s.surfaceHostCache == nil {
		if err := s.refreshSurfaceHostCache(ctx); err != nil {
			s.surfaceHostCacheMu.Unlock()
			return surfaceHostTarget{}, false, err
		}
	}
	entry := s.surfaceHostCache[host]
	s.surfaceHostCacheMu.Unlock()
	if entry.Claims != 1 {
		return surfaceHostTarget{}, false, nil
	}
	if strings.HasPrefix(string(entry.Target.Part), "surfaces:") {
		parts := strings.SplitN(strings.TrimPrefix(string(entry.Target.Part), "surfaces:"), ":", 2)
		if len(parts) != 2 {
			return surfaceHostTarget{}, false, nil
		}
		supported, err := s.surfaceSignInSupported(ctx, instances.SurfaceAuthPart{Capability: parts[0], Key: parts[1]})
		if err != nil {
			return surfaceHostTarget{}, false, err
		}
		if !supported {
			return surfaceHostTarget{}, false, nil
		}
	} else if entry.Target.Part == surfaceproxy.WebUI {
		supported, err := s.surfaceSignInSupported(ctx, instances.SurfaceAuthPart{Capability: "agent", Key: "web-ui", AgentType: string(entry.Target.Spec.AgentType)})
		if err != nil {
			return surfaceHostTarget{}, false, err
		}
		if !supported {
			return surfaceHostTarget{}, false, nil
		}
	}
	return entry.Target, true, nil
}

func (s *Server) surfaceSignInSupported(ctx context.Context, part instances.SurfaceAuthPart) (bool, error) {
	partName := instances.SurfacePartName(part.Capability, part.Key)
	if partName == "terminal" || partName == "browser" {
		return true, nil
	}
	if part.Capability == "agent" && part.Key == "web-ui" {
		adapter, err := s.provisioner.AgentAdapter(ctx, instances.AgentType(part.AgentType))
		if errors.Is(err, instances.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return adapter == "opencode", nil
	}
	capability, err := getCapabilityCR(ctx, s.capabilityClient, s.agentSettings.Namespace(), part.Capability)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if capability.Spec.Agent == nil {
		return false, nil
	}
	condition := apiMeta.FindStatusCondition(capability.Status.Conditions, "Valid")
	if condition == nil || condition.Status != metav1.ConditionTrue {
		return false, nil
	}
	for _, surface := range capability.Spec.Agent.Surfaces {
		if surface.Key == part.Key && surface.SignIn != nil && surface.SignIn.Method == "basic" {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) refreshSurfaceHostCache(ctx context.Context) error {
	specs, err := s.provisioner.ListStoredSpecs(ctx)
	if err != nil {
		return err
	}
	s.surfaceHostCache = buildSurfaceHostCache(specs)
	s.surfaceHostCacheAt = time.Now()
	return nil
}

func buildSurfaceHostCache(specs []instances.StoredSpec) map[string]surfaceHostCacheEntry {
	cache := map[string]surfaceHostCacheEntry{}
	for _, spec := range specs {
		for _, claimedHost := range instances.ExposedHostNames(spec) {
			host := normalizeSurfaceHost(claimedHost)
			if host == "" {
				continue
			}
			entry := cache[host]
			entry.Claims++
			cache[host] = entry
		}
		for _, part := range instances.AgentHiveProtectedSurfaces(spec) {
			partName := instances.SurfacePartName(part.Capability, part.Key)
			host := normalizeSurfaceHost(part.Host)
			if !part.External || host == "" {
				continue
			}
			entry := cache[host]
			entry.Target = surfaceHostTarget{Spec: spec, Part: surfaceproxy.Part(partName), Host: host}
			cache[host] = entry
		}
	}
	return cache
}

func normalizeSurfaceHost(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(value); err == nil {
		value = host
	} else if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		value = strings.Trim(value, "[]")
	}
	return strings.TrimSuffix(strings.ToLower(value), ".")
}
