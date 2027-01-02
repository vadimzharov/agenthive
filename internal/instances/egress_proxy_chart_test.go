package instances

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	output, err := configureEgressProxyRenderer(podadditions.NewPostRenderer("hive-test", "restricted", additions), map[string]interface{}(values["Values"].(chartutil.Values))).Run(&input)
	if err != nil {
		t.Fatal(err)
	}
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(output.Bytes())))
	checked := 0
	for {
		doc, readErr := reader.Read()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			t.Fatal(readErr)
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
			// Intentional exceptions: none. Even file-copy and CLI-install init containers receive the same proxy environment.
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
				if got["HTTPS_PROXY"] != "http://proxy:3128" {
					t.Errorf("%s/%s container %s used custom proxy %q", kind, object.GetName(), name, got["HTTPS_PROXY"])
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

func TestEgressProxyEnabledRequiresURL(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]any{
		"runtimeImage": map[string]any{"repository": "example/runtime", "tag": "test"},
		"buildkit":     map[string]any{"enabled": false},
		"egressProxy":  map[string]any{"enabled": true},
	}, chartutil.ReleaseOptions{Name: "proxy-invalid", Namespace: "hive-test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = engine.Render(chart, values)
	if err == nil || !strings.Contains(err.Error(), "egressProxy.url is required when egressProxy.enabled=true") {
		t.Fatalf("render error = %v", err)
	}
}

func TestEgressProxyEnabledRequiresCLIImage(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]any{
		"runtimeImage": map[string]any{"repository": "example/runtime", "tag": "test"},
		"buildkit":     map[string]any{"enabled": false},
		"egressProxy":  map[string]any{"enabled": true, "url": "http://proxy:3128"},
	}, chartutil.ReleaseOptions{Name: "proxy-no-cli", Namespace: "hive-test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = engine.Render(chart, values)
	if err == nil || !strings.Contains(err.Error(), "agenthiveAccess.cliImage.repository is required when egressProxy.enabled=true") {
		t.Fatalf("render error = %v", err)
	}
}

func TestEgressProxySkillNotesRenderOnlyWhenEnabled(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	render := func(enabled bool) string {
		t.Helper()
		values, err := chartutil.ToRenderValues(chart, map[string]any{
			"runtimeImage":    map[string]any{"repository": "example/runtime", "tag": "test"},
			"buildkit":        map[string]any{"enabled": false},
			"skills":          map[string]any{"k8s-sandbox": map[string]any{"enabled": true}},
			"egressProxy":     map[string]any{"enabled": enabled, "url": "http://proxy:3128"},
			"agenthiveAccess": map[string]any{"cliImage": map[string]any{"repository": "example/agenthive", "tag": "test"}},
		}, chartutil.ReleaseOptions{Name: "proxy-skills", Namespace: "hive-test"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		docs, err := engine.Render(chart, values)
		if err != nil {
			t.Fatal(err)
		}
		for name, doc := range docs {
			if strings.HasSuffix(name, "templates/skill-configmaps.yaml") {
				return doc
			}
		}
		t.Fatal("skill ConfigMap not rendered")
		return ""
	}
	off := render(false)
	on := render(true)
	if strings.Contains(off, "Optional egress proxy") {
		t.Fatal("disabled proxy note appeared in k8s-sandbox skill")
	}
	for _, want := range []string{"Optional egress proxy", "Database connections and UDP", "NODE_USE_ENV_PROXY=1"} {
		if !strings.Contains(on, want) {
			t.Errorf("enabled skill missing %q", want)
		}
	}
	if !strings.Contains(on, "BusyBox `wget`") {
		t.Fatal("buildkitd skill lacks the HTTPS wget guidance")
	}
}

func TestCustomProxyEnvIsNotPropagatedWhenProxyDisabled(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]any{
		"runtimeImage": map[string]any{"repository": "example/runtime", "tag": "test"},
		"buildkit":     map[string]any{"enabled": false},
		"customEnv":    []any{map[string]any{"name": "HTTPS_PROXY", "value": "http://company-proxy:8080"}},
		"egressProxy":  map[string]any{"enabled": false},
	}, chartutil.ReleaseOptions{Name: "proxy-off-custom-env", Namespace: "hive-test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	var input bytes.Buffer
	for _, doc := range rendered {
		input.WriteString(doc)
		input.WriteString("\n---\n")
	}
	chartValues := map[string]interface{}(values["Values"].(chartutil.Values))
	output, err := configureEgressProxyRenderer(podadditions.NewPostRenderer("hive-test", "restricted", nil), chartValues).Run(&input)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(output.String(), "HTTPS_PROXY"); count != 1 {
		t.Fatalf("custom HTTPS_PROXY rendered %d times, want only in the agent container", count)
	}
	if !strings.Contains(output.String(), "http://company-proxy:8080") {
		t.Fatal("agent custom proxy env was removed while proxy was disabled")
	}
}

func TestRenderedProxySSHConfigInitPreservesUserConfig(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			t.Run(agentType+"-"+mode, func(t *testing.T) {
				values, err := chartutil.ToRenderValues(chart, map[string]any{
					"agentType": agentType, "mode": mode, "workspaceVolume": "ephemeral",
					"runtimeImage":    map[string]any{"repository": "example/runtime", "tag": "test"},
					"buildkit":        map[string]any{"enabled": false},
					"agenthiveAccess": map[string]any{"cliImage": map[string]any{"repository": "example/agenthive", "tag": "test"}},
					"egressProxy":     map[string]any{"enabled": true, "url": "http://proxy:3128"},
				}, chartutil.ReleaseOptions{Name: "proxy-ssh-test", Namespace: "hive-test"}, nil)
				if err != nil {
					t.Fatal(err)
				}
				docs, err := engine.Render(chart, values)
				if err != nil {
					t.Fatal(err)
				}
				podScript, err := renderedProxySSHScript(docs)
				if err != nil {
					t.Fatal(err)
				}
				tmp := t.TempDir()
				staging := filepath.Join(tmp, "ssh-staging")
				sshDir := filepath.Join(staging, "ssh")
				if err := os.MkdirAll(sshDir, 0700); err != nil {
					t.Fatal(err)
				}
				config := "Host private-host\n    ProxyCommand existing-command\n"
				if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(config), 0600); err != nil {
					t.Fatal(err)
				}
				podScript = strings.ReplaceAll(podScript, "/tmp/ssh-staging", staging)
				cmd := exec.Command("sh", "-c", podScript)
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("init script failed: %v: %s", err, output)
				}
				got, err := os.ReadFile(filepath.Join(sshDir, "config"))
				if err != nil {
					t.Fatal(err)
				}
				text := string(got)
				for _, want := range []string{"Host private-host", "ProxyCommand existing-command", "Host *", "ProxyCommand /opt/agenthive/cli/ah proxy-connect %h %p"} {
					if !strings.Contains(text, want) {
						t.Errorf("SSH config missing %q: %q", want, text)
					}
				}
			})
		}
	}
}

