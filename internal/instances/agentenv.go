package instances

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sync"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"

	"github.com/vadimzharov/agenthive/charts"
	"github.com/vadimzharov/agenthive/internal/podadditions"
)

var instanceChartOnce sync.Once
var instanceChart *chart.Chart
var instanceChartErr error

func cachedInstanceChart() (*chart.Chart, error) {
	instanceChartOnce.Do(func() {
		dir, err := os.MkdirTemp("", "agenthive-instance-chart-")
		if err != nil {
			instanceChartErr = err
			return
		}
		defer os.RemoveAll(dir)
		if err = os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
			instanceChartErr = err
			return
		}
		instanceChart, instanceChartErr = loader.LoadDir(dir + "/agenthive-instance")
	})
	return instanceChart, instanceChartErr
}

// cacheEnvNames are defaults of the agent definitions, not settings AgentHive
// depends on: they only keep the Go and npm caches on the data volume. A user's
// own value replaces them instead of being rejected as managed by AgentHive.
var cacheEnvNames = map[string]struct{}{
	"GOPATH": {}, "GOMODCACHE": {}, "GOCACHE": {}, "NPM_CONFIG_CACHE": {},
}

// userCacheEnvNames returns the cacheEnvNames that the agent's own variables or
// credentials set. The definition's value must be left out for them: it would
// win over a credential, and a name may appear only once in a container's env.
func (p *Provisioner) userCacheEnvNames(ctx context.Context, spec StoredSpec) (map[string]struct{}, error) {
	names := map[string]struct{}{}
	add := func(name string) {
		if _, ok := cacheEnvNames[name]; ok {
			names[name] = struct{}{}
		}
	}
	for _, v := range spec.Env {
		add(v.Name)
	}
	reader, ok := p.creds.(CredentialMetadataReader)
	if !ok {
		return names, nil
	}
	refs := append(credentialRefs(spec.EnvCredentialIDs, spec.EnvCredentialNames), credentialRefs(spec.FileCredentialIDs, spec.FileCredentialNames)...)
	for _, id := range refs {
		meta, found, err := reader.CredentialByID(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("reading the variable names of credential %q: %w", id, err)
		}
		if !found { // records from before credential IDs hold the name
			if meta, found, err = reader.CredentialByName(ctx, id); err != nil {
				return nil, fmt.Errorf("reading the variable names of credential %q: %w", id, err)
			}
		}
		if !found {
			continue
		}
		add(meta.EnvVar)
		for _, key := range meta.EnvKeys {
			add(key)
		}
	}
	return names, nil
}

// AgentEnvNames returns environment names set by the rendered AgentHive
// workload, including names contributed by capability post-rendering, without
// those a user may set as well (cacheEnvNames).
func (p *Provisioner) AgentEnvNames(ctx context.Context, spec StoredSpec) (map[string]struct{}, error) {
	// Render the AgentHive-managed environment without the user's custom
	// values. Those values are validated against the rendered names below;
	// including them here would make every custom name collide with itself.
	spec.Env = nil
	chart, err := cachedInstanceChart()
	if err != nil {
		return nil, fmt.Errorf("loading embedded instance chart: %w", err)
	}
	inputs, err := p.loadRenderInputs(ctx)
	if err != nil {
		return nil, err
	}
	skills, err := p.resolveCustomSkills(ctx, spec.CustomSkills)
	if err != nil {
		return nil, err
	}
	values, err := p.buildValues(ctx, spec, inputs, "env-check", "env-check", skills)
	if err != nil {
		return nil, err
	}
	if ext, extSkills, _, errs := p.buildExtensionAdditions(ctx, spec); len(errs) > 0 {
		return nil, fmt.Errorf("building capability environment: %s", errs[0])
	} else {
		if len(extSkills) > 0 {
			if sm, ok := values["skills"].(map[string]interface{}); ok {
				for n, c := range extSkills {
					sm[n] = map[string]interface{}{"enabled": true, "content": c}
				}
			}
		}
		psa, _ := podSecurityFor(spec)
		names, err := renderAgentEnvNames(ctx, chart, values, configureEgressProxyRenderer(podadditions.NewPostRenderer(spec.Namespace, psa, ext, p.k8s), values), p.k8s, spec.Namespace, values["envSecretName"])
		if err != nil {
			return nil, err
		}
		for name := range cacheEnvNames {
			delete(names, name)
		}
		return names, nil
	}
}

