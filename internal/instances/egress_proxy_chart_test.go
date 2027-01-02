package instances

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/podadditions"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

func TestEgressProxyEnvCoversRenderedPodsAndCapabilityAdditions(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]any{
		"runtimeImage":    map[string]any{"repository": "example/runtime", "tag": "test"},
		"toolsImage":      map[string]any{"repository": "example/tools", "tag": "test"},
		"buildkit":        map[string]any{"enabled": true, "namespace": "hive-test"},
		"browser":         map[string]any{"enabled": true},
		"browserHeadless": map[string]any{"enabled": true},
		"cloneRepo":       map[string]any{"enabled": true, "repos": []any{map[string]any{"url": "ssh://git@example.org/repo"}}},
		"agenthiveAccess": map[string]any{"cliImage": map[string]any{"repository": "example/agenthive", "tag": "test"}},
		"egressProxy":     map[string]any{"enabled": true, "url": "http://proxy:3128", "noProxy": []any{".svc", "localhost"}},
		"skills":          map[string]any{"k8s-sandbox": map[string]any{"enabled": true}},
	}, chartutil.ReleaseOptions{Name: "proxy-test", Namespace: "hive-test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	var input bytes.Buffer
	for _, document := range rendered {
		input.WriteString(document)
		input.WriteString("\n---\n")
	}
	runAsNonRoot, allowEscalation := true, false
	security := &corev1.SecurityContext{RunAsNonRoot: &runAsNonRoot, AllowPrivilegeEscalation: &allowEscalation, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
	additions := []podadditions.Addition{{Name: "test-capability", PodAdditions: podadditions.PodAdditions{
		InitContainers: []corev1.Container{{Name: "capability-init", Image: "example/init", SecurityContext: security, Env: []corev1.EnvVar{{Name: "HTTPS_PROXY", Value: "wrong"}}}},
		Sidecars:       []corev1.Container{{Name: "capability-sidecar", Image: "example/sidecar", SecurityContext: security, Env: []corev1.EnvVar{{Name: "NO_PROXY", Value: "wrong"}}}},
	}}}
	output, err := podadditions.NewPostRenderer("hive-test", "restricted", additions).Run(&input)
	if err != nil {
		t.Fatal(err)
	}
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(output.Bytes())))
	checked := 0
	for {
		doc, readErr := reader.Read()
		if readErr != nil {
			break
		}
		var object unstructured.Unstructured
		jsonDoc, convErr := yaml.YAMLToJSON(doc)
		if convErr != nil {
			t.Fatal(convErr)
		}
		if err := yaml.Unmarshal(jsonDoc, &object.Object); err != nil {
			t.Fatal(err)
		}
		kind := object.GetKind()
		if kind != "StatefulSet" && kind != "Job" && kind != "Deployment" {
			continue
		}
		pod, found, _ := unstructured.NestedMap(object.Object, "spec", "template", "spec")
		if !found {
			continue
		}
		for _, field := range []string{"initContainers", "containers"} {
			items, _, _ := unstructured.NestedSlice(pod, field)
			for _, raw := range items {
				container, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				name, _ := container["name"].(string)
				env, _, _ := unstructured.NestedSlice(container, "env")
				got := map[string]string{}
				for _, rawEnv := range env {
					if item, ok := rawEnv.(map[string]any); ok {
						n, _ := item["name"].(string)
						v, _ := item["value"].(string)
						got[n] = v
					}
				}
				for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "NODE_USE_ENV_PROXY"} {
					if got[key] == "" {
						t.Errorf("%s/%s container %s missing %s", kind, object.GetName(), name, key)
					}
				}
				if _, exists := got["ALL_PROXY"]; exists {
					t.Errorf("%s/%s container %s unexpectedly has ALL_PROXY", kind, object.GetName(), name)
				}
				checked++
			}
		}
	}
	if checked < 10 {
		t.Fatalf("checked only %d rendered containers", checked)
	}
	if !strings.Contains(output.String(), "capability-sidecar") {
		t.Fatal("test capability sidecar was not rendered")
	}
}