func renderedProxySSHScript(docs map[string]string) (string, error) {
	for _, doc := range docs {
		if !strings.Contains(doc, "name: proxy-ssh-config") {
			continue
		}
		var object map[string]any
		if err := yaml.Unmarshal([]byte(doc), &object); err != nil {
			return "", err
		}
		podPath := []string{"spec", "template", "spec"}
		pod, found, _ := unstructured.NestedMap(object, podPath...)
		if !found {
			return "", fmt.Errorf("rendered proxy SSH pod spec not found")
		}
		initContainers, _, _ := unstructured.NestedSlice(pod, "initContainers")
		for _, raw := range initContainers {
			container, _ := raw.(map[string]any)
			if container["name"] != "proxy-ssh-config" {
				continue
			}
			args, _, _ := unstructured.NestedStringSlice(container, "args")
			if len(args) != 1 {
				return "", fmt.Errorf("proxy SSH init args = %v", args)
			}
			return args[0], nil
		}
	}
	return "", fmt.Errorf("proxy SSH init container not found")
}

func TestEgressProxyTaskPodEnvCoversTaskCloneAndBrowserContainers(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]any{
		"mode": "task", "workspaceVolume": "ephemeral",
		"runtimeImage": map[string]any{"repository": "example/runtime", "tag": "test"},
		"toolsImage":   map[string]any{"repository": "example/tools", "tag": "test"},
		"buildkit":     map[string]any{"enabled": true, "namespace": "hive-test"},
		"browser":      map[string]any{"enabled": true}, "browserHeadless": map[string]any{"enabled": true},
		"cloneRepo":       map[string]any{"enabled": true, "repos": []any{map[string]any{"url": "ssh://git@example.org/repo"}}},
		"agenthiveAccess": map[string]any{"cliImage": map[string]any{"repository": "example/agenthive", "tag": "test"}},
		"egressProxy":     map[string]any{"enabled": true, "url": "http://proxy:3128", "noProxy": []any{".svc"}},
		"customEnv":       []any{map[string]any{"name": "HTTPS_PROXY", "value": "http://company-proxy:8080"}},
	}, chartutil.ReleaseOptions{Name: "proxy-task-test", Namespace: "hive-test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	var input bytes.Buffer
	for _, doc := range rendered {
		input.WriteString(doc)
		input.WriteString("\n---\n")
	}
	runAsNonRoot, allowEscalation := true, false
	security := &corev1.SecurityContext{RunAsNonRoot: &runAsNonRoot, AllowPrivilegeEscalation: &allowEscalation, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
	adds := []podadditions.Addition{{Name: "task-extension", PodAdditions: podadditions.PodAdditions{
		InitContainers: []corev1.Container{{Name: "extension-init", Image: "example/init", SecurityContext: security}},
		Sidecars:       []corev1.Container{{Name: "extension-sidecar", Image: "example/sidecar", SecurityContext: security}},
	}}}
	renderer := podadditions.NewPostRenderer("hive-test", "restricted", adds).WithEgressProxy("http://proxy:3128", []string{".svc"})
	output, err := renderer.Run(&input)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"clone-repo", "browser", "agent"} {
		if !strings.Contains(output.String(), "name: "+name) {
			t.Errorf("task render missing %s container", name)
		}
	}
	// Intentional exceptions: none; task clone, browser, agent, and capability init/sidecars all receive the proxy values.
	for _, required := range []string{"name: HTTP_PROXY", "name: HTTPS_PROXY", "name: NO_PROXY", "name: http_proxy", "name: https_proxy", "name: no_proxy", "name: NODE_USE_ENV_PROXY"} {
		if !strings.Contains(output.String(), required) {
			t.Errorf("task output missing %q", required)
		}
	}
	if strings.Contains(output.String(), "http://company-proxy:8080") {
		t.Fatal("customEnv overrode the task proxy")
	}
	assertProxyEnvOnEveryPodContainer(t, output.String(), "http://proxy:3128")
}