func (p *Provisioner) validateAgentEnvNames(ctx context.Context, spec StoredSpec) error {
	if len(spec.FileCredentialIDs) > 0 || len(spec.FileCredentialNames) > 0 {
		withoutFiles := spec
		withoutFiles.FileCredentialIDs = nil
		withoutFiles.FileCredentialNames = nil
		names, err := p.AgentEnvNames(ctx, withoutFiles)
		if err != nil {
			return err
		}
		if reader, ok := p.creds.(CredentialMetadataReader); ok {
			for _, id := range credentialRefs(spec.FileCredentialIDs, spec.FileCredentialNames) {
				meta, found, err := reader.CredentialByID(ctx, id)
				if err != nil {
					return err
				}
				if found && meta.EnvVar != "" {
					if _, reserved := names[meta.EnvVar]; reserved {
						return fmt.Errorf("file credential %q envVar %q is managed by AgentHive for this agent configuration", meta.Name, meta.EnvVar)
					}
				}
			}
		}
	}
	if len(spec.Env) == 0 && len(spec.EnvCredentialIDs) == 0 && len(spec.EnvCredentialNames) == 0 {
		return nil
	}
	names, err := p.AgentEnvNames(ctx, spec)
	if err != nil {
		return err
	}
	for _, v := range spec.Env {
		if _, ok := names[v.Name]; ok {
			return fmt.Errorf("custom environment variable %q is managed by AgentHive for this agent configuration", v.Name)
		}
	}
	reader, ok := p.creds.(CredentialMetadataReader)
	if !ok {
		return nil
	}
	refs := make([]struct{ id, name string }, 0, len(spec.EnvCredentialIDs)+len(spec.EnvCredentialNames))
	for _, id := range spec.EnvCredentialIDs {
		refs = append(refs, struct{ id, name string }{id: id})
	}
	if len(spec.EnvCredentialIDs) == 0 {
		for _, name := range spec.EnvCredentialNames {
			refs = append(refs, struct{ id, name string }{name: name})
		}
	}
	for _, ref := range refs {
		var meta CredentialMetadata
		var found bool
		if ref.id != "" {
			meta, found, err = reader.CredentialByID(ctx, ref.id)
		} else {
			meta, found, err = reader.CredentialByName(ctx, ref.name)
		}
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		for _, key := range meta.EnvKeys {
			if _, managed := names[key]; managed {
				return fmt.Errorf("environment variable %q in credential %q is managed by AgentHive for this agent configuration", key, meta.Name)
			}
		}
	}
	return nil
}

func renderAgentEnvNames(ctx context.Context, ch *chart.Chart, values map[string]interface{}, renderer interface {
	Run(*bytes.Buffer) (*bytes.Buffer, error)
}, k8s kubernetes.Interface, namespace string, attachedEnvSecret interface{}) (map[string]struct{}, error) {
	// Kept as a focused chart renderer so the API validation and chart tests
	// inspect the same agent container shape.
	renderVals, err := chartutil.ToRenderValues(ch, values, chartutil.ReleaseOptions{Name: "env-check", Namespace: namespace}, nil)
	if err != nil {
		return nil, err
	}
	manifests, err := engine.Render(ch, renderVals)
	if err != nil {
		return nil, err
	}
	var input bytes.Buffer
	for _, manifest := range manifests {
		input.WriteString(manifest)
		input.WriteString("\n---\n")
	}
	postRendered, err := renderer.Run(&input)
	if err != nil {
		return nil, fmt.Errorf("applying capability post-renderer: %w", err)
	}
	result := map[string]struct{}{}
	secretKeys := map[string][]string{}
	for _, manifest := range bytes.Split(postRendered.Bytes(), []byte("\n---")) {
		var secret struct {
			Kind     string `json:"kind"`
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Data       map[string]string `json:"data"`
			StringData map[string]string `json:"stringData"`
		}
		if yaml.Unmarshal(manifest, &secret) == nil && secret.Kind == "Secret" {
			for key := range secret.Data {
				secretKeys[secret.Metadata.Name] = append(secretKeys[secret.Metadata.Name], key)
			}
			for key := range secret.StringData {
				secretKeys[secret.Metadata.Name] = append(secretKeys[secret.Metadata.Name], key)
			}
		}
	}
	for _, manifest := range bytes.Split(postRendered.Bytes(), []byte("\n---")) {
		var pod corev1.PodSpec
		var kind string
		var sts struct {
			Kind string `json:"kind"`
			Spec struct {
				Template struct {
					Spec corev1.PodSpec `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		}
		if yaml.Unmarshal([]byte(manifest), &sts) != nil {
			continue
		}
		kind = sts.Kind
		if kind != "StatefulSet" && kind != "Job" {
			continue
		}
		pod = sts.Spec.Template.Spec
		c := agentContainerByName(pod, "agent")
		if c == nil {
			continue
		}
		for _, e := range c.Env {
			result[e.Name] = struct{}{}
		}
		for _, from := range c.EnvFrom {
			if from.SecretRef == nil || from.SecretRef.Name == fmt.Sprint(attachedEnvSecret) {
				continue
			}
			keys := secretKeys[from.SecretRef.Name]
			if len(keys) == 0 && k8s != nil {
				secret, getErr := k8s.CoreV1().Secrets(namespace).Get(ctx, from.SecretRef.Name, metav1.GetOptions{})
				if getErr == nil {
					for key := range secret.Data {
						keys = append(keys, key)
					}
				}
			}
			for _, key := range keys {
				result[key] = struct{}{}
			}
		}
	}
	return result, nil
}

func agentContainerByName(spec corev1.PodSpec, name string) *corev1.Container {
	for i := range spec.Containers {
		if spec.Containers[i].Name == name {
			return &spec.Containers[i]
		}
	}
	return nil
}
