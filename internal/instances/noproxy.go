package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egressproxy"
	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
)

type egressPresetListCacheKey struct{}

type egressPresetListCache struct {
	mu      sync.Mutex
	loaded  bool
	presets []v1alpha1.EgressPreset
	err     error
}

func withEgressPresetListCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, egressPresetListCacheKey{}, &egressPresetListCache{})
}

func (p *Provisioner) egressPresetList(ctx context.Context) ([]v1alpha1.EgressPreset, error) {
	cache, _ := ctx.Value(egressPresetListCacheKey{}).(*egressPresetListCache)
	if cache == nil {
		cache = &egressPresetListCache{}
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.loaded {
		cache.loaded = true
		if p.definitionClient == nil {
			return nil, nil
		}
		var list v1alpha1.EgressPresetList
		cache.err = p.definitionClient.List(ctx, &list, client.InNamespace(p.definitionNS))
		cache.presets = list.Items
	}
	return cache.presets, cache.err
}

var proxyManagedEnvNames = map[string]bool{
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true,
	"http_proxy": true, "https_proxy": true, "no_proxy": true,
	"NODE_USE_ENV_PROXY": true,
}

type ProxyEnvironmentConflictError struct{ Names []string }

func (e ProxyEnvironmentConflictError) Error() string {
	return fmt.Sprintf("proxy environment variables are managed by AgentHive: %s", strings.Join(e.Names, ", "))
}

func (p *Provisioner) proxyEnvOverrideNames(ctx context.Context, spec StoredSpec) []string {
	seen := map[string]bool{}
	for _, env := range spec.Env {
		if proxyManagedEnvNames[env.Name] {
			seen[env.Name] = true
		}
	}
	metadata := p.credentialMetadata(ctx)
	for _, id := range credentialRefs(spec.EnvCredentialIDs, spec.EnvCredentialNames) {
		if item, ok := metadata[id]; ok {
			if proxyManagedEnvNames[item.EnvVar] {
				seen[item.EnvVar] = true
			}
			for _, key := range item.EnvKeys {
				if proxyManagedEnvNames[key] {
					seen[key] = true
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (p *Provisioner) validateProxyEnvChanges(ctx context.Context, existing StoredSpec, proposed StoredSpec, req UpdateRequest) error {
	if req.Env == nil && req.EnvCredentialIDs == nil && req.EnvCredentialNames == nil {
		return nil
	}
	changed := StoredSpec{}
	if req.Env != nil && !reflect.DeepEqual(req.Env, existing.Env) {
		changed.Env = req.Env
	}
	credentialsChanged := (req.EnvCredentialIDs != nil && !reflect.DeepEqual(req.EnvCredentialIDs, existing.EnvCredentialIDs)) || (req.EnvCredentialNames != nil && !reflect.DeepEqual(req.EnvCredentialNames, existing.EnvCredentialNames))
	if credentialsChanged {
		changed.EnvCredentialIDs = proposed.EnvCredentialIDs
		changed.EnvCredentialNames = proposed.EnvCredentialNames
	}
	if names := p.proxyEnvOverrideNames(ctx, changed); len(names) > 0 {
		return ProxyEnvironmentConflictError{Names: names}
	}
	return nil
}

// ValidateNoProxyEntries validates owner and preset bypass entries using the
// same rules: DNS names (optionally leading with a dot) and single IPs only.
func ValidateNoProxyEntries(entries []string) error {
	if len(entries) > 32 {
		return fmt.Errorf("noProxy may contain at most 32 entries")
	}
	for i, entry := range entries {
		if entry == "" || strings.TrimSpace(entry) != entry {
			return fmt.Errorf("noProxy[%d] must be a hostname, a leading-dot hostname, or a single IP address", i)
		}
		leadingDot := strings.HasPrefix(entry, ".")
		candidate := strings.TrimPrefix(entry, ".")
		if candidate == "" || strings.HasPrefix(candidate, ".") {
			return fmt.Errorf("noProxy[%d] must be a hostname, a leading-dot hostname, or a single IP address", i)
		}
		if _, err := netip.ParseAddr(candidate); err == nil {
			if leadingDot {
				return fmt.Errorf("noProxy[%d] must be a hostname, a leading-dot hostname, or a single IP address", i)
			}
		} else {
			if strings.ContainsAny(candidate, "*/,: ") || len(validation.IsDNS1123Subdomain(strings.TrimSuffix(candidate, "."))) > 0 {
				return fmt.Errorf("noProxy[%d] must be a hostname, a leading-dot hostname, or a single IP address", i)
			}
		}
	}
	return nil
}

// EffectiveNoProxy returns the normalized, sorted union of AgentHive's base
// bypasses, Kubernetes API host, owner entries, and effective agent/build presets.
func (p *Provisioner) EffectiveNoProxy(ctx context.Context, spec StoredSpec) ([]string, error) {
	entries := []string{"localhost", "127.0.0.1", "::1", ".svc", "." + strings.Trim(p.cfg.ClusterDomain, ".")}
	if domain := strings.Trim(p.cfg.ClusterDomain, "."); domain == "" {
		entries[len(entries)-1] = ".cluster.local"
	}
	if p.restConfig != nil {
		if parsed, err := url.Parse(p.restConfig.Host); err == nil && parsed.Hostname() != "" {
			entries = append(entries, parsed.Hostname())
		}
	}
	if host := p.refusedModelIP(ctx, spec.LLMBaseURL); host != "" {
		entries = append(entries, host)
	}
	entries = append(entries, spec.NoProxy...)
	if p.definitionClient != nil {
		presets, err := p.egressPresetList(ctx)
		if err != nil {
			return nil, err
		}
		agentNames := p.effectiveEgressPresetNames(ctx, spec)
		if setting := p.networkPolicySetting.Load(); setting != nil && EgressProxyModeOrOff(setting.EgressProxyMode) == "required" {
			var err error
			agentNames, err = p.withoutDirectInternetPresets(ctx, agentNames)
			if err != nil {
				return nil, err
			}
		}
		selected := selectedEgressPresets(agentNames)
		var buildkit struct {
			BuildEgressPresets []string `json:"buildEgressPresets"`
		}
		if raw := spec.Capabilities["buildkit"]; len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &buildkit); err != nil {
				return nil, fmt.Errorf("decoding build egress presets for noProxy: %w", err)
			}
		}
		buildNames, err := p.withoutDirectInternetPresets(ctx, buildkit.BuildEgressPresets)
		if err != nil {
			return nil, err
		}
		for _, name := range buildNames {
			selected[name] = true
		}
		for _, preset := range presets {
			if egressPresetApplies(preset, selected) {
				entries = append(entries, preset.Spec.NoProxy...)
			}
		}
	}
	set := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		entry = strings.ToLower(entry)
		if addr, err := netip.ParseAddr(entry); err == nil {
			entry = addr.String()
		} else if strings.HasPrefix(entry, ".") {
			entry = "." + strings.TrimSuffix(strings.TrimPrefix(entry, "."), ".")
		} else {
			entry = strings.TrimSuffix(entry, ".")
		}
		set[entry] = struct{}{}
	}
	out := make([]string, 0, len(set))
	for entry := range set {
		out = append(out, entry)
	}
	sort.Strings(out)
	return out, nil
}

// KubernetesAPIHost returns the hostname or address used by this provisioner
// for Kubernetes API requests, for display alongside effective NO_PROXY data.
func (p *Provisioner) KubernetesAPIHost() string {
	if p.restConfig == nil {
		return ""
	}
	parsed, err := url.Parse(p.restConfig.Host)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

// ClusterDomain returns the configured Kubernetes cluster DNS suffix.
func (p *Provisioner) ClusterDomain() string {
	return strings.Trim(p.cfg.ClusterDomain, ".")
}

func (p *Provisioner) refusedModelIP(ctx context.Context, rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	addr, err := netip.ParseAddr(parsed.Hostname())
	if err != nil {
		return ""
	}
	var blocked []netip.Prefix
	if p.k8s != nil {
		deployment, err := p.k8s.AppsV1().Deployments(p.cfg.AgentHiveNamespace).Get(ctx, egressproxyapi.Name, metav1.GetOptions{})
		if err == nil {
			for _, container := range deployment.Spec.Template.Spec.Containers {
				for _, arg := range container.Args {
					if !strings.HasPrefix(arg, "--blocked-cidrs=") {
						continue
					}
					for _, rawCIDR := range strings.Split(strings.TrimPrefix(arg, "--blocked-cidrs="), ",") {
						if prefix, parseErr := netip.ParsePrefix(rawCIDR); parseErr == nil {
							blocked = append(blocked, prefix)
						}
					}
				}
			}
		}
	}
	if egressproxy.Check(addr, blocked) != nil {
		return addr.Unmap().String()
	}
	return ""
}
