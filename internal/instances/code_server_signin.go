package instances

import (
	"encoding/json"
	"strconv"
	"strings"
)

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