func assertProxyEnvOnEveryPodContainer(t *testing.T, rendered, expectedProxy string) {
	t.Helper()
	reader := utilyaml.NewYAMLReader(bufio.NewReader(strings.NewReader(rendered)))
	checked := 0
	for {
		doc, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		jsonDoc, err := yaml.YAMLToJSON(doc)
		if err != nil {
			t.Fatal(err)
		}
		var object unstructured.Unstructured
		if err := yaml.Unmarshal(jsonDoc, &object.Object); err != nil {
			t.Fatal(err)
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
				for _, item := range env {
					if row, ok := item.(map[string]any); ok {
						key, _ := row["name"].(string)
						value, _ := row["value"].(string)
						got[key] = value
					}
				}
				for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "NODE_USE_ENV_PROXY"} {
					if got[key] == "" {
						t.Errorf("%s/%s container %s missing %s", object.GetKind(), object.GetName(), name, key)
					}
				}
				if got["HTTPS_PROXY"] != expectedProxy {
					t.Errorf("%s/%s container %s HTTPS_PROXY=%q, want %q", object.GetKind(), object.GetName(), name, got["HTTPS_PROXY"], expectedProxy)
				}
				if _, exists := got["ALL_PROXY"]; exists {
					t.Errorf("%s/%s container %s unexpectedly has ALL_PROXY", object.GetKind(), object.GetName(), name)
				}
				checked++
			}
		}
	}
	if checked == 0 {
		t.Fatal("no pod containers were checked")
	}
}

