package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
)

// ResolvedCodeServerImage returns the image value used by the capability,
// applying saved repository and tag overrides over its seed default.
func (s *AgentSettingsStore) ResolvedCodeServerImage(ctx context.Context) (string, error) {
	spec := capabilityseeds.BuiltInSpec("code-server")
	var image struct {
		Repository string `json:"repository"`
		Tag        string `json:"tag"`
	}
	if spec == nil {
		return "", fmt.Errorf("code-server definition is unavailable")
	}
	for _, setting := range spec.FleetSettings {
		if setting.Key == "image" {
			var encoded string
			if err := json.Unmarshal(setting.Default.Raw, &encoded); err == nil {
				if err := json.Unmarshal([]byte(encoded), &image); err != nil {
					return "", err
				}
			} else if err := json.Unmarshal(setting.Default.Raw, &image); err != nil {
				return "", err
			}
			break
		}
	}
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return "", err
	}
	for _, key := range []string{"capability.code-server.image.repository", "harness.codeServer.repository"} {
		if data[key] != "" {
			image.Repository = data[key]
		}
	}
	for _, key := range []string{"capability.code-server.image.tag", "harness.codeServer.tag"} {
		if data[key] != "" {
			image.Tag = data[key]
		}
	}
	encoded, err := json.Marshal(image)
	return string(encoded), err
}

// CodeServerImageSupportsSignIn reports whether an image is known to include
// the AgentHive password gate. Unknown tags from our image remain supported.
func CodeServerImageSupportsSignIn(raw string) bool {
	var image struct {
		Repository string `json:"repository"`
		Tag        string `json:"tag"`
	}
	if json.Unmarshal([]byte(raw), &image) != nil || image.Repository == "" {
		return false
	}
	name := image.Repository[strings.LastIndex(image.Repository, "/")+1:]
	if !strings.HasSuffix(name, "agenthive-code-server") {
		return false
	}
	if strings.HasPrefix(image.Tag, "v") {
		parts := strings.Split(image.Tag[1:], ".")
		if len(parts) == 3 {
			major, majorErr := strconv.Atoi(parts[0])
			minor, minorErr := strconv.Atoi(parts[1])
			patch, patchErr := strconv.Atoi(parts[2])
			if majorErr == nil && minorErr == nil && patchErr == nil {
				return major > 0 || minor > 1 || (minor == 1 && patch >= 3)
			}
		}
	}
	return true
}
