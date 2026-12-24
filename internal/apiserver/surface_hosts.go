package apiserver

import (
	"context"
	"encoding/json"
	"net"
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/surfaceproxy"
)

type surfaceHostTarget struct {
	Spec instances.StoredSpec
	Part surfaceproxy.Part
	Host string
}

// surfaceTargetForHost resolves only the agent host from an HTTP Host header.
// Stored specs are read from the provisioner's cached AgentInstance store.
func (s *Server) surfaceTargetForHost(ctx context.Context, requestHost string) (surfaceHostTarget, bool, error) {
	host := normalizeSurfaceHost(requestHost)
	if host == "" || s.authMode == AuthModeNone || s.publicURLHost == "" || host == normalizeSurfaceHost(s.webhookPublicHost) || host == normalizeSurfaceHost(s.publicURLHost) {
		return surfaceHostTarget{}, false, nil
	}
	specs, err := s.provisioner.ListStoredSpecs(ctx)
	if err != nil {
		return surfaceHostTarget{}, false, err
	}
	var match surfaceHostTarget
	count := 0
	for _, spec := range specs {
		for capID, raw := range spec.Capabilities {
			var settings map[string]json.RawMessage
			if json.Unmarshal(raw, &settings) != nil {
				continue
			}
			for key, rawPart := range settings {
				var part map[string]json.RawMessage
				if json.Unmarshal(rawPart, &part) != nil {
					continue
				}
				var enabled bool
				var configuredHost, auth string
				_ = json.Unmarshal(part["external"], &enabled)
				_ = json.Unmarshal(part["host"], &configuredHost)
				_ = json.Unmarshal(part["auth"], &auth)
				partName := ""
				if capID == "terminal" && key == "tty" {
					partName = string(surfaceproxy.Terminal)
				} else if capID == "browser" && key == "web" {
					partName = string(surfaceproxy.Browser)
				}
				if partName != "" && enabled && auth == "agenthive" && normalizeSurfaceHost(configuredHost) == host {
					count++
					match = surfaceHostTarget{Spec: spec, Part: surfaceproxy.Part(partName), Host: host}
				}
			}
		}
	}
	if count != 1 {
		return surfaceHostTarget{}, false, nil
	}
	return match, true, nil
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