// A pod that mounts a volume it doesn't define never starts, and the chart
// still renders without an error.
func TestEgressProxyPodsDefineEveryMountedVolume(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	clone := map[string]any{"enabled": true, "repos": []any{map[string]any{"url": "https://example.org/repo"}}}
	for name, variant := range map[string]map[string]any{
		"persistent":                      {},
		"persistent with clone":           {"cloneRepo": clone},
		"task":                            {"mode": "task"},
		"task with clone":                 {"mode": "task", "cloneRepo": clone},
		"task with clone, temporary disk": {"mode": "task", "cloneRepo": clone, "workspaceVolume": "ephemeral"},
	} {
		for _, proxy := range []bool{true, false} {
			for _, sshSecret := range []string{"", "ssh-key"} {
				t.Run(fmt.Sprintf("%s/proxy=%t/ssh=%t", name, proxy, sshSecret != ""), func(t *testing.T) {
					input := map[string]any{
						"runtimeImage":    map[string]any{"repository": "example/runtime", "tag": "test"},
						"toolsImage":      map[string]any{"repository": "example/tools", "tag": "test"},
						"buildkit":        map[string]any{"enabled": true, "namespace": "hive-test"},
						"agenthiveAccess": map[string]any{"cliImage": map[string]any{"repository": "example/agenthive", "tag": "test"}},
						"egressProxy":     map[string]any{"enabled": proxy, "url": "http://proxy:3128"},
						"sshSecretName":   sshSecret,
					}
					for key, value := range variant {
						input[key] = value
					}
					values, err := chartutil.ToRenderValues(chart, input, chartutil.ReleaseOptions{Name: "volumes", Namespace: "hive-test"}, nil)
					if err != nil {
						t.Fatal(err)
					}
					rendered, err := engine.Render(chart, values)
					if err != nil {
						t.Fatal(err)
					}
					pods := 0
					for file, document := range rendered {
						for _, part := range strings.Split(document, "\n---") {
							var workload struct {
								Spec struct {
									Template             corev1.PodTemplateSpec         `json:"template"`
									VolumeClaimTemplates []corev1.PersistentVolumeClaim `json:"volumeClaimTemplates"`
								} `json:"spec"`
							}
							if yaml.Unmarshal([]byte(part), &workload) != nil || len(workload.Spec.Template.Spec.Containers) == 0 {
								continue
							}
							pods++
							volumes := map[string]bool{}
							for _, volume := range workload.Spec.Template.Spec.Volumes {
								volumes[volume.Name] = true
							}
							for _, claim := range workload.Spec.VolumeClaimTemplates {
								volumes[claim.Name] = true
							}
							for _, container := range append(workload.Spec.Template.Spec.InitContainers, workload.Spec.Template.Spec.Containers...) {
								for _, mount := range container.VolumeMounts {
									if !volumes[mount.Name] {
										t.Errorf("%s: container %s mounts volume %q, which the pod doesn't define", file, container.Name, mount.Name)
									}
								}
							}
						}
					}
					if pods == 0 {
						t.Fatal("no pods were rendered")
					}
				})
			}
		}
	}
}
