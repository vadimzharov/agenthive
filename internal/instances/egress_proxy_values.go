package instances

import "github.com/vadimzharov/agenthive/internal/podadditions"

func configureEgressProxyRenderer(renderer *podadditions.PostRenderer, values map[string]interface{}) *podadditions.PostRenderer {
	settings, ok := values["egressProxy"].(map[string]interface{})
	if !ok || settings["enabled"] != true {
		return renderer
	}
	url, _ := settings["url"].(string)
	var noProxy []string
	switch list := settings["noProxy"].(type) {
	case []string:
		noProxy = append(noProxy, list...)
	case []interface{}:
		for _, raw := range list {
			if value, ok := raw.(string); ok {
				noProxy = append(noProxy, value)
			}
		}
	}
	return renderer.WithEgressProxy(url, noProxy)
}
