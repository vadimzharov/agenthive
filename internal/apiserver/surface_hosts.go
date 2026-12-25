package apiserver

import (
	"context"
	"net"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/surfaceproxy"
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

const surfaceHostCacheTTL = 5 * time.Second

// surfaceTargetForHost resolves only the agent host from an HTTP Host header.
// Stored specs are read from the provisioner's cached AgentInstance store.
func (s *Server) surfaceTargetForHost(ctx context.Context, requestHost string) (surfaceHostTarget, bool, error) {
	host := normalizeSurfaceHost(requestHost)
	if host == "" || s.authMode == AuthModeNone || s.publicURLHost == "" || host == normalizeSurfaceHost(s.webhookPublicHost) || host == normalizeSurfaceHost(s.publicURLHost) {
		return surfaceHostTarget{}, false, nil
	}
	s.surfaceHostCacheMu.Lock()
	defer s.surfaceHostCacheMu.Unlock()
	if time.Since(s.surfaceHostCacheAt) >= surfaceHostCacheTTL || s.surfaceHostCache == nil {
		if err := s.refreshSurfaceHostCache(ctx); err != nil {
			return surfaceHostTarget{}, false, err
		}
	}
	entry := s.surfaceHostCache[host]
	if entry.Claims != 1 {
		return surfaceHostTarget{}, false, nil
	}
	return entry.Target, true, nil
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
			partName := ""
			if part.Capability == "terminal" && part.Key == "tty" {
				partName = string(surfaceproxy.Terminal)
			}
			if part.Capability == "browser" && part.Key == "web" {
				partName = string(surfaceproxy.Browser)
			}
			host := normalizeSurfaceHost(part.Host)
			if partName == "" || !part.External || host == "" {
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
