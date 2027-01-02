package instances

import (
	"context"
	"fmt"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	"github.com/vadimzharov/agenthive/internal/podadditions"
)

func (p *Provisioner) configureProxyValues(ctx context.Context, spec StoredSpec, values map[string]interface{}) error {
	proxyOn := proxied(spec)
	proxyValues := map[string]interface{}{"enabled": proxyOn}
	if proxyOn {
		noProxy, err := p.EffectiveNoProxy(ctx, spec)
		if err != nil {
			return fmt.Errorf("resolving NO_PROXY: %w", err)
		}
		proxyValues["url"] = fmt.Sprintf("http://%s.%s.svc.%s:%d", egressproxyapi.Name, p.cfg.AgentHiveNamespace, p.cfg.ClusterDomain, egressproxyapi.ProxyPort)
		proxyValues["noProxy"] = noProxy
		access, ok := values["agenthiveAccess"].(map[string]interface{})
		if !ok {
			access = map[string]interface{}{}
			values["agenthiveAccess"] = access
		}
		access["cliImage"] = map[string]interface{}{"repository": p.cfg.AgentHiveCLIImage.Repository, "tag": p.cfg.AgentHiveCLIImage.Tag, "pullPolicy": p.cfg.AgentHiveCLIImage.PullPolicy}
	}
	values["egressProxy"] = proxyValues
	return nil
}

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
