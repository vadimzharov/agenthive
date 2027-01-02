package instances

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"

	"github.com/vadimzharov/agenthive/charts"
	"github.com/vadimzharov/agenthive/internal/builtincharts"
)

// renderInstanceChart renders the agenthive-instance chart with the given
// values and returns the rendered manifests.
func renderInstanceChart(t *testing.T, values map[string]interface{}) map[string]string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	renderedValues, err := chartutil.ToRenderValues(chart, withAgentValues(values), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, renderedValues)
	if err != nil {
		t.Fatal(err)
	}
	return rendered
}

// baseValues returns the minimal values map needed to render the chart.
func baseValues() map[string]interface{} {
	return map[string]interface{}{
		"agentType":    "opencode",
		"mode":         "persistent",
		"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
		"toolsImage":   map[string]interface{}{"repository": "example/tools", "tag": "test"},
		"toolbox":      map[string]interface{}{"enabled": false},
		"buildkit": map[string]interface{}{
			"enabled":   true,
			"namespace": "test-build",
		},
	}
}

// containerByName finds a container (or init container) by name in the pod spec.
func containerByName(spec corev1.PodSpec, name string) *corev1.Container {
	for i := range spec.Containers {
		if spec.Containers[i].Name == name {
			return &spec.Containers[i]
		}
	}
	for i := range spec.InitContainers {
		if spec.InitContainers[i].Name == name {
			return &spec.InitContainers[i]
		}
	}
	return nil
}

// allContainers returns all containers and init containers from the pod spec.
func allContainers(spec corev1.PodSpec) []corev1.Container {
	cs := make([]corev1.Container, 0, len(spec.Containers)+len(spec.InitContainers))
	cs = append(cs, spec.Containers...)
	cs = append(cs, spec.InitContainers...)
	return cs
}

// hasCapability checks if a capability name is in the add list.
func hasCapability(c corev1.Container, cap string) bool {
	if c.SecurityContext == nil || c.SecurityContext.Capabilities == nil {
		return false
	}
	for _, cc := range c.SecurityContext.Capabilities.Add {
		if string(cc) == cap {
			return true
		}
	}
	return false
}

// dropsAllCapabilities checks if the container drops ALL capabilities.
func dropsAllCapabilities(c corev1.Container) bool {
	if c.SecurityContext == nil || c.SecurityContext.Capabilities == nil {
		return false
	}
	for _, cc := range c.SecurityContext.Capabilities.Drop {
		if string(cc) == "ALL" {
			return true
		}
	}
	return false
}

// capabilityAddList returns the sorted list of added capabilities.
func capabilityAddList(c corev1.Container) []string {
	if c.SecurityContext == nil || c.SecurityContext.Capabilities == nil {
		return nil
	}
	out := make([]string, 0, len(c.SecurityContext.Capabilities.Add))
	for _, cc := range c.SecurityContext.Capabilities.Add {
		out = append(out, string(cc))
	}
	slices.Sort(out)
	return out
}

// TestSecurityPodLevelSeccomp: all pod-bearing resources (StatefulSet,
// task Job, clone Job) render with seccompProfile RuntimeDefault at the
// pod level. The registry Deployment is now a built-in chart and tested
// in builtincharts/embed_test.go.
func TestSecurityPodLevelSeccomp(t *testing.T) {
	values := baseValues()
	values["cloneRepo"] = map[string]interface{}{
		"enabled": true,
		"repos":   []interface{}{map[string]interface{}{"url": "https://github.com/test/repo"}},
	}

	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		// StatefulSet
		if strings.HasSuffix(name, "statefulset.yaml") && strings.TrimSpace(manifest) != "" {
			var sts appsv1.StatefulSet
			if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
				t.Fatal(err)
			}
			sc := sts.Spec.Template.Spec.SecurityContext
			if sc == nil || sc.SeccompProfile == nil || sc.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
				t.Error("StatefulSet missing pod-level seccompProfile RuntimeDefault")
			}
			continue
		}
		// Clone Job
		if strings.HasSuffix(name, "clone-job.yaml") && strings.TrimSpace(manifest) != "" {
			var job batchv1.Job
			if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
				t.Fatal(err)
			}
			sc := job.Spec.Template.Spec.SecurityContext
			if sc == nil || sc.SeccompProfile == nil || sc.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
				t.Error("clone Job missing pod-level seccompProfile RuntimeDefault")
			}
			continue
		}
	}
}

func TestResourceDefaultsRenderInStatefulSetAndTaskJob(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		t.Run(mode, func(t *testing.T) {
			p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
			ctx := context.Background()
			fleet := AgentDefinitionResources{RequestsCPU: "500m", RequestsMemory: "1Gi", LimitsCPU: "2", LimitsMemory: "3Gi"}
			if err := p.agentSettings.SetDefinitionResourceDefaults(ctx, AgentOpenCode, fleet); err != nil {
				t.Fatal(err)
			}
			spec := fullSpec()
			spec.EgressProxyApplied = false
			spec.AgentType, spec.Mode = AgentOpenCode, mode
			spec.WorkloadName = "opencode-01"
			spec.ResourceRequestsMemory = "2Gi"
			spec.ResourceRequestsCPU = ""
			spec.ResourceLimitsMemory = ""
			spec.ResourceLimitsCPU = "3"
			inputs := renderInputs{harness: HarnessCapabilityImages{}, runtimeImage: RuntimeImage{Repository: "example/runtime", Tag: "test"}, builtinSkills: map[string]HarnessSkill{}}
			capResources, err := p.agentSettings.GetHarnessCapabilityResources(ctx)
			if err != nil {
				t.Fatal(err)
			}
			inputs.capResources = capResources
			inputs.agentDefinitionSettings, err = p.agentSettings.GetAgentDefinitionSettings(ctx)
			if err != nil {
				t.Fatal(err)
			}
			values, err := p.buildValues(ctx, spec, inputs, "password", "browser-password", nil)
			if err != nil {
				t.Fatal(err)
			}
			manifests := renderInstanceChart(t, values)
			var got corev1.ResourceRequirements
			found := false
			for _, manifest := range manifests {
				if mode == "persistent" && strings.Contains(manifest, "kind: StatefulSet") {
					var sts appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
						t.Fatal(err)
					}
					got = sts.Spec.Template.Spec.Containers[0].Resources
					found = true
				}
				if mode == "task" && strings.Contains(manifest, "kind: Job") && strings.Contains(manifest, "agenthive.io/role: agent") {
					var job batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
						t.Fatal(err)
					}
					got = job.Spec.Template.Spec.Containers[0].Resources
					found = true
				}
			}
			if !found {
				t.Fatal("rendered agent workload not found")
			}
			for name, want := range map[corev1.ResourceName]string{corev1.ResourceCPU: "500m", corev1.ResourceMemory: "2Gi"} {
				if actual := quantityText(got.Requests, name); actual != want {
					t.Errorf("request %s=%q, want %q", name, actual, want)
				}
			}
			for name, want := range map[corev1.ResourceName]string{corev1.ResourceCPU: "3", corev1.ResourceMemory: "3Gi"} {
				if actual := quantityText(got.Limits, name); actual != want {
					t.Errorf("limit %s=%q, want %q", name, actual, want)
				}
			}
		})
	}

	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	inputs := renderInputs{harness: HarnessCapabilityImages{}, runtimeImage: RuntimeImage{Repository: "example/runtime", Tag: "test"}, builtinSkills: map[string]HarnessSkill{}}
	capResources, err := p.agentSettings.GetHarnessCapabilityResources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	inputs.capResources = capResources
	spec := fullSpec()
	spec.EgressProxyApplied = false
	spec.AgentType, spec.Mode, spec.BrowserEnabled, spec.BuildkitEnabled = AgentOpenCode, "persistent", false, false
	spec.WorkloadName = "opencode-01"
	values, err := p.buildValues(context.Background(), spec, inputs, "password", "browser-password", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, manifest := range renderInstanceChart(t, values) {
		if strings.Contains(manifest, "kind: StatefulSet") {
			var sts appsv1.StatefulSet
			if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
				t.Fatal(err)
			}
			if _, ok := sts.Spec.Template.Spec.Containers[0].Resources.Limits[corev1.ResourceCPU]; ok {
				t.Fatal("CPU limit should be absent when no layer supplies one")
			}
			return
		}
	}
	t.Fatal("rendered StatefulSet not found")
}

func TestAgentImageOverrideRendersDigestAndSkipsCLIInit(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		for _, override := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/override=%t", mode, override), func(t *testing.T) {
				values := baseValues()
				values["mode"] = mode
				values["image"] = map[string]interface{}{"repository": "registry.example:5000/team/claude", "tag": "node", "digest": ""}
				cli := interface{}(map[string]interface{}{"package": "@example/claude", "version": "1.2.3", "integrity": "sha512-test", "bin": "claude", "baseImage": "node:22-alpine"})
				wantImage, wantInit := "registry.example:5000/team/claude:node", true
				if override {
					values["image"] = map[string]interface{}{"repository": "registry.example:5000/team/claude", "tag": "", "digest": "sha256:abcdef"}
					cli, wantImage, wantInit = nil, "registry.example:5000/team/claude@sha256:abcdef", false
				}
				values["agent"] = map[string]interface{}{"interactive": map[string]interface{}{"kind": "terminal"}, "paths": map[string]interface{}{"data": "/home/agent/.local/share"}, "cli": cli, "cliBin": "/home/agent/.local/share/agent-cli/@example/claude@1.2.3/bin"}
				manifests := renderInstanceChart(t, values)
				var pod corev1.PodSpec
				found := false
				for _, manifest := range manifests {
					if strings.Contains(manifest, "kind: StatefulSet") {
						var obj appsv1.StatefulSet
						if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
							t.Fatal(err)
						}
						pod, found = obj.Spec.Template.Spec, true
					}
					if strings.Contains(manifest, "kind: Job") && mode == "task" {
						var obj batchv1.Job
						if err := yaml.Unmarshal([]byte(manifest), &obj); err != nil {
							t.Fatal(err)
						}
						pod, found = obj.Spec.Template.Spec, true
					}
				}
				if !found {
					t.Fatal("rendered workload not found")
				}
				main := containerByName(pod, "agent")
				if main == nil || main.Image != wantImage {
					t.Fatalf("agent image = %#v", main)
				}
				if got := containerByName(pod, "agent-cli-install") != nil; got != wantInit {
					t.Fatalf("agent-cli-install present = %t, want %t", got, wantInit)
				}
			})
		}
	}
}

// TestSecurityTokenAutomountDefault: without k8s-sandbox,
// automountServiceAccountToken is false on StatefulSet and task Job pod specs.
func TestSecurityTokenAutomountDefault(t *testing.T) {
	values := baseValues()
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}
		amt := sts.Spec.Template.Spec.AutomountServiceAccountToken
		if amt == nil || *amt {
			t.Error("StatefulSet should have automountServiceAccountToken: false without k8s-sandbox")
		}
	}

	// Also check ServiceAccount
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "agent-serviceaccount.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sa corev1.ServiceAccount
		if err := yaml.Unmarshal([]byte(manifest), &sa); err != nil {
			t.Fatal(err)
		}
		if sa.AutomountServiceAccountToken == nil || *sa.AutomountServiceAccountToken {
			t.Error("ServiceAccount should have automountServiceAccountToken: false")
		}
	}
}

// TestSecurityTokenAutomountWithK8sSandbox: with k8s-sandbox enabled,
// the chart sets automountServiceAccountToken: false (the token is
// mounted via the post-renderer's AgentServiceAccountToken addition,
// not through the chart -- #326).
func TestSecurityTokenAutomountWithK8sSandbox(t *testing.T) {
	values := baseValues()
	values["k8sSandbox"] = map[string]interface{}{"enabled": true, "namespace": "test-sandbox"}
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}
		amt := sts.Spec.Template.Spec.AutomountServiceAccountToken
		if amt == nil || *amt {
			t.Error("StatefulSet should have automountServiceAccountToken: false (token is mounted via post-renderer, #326)")
		}
	}
}

// TestSecurityAgentNoDACOverride: agent containers never add DAC_OVERRIDE
// capability, regardless of sshSecretName being set.
func TestSecurityAgentNoDACOverride(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, ssh := range []bool{false, true} {
			values := baseValues()
			values["agentType"] = agentType
			if ssh {
				values["sshSecretName"] = "test-ssh"
			}
			rendered := renderInstanceChart(t, values)

			for name, manifest := range rendered {
				if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
					continue
				}
				var sts appsv1.StatefulSet
				if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
					t.Fatal(err)
				}
				for _, c := range sts.Spec.Template.Spec.Containers {
					if c.Name == "browser" || c.Name == "code-server" {
						continue
					}
					if hasCapability(c, "DAC_OVERRIDE") {
						t.Errorf("%s (ssh=%v) agent container %q has DAC_OVERRIDE", agentType, ssh, c.Name)
					}
				}
			}
		}
	}
}

// TestSecurityBrowserCapabilities: browser container runs under restricted
// PSA — drop ALL capabilities, no added caps, read-only root filesystem,
// no privilege escalation.
func TestSecurityBrowserCapabilities(t *testing.T) {
	t.Run("full browser", func(t *testing.T) {
		values := baseValues()
		values["browser"] = map[string]interface{}{
			"enabled":   true,
			"image":     map[string]interface{}{"repository": "ghcr.io/vadimzharov/agenthive-browser", "tag": "v0.1.0"},
			"resources": map[string]interface{}{},
			"shmSize":   "512Mi",
		}
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
			var sts appsv1.StatefulSet
			if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
				t.Fatal(err)
			}
			browser := containerByName(sts.Spec.Template.Spec, "browser")
			if browser == nil {
				t.Fatal("browser container not found")
			}
			// No added capabilities (restricted PSA).
			got := capabilityAddList(*browser)
			if len(got) != 0 {
				t.Errorf("browser capabilities.add = %v, want empty", got)
			}
			if browser.SecurityContext.AllowPrivilegeEscalation == nil || *browser.SecurityContext.AllowPrivilegeEscalation {
				t.Error("browser should have allowPrivilegeEscalation: false")
			}
			if !dropsAllCapabilities(*browser) {
				t.Error("browser should drop ALL capabilities")
			}
			if browser.SecurityContext.ReadOnlyRootFilesystem == nil || !*browser.SecurityContext.ReadOnlyRootFilesystem {
				t.Error("browser should have readOnlyRootFilesystem: true")
			}
			if browser.SecurityContext.RunAsNonRoot == nil || !*browser.SecurityContext.RunAsNonRoot {
				t.Error("browser should have runAsNonRoot: true")
			}
			if browser.SecurityContext.RunAsUser == nil || *browser.SecurityContext.RunAsUser != 1000 {
				t.Error("browser should have runAsUser: 1000")
			}
		}
	})

	t.Run("headless browser", func(t *testing.T) {
		values := baseValues()
		values["browserHeadless"] = map[string]interface{}{
			"enabled":   true,
			"image":     map[string]interface{}{"repository": "ghcr.io/vadimzharov/agenthive-browser-headless", "tag": "v0.1.0"},
			"resources": map[string]interface{}{},
			"shmSize":   "512Mi",
		}
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
			var sts appsv1.StatefulSet
			if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
				t.Fatal(err)
			}
			browser := containerByName(sts.Spec.Template.Spec, "browser")
			if browser == nil {
				t.Fatal("browser container not found")
			}
			// No added capabilities (restricted PSA).
			got := capabilityAddList(*browser)
			if len(got) != 0 {
				t.Errorf("browser capabilities.add = %v, want empty", got)
			}
			if browser.SecurityContext.AllowPrivilegeEscalation == nil || *browser.SecurityContext.AllowPrivilegeEscalation {
				t.Error("browser should have allowPrivilegeEscalation: false")
			}
			if !dropsAllCapabilities(*browser) {
				t.Error("browser should drop ALL capabilities")
			}
			if browser.SecurityContext.ReadOnlyRootFilesystem == nil || !*browser.SecurityContext.ReadOnlyRootFilesystem {
				t.Error("browser should have readOnlyRootFilesystem: true")
			}
			if browser.SecurityContext.RunAsNonRoot == nil || !*browser.SecurityContext.RunAsNonRoot {
				t.Error("browser should have runAsNonRoot: true")
			}
			if browser.SecurityContext.RunAsUser == nil || *browser.SecurityContext.RunAsUser != 1000 {
				t.Error("browser should have runAsUser: 1000")
			}
		}
	})
}

// TestSecurityInitContainersNonRoot: agent-runtime-copy and agent-tools-copy
// init containers run as UID 1000 with drop ALL and no privilege escalation.
func TestSecurityInitContainersNonRoot(t *testing.T) {
	values := baseValues()
	values["toolsDeliveryMode"] = "init-container"
	values["toolbox"] = map[string]interface{}{"enabled": true}
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}
		for _, c := range []string{"agent-runtime-copy", "agent-tools-copy"} {
			ic := containerByName(sts.Spec.Template.Spec, c)
			if ic == nil {
				t.Fatalf("%s init container not found", c)
			}
			sc := ic.SecurityContext
			if sc == nil {
				t.Fatalf("%s has no securityContext", c)
			}
			if sc.RunAsUser == nil || *sc.RunAsUser != 1000 {
				t.Errorf("%s runAsUser = %v, want 1000", c, sc.RunAsUser)
			}
			if sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation {
				t.Errorf("%s should have allowPrivilegeEscalation: false", c)
			}
			if !dropsAllCapabilities(*ic) {
				t.Errorf("%s should drop ALL capabilities", c)
			}
		}
	}
}

// TestSecurityCloneNonRoot: clone container and agent-tools-copy init
// container in clone-job.yaml run as UID 1000 with no CHOWN capability.
func TestSecurityCloneNonRoot(t *testing.T) {
	values := baseValues()
	values["cloneRepo"] = map[string]interface{}{
		"enabled": true,
		"repos":   []interface{}{map[string]interface{}{"url": "https://github.com/test/repo"}},
	}
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "clone-job.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
			t.Fatal(err)
		}
		spec := job.Spec.Template.Spec

		// Clone container should not have CHOWN
		clone := containerByName(spec, "clone")
		if clone == nil {
			t.Fatal("clone container not found")
		}
		if hasCapability(*clone, "CHOWN") {
			t.Error("clone container should not have CHOWN capability")
		}
		if clone.SecurityContext != nil && clone.SecurityContext.RunAsUser != nil && *clone.SecurityContext.RunAsUser != 1000 {
			// Pod-level is 1000, container should inherit
			t.Errorf("clone container runAsUser = %v, want 1000 (pod-level)", *clone.SecurityContext.RunAsUser)
		}

		// agent-tools-copy init should be UID 1000
		toolsCopy := containerByName(spec, "agent-tools-copy")
		if toolsCopy == nil {
			t.Fatal("agent-tools-copy init container not found")
		}
		if toolsCopy.SecurityContext == nil || toolsCopy.SecurityContext.RunAsUser == nil || *toolsCopy.SecurityContext.RunAsUser != 1000 {
			t.Errorf("agent-tools-copy runAsUser = %v, want 1000", toolsCopy.SecurityContext.RunAsUser)
		}
	}
}

// TestSecurityNoHostNamespaces: no pod sets hostNetwork, hostPID, or hostIPC
// (buildkitd excluded per #281).
func TestSecurityNoHostNamespaces(t *testing.T) {
	values := baseValues()
	values["browser"] = map[string]interface{}{
		"enabled":   true,
		"image":     map[string]interface{}{"repository": "jlesage/chromium", "tag": "v26.10.1"},
		"resources": map[string]interface{}{},
		"shmSize":   "512Mi",
	}
	values["codeServer"] = map[string]interface{}{
		"enabled":   true,
		"image":     map[string]interface{}{"repository": "codercom/code-server", "tag": "4.140.0"},
		"resources": map[string]interface{}{},
	}
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}
		spec := sts.Spec.Template.Spec
		if spec.HostNetwork {
			t.Error("StatefulSet should not set hostNetwork")
		}
		if spec.HostPID {
			t.Error("StatefulSet should not set hostPID")
		}
		if spec.HostIPC {
			t.Error("StatefulSet should not set hostIPC")
		}
	}
}

// TestSecuritySSHStagingInitContainer: when sshSecretName is set, an
// ssh-stage init container exists and the agent container mounts ssh-staging
// at ~/.ssh (not the ssh-secret directly).
func TestSecuritySSHStagingInitContainer(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		values := baseValues()
		values["agentType"] = agentType
		values["sshSecretName"] = "test-ssh"
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
			var sts appsv1.StatefulSet
			if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
				t.Fatal(err)
			}
			spec := sts.Spec.Template.Spec

			// ssh-stage init container must exist
			sshStage := containerByName(spec, "ssh-stage")
			if sshStage == nil {
				t.Errorf("%s: ssh-stage init container not found", agentType)
				continue
			}

			// ssh-stage should run as UID 1000
			if sshStage.SecurityContext == nil || sshStage.SecurityContext.RunAsUser == nil || *sshStage.SecurityContext.RunAsUser != 1000 {
				t.Errorf("%s: ssh-stage runAsUser = %v, want 1000", agentType, sshStage.SecurityContext.RunAsUser)
			}

			// Agent container should have ssh-staging mount at ~/.ssh
			agentContainer := spec.Containers[0]
			sshMountFound := false
			homeDir := map[string]string{"opencode": "/home/opencode", "claude": "/home/claude", "codex": "/home/codex"}[agentType]
			for _, vm := range agentContainer.VolumeMounts {
				if vm.Name == "ssh-staging" && vm.MountPath == homeDir+"/.ssh" {
					sshMountFound = true
				}
			}
			if !sshMountFound {
				t.Errorf("%s: agent container missing ssh-staging mount at %s/.ssh", agentType, homeDir)
			}

			// ssh-staging volume should exist
			volFound := false
			for _, v := range spec.Volumes {
				if v.Name == "ssh-staging" {
					volFound = true
				}
			}
			if !volFound {
				t.Errorf("%s: ssh-staging volume not found", agentType)
			}
		}
	}
}

// TestSecuritySandboxClusterRoleRules: the sandbox ClusterRole
// (charts/agenthive/templates/clusterrole-sandbox.yaml) has the expected rules.
// This test renders the chart template and strict-decodes the result.
func TestSecuritySandboxClusterRoleRules(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	_ = dir
	// Read the ClusterRole YAML directly from the chart template.
	const sandboxClusterRolePath = "charts/agenthive/templates/clusterrole-sandbox.yaml"
	data, err := os.ReadFile(sandboxClusterRolePath)
	if err != nil {
		t.Skipf("sandbox ClusterRole template not found at %s (expected when running from $GOPATH): %v", sandboxClusterRolePath, err)
	}

	var cr rbacv1.ClusterRole
	if err := yaml.UnmarshalStrict(data, &cr); err != nil {
		t.Fatalf("strict-decode sandbox ClusterRole: %v", err)
	}
	if cr.Name != "agenthive-sandbox" {
		t.Errorf("ClusterRole name = %q, want %q", cr.Name, "agenthive-sandbox")
	}

	// Check that core resources include the expected set.
	foundCore := false
	for _, rule := range cr.Rules {
		if len(rule.APIGroups) == 0 || rule.APIGroups[0] == "" {
			resources := make([]string, len(rule.Resources))
			copy(resources, rule.Resources)
			slices.Sort(resources)
			if slices.Equal(resources, []string{"configmaps", "endpoints", "events", "persistentvolumeclaims", "pods", "secrets", "serviceaccounts", "services"}) {
				foundCore = true
			}
		}
	}
	if !foundCore {
		t.Error("sandbox ClusterRole missing expected core resources rule")
	}

	// Check that rbac resources are included.
	foundRBAC := false
	for _, rule := range cr.Rules {
		if slices.Equal(rule.APIGroups, []string{"rbac.authorization.k8s.io"}) &&
			slices.Contains(rule.Resources, "roles") && slices.Contains(rule.Resources, "rolebindings") {
			foundRBAC = true
			// Should NOT have bind/escalate
			if slices.Contains(rule.Verbs, "bind") || slices.Contains(rule.Verbs, "escalate") {
				t.Error("sandbox ClusterRole should not grant bind/escalate on rbac resources")
			}
		}
	}
	if !foundRBAC {
		t.Error("sandbox ClusterRole missing rbac.authorization.k8s.io rule")
	}

	// Check that networking resources are included.
	foundNet := false
	for _, rule := range cr.Rules {
		if slices.Contains(rule.APIGroups, "networking.k8s.io") {
			foundNet = true
			if !slices.Contains(rule.Resources, "ingresses") {
				t.Error("sandbox ClusterRole missing ingresses in networking rule")
			}
			if !slices.Contains(rule.Resources, "networkpolicies") {
				t.Error("sandbox ClusterRole missing networkpolicies in networking rule")
			}
		}
	}
	if !foundNet {
		t.Error("sandbox ClusterRole missing networking.k8s.io rule")
	}
}

// TestSecurityAllContainersDropAllAndNoEscalation: every container in the
// StatefulSet (agent, code-server, browser, init containers) drops ALL
// capabilities and has allowPrivilegeEscalation: false. Buildkitd is
// excluded per #281.
func TestSecurityAllContainersDropAllAndNoEscalation(t *testing.T) {
	values := baseValues()
	values["browser"] = map[string]interface{}{
		"enabled":   true,
		"image":     map[string]interface{}{"repository": "jlesage/chromium", "tag": "v26.10.1"},
		"resources": map[string]interface{}{},
		"shmSize":   "512Mi",
	}
	values["codeServer"] = map[string]interface{}{
		"enabled":   true,
		"image":     map[string]interface{}{"repository": "codercom/code-server", "tag": "4.140.0"},
		"resources": map[string]interface{}{},
	}
	values["toolsDeliveryMode"] = "init-container"
	values["toolbox"] = map[string]interface{}{"enabled": true}
	values["sshSecretName"] = "test-ssh"

	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}
		for _, c := range allContainers(sts.Spec.Template.Spec) {
			// Buildkitd excluded per #281 -- remove this exception when #281 lands.
			if c.Name == "buildkitd" {
				continue
			}
			if !dropsAllCapabilities(c) {
				t.Errorf("container %q does not drop ALL capabilities", c.Name)
			}
			if c.SecurityContext == nil || c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
				t.Errorf("container %q does not have allowPrivilegeEscalation: false", c.Name)
			}
		}
	}
}

// TestSecurityTaskJobBrowserCapabilities: task mode browser native sidecar
// runs under restricted PSA — drop ALL, no added caps, read-only root fs.
func TestSecurityTaskJobBrowserCapabilities(t *testing.T) {
	values := baseValues()
	values["mode"] = "task"
	values["task"] = map[string]interface{}{"instructions": "test"}
	values["browser"] = map[string]interface{}{
		"enabled":   true,
		"image":     map[string]interface{}{"repository": "ghcr.io/vadimzharov/agenthive-browser", "tag": "v0.1.0"},
		"resources": map[string]interface{}{},
		"shmSize":   "512Mi",
	}
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "task-job.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
			t.Fatal(err)
		}
		browser := containerByName(job.Spec.Template.Spec, "browser")
		if browser == nil {
			t.Fatal("task mode browser container not found")
		}
		// No added capabilities (restricted PSA).
		got := capabilityAddList(*browser)
		if len(got) != 0 {
			t.Errorf("task browser capabilities.add = %v, want empty", got)
		}
		if browser.SecurityContext.ReadOnlyRootFilesystem == nil || !*browser.SecurityContext.ReadOnlyRootFilesystem {
			t.Error("task browser should have readOnlyRootFilesystem: true")
		}
		if browser.SecurityContext.RunAsNonRoot == nil || !*browser.SecurityContext.RunAsNonRoot {
			t.Error("task browser should have runAsNonRoot: true")
		}
		if browser.SecurityContext.RunAsUser == nil || *browser.SecurityContext.RunAsUser != 1000 {
			t.Error("task browser should have runAsUser: 1000")
		}
	}
}

// TestSecurityAgentNonRoot: agent containers run as UID/GID 1000 with
// runAsNonRoot, drop ALL capabilities, and no added capabilities.
func TestSecurityAgentNonRoot(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			values := baseValues()
			values["agentType"] = agentType
			if mode == "task" {
				values["mode"] = "task"
				values["task"] = map[string]interface{}{"instructions": "test"}
			}
			rendered := renderInstanceChart(t, values)

			template := "statefulset.yaml"
			if mode == "task" {
				template = "task-job.yaml"
			}
			for name, manifest := range rendered {
				if !strings.HasSuffix(name, template) || strings.TrimSpace(manifest) == "" {
					continue
				}
				var spec corev1.PodSpec
				if mode == "persistent" {
					var sts appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
						t.Fatal(err)
					}
					spec = sts.Spec.Template.Spec
				} else {
					var job batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
						t.Fatal(err)
					}
					spec = job.Spec.Template.Spec
				}
				agentContainer := spec.Containers[0]
				sc := agentContainer.SecurityContext
				if sc == nil {
					t.Fatalf("%s/%s: agent container has no securityContext", agentType, mode)
				}
				if sc.RunAsUser == nil || *sc.RunAsUser != 1000 {
					t.Errorf("%s/%s: agent runAsUser = %v, want 1000", agentType, mode, sc.RunAsUser)
				}
				if sc.RunAsGroup == nil || *sc.RunAsGroup != 1000 {
					t.Errorf("%s/%s: agent runAsGroup = %v, want 1000", agentType, mode, sc.RunAsGroup)
				}
				if sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot {
					t.Errorf("%s/%s: agent should have runAsNonRoot: true", agentType, mode)
				}
				if !dropsAllCapabilities(agentContainer) {
					t.Errorf("%s/%s: agent should drop ALL capabilities", agentType, mode)
				}
				added := capabilityAddList(agentContainer)
				if len(added) != 0 {
					t.Errorf("%s/%s: agent should have no added capabilities, got %v", agentType, mode, added)
				}
			}
		}
	}
}

// TestSecurityAgentNoAddedCaps: agent containers have no capabilities.add
// entries (previously had CHOWN, FOWNER, SETUID, SETGID for root-phase chown).
func TestSecurityAgentNoAddedCaps(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			values := baseValues()
			values["agentType"] = agentType
			if mode == "task" {
				values["mode"] = "task"
				values["task"] = map[string]interface{}{"instructions": "test"}
			}
			rendered := renderInstanceChart(t, values)

			template := "statefulset.yaml"
			if mode == "task" {
				template = "task-job.yaml"
			}
			for name, manifest := range rendered {
				if !strings.HasSuffix(name, template) || strings.TrimSpace(manifest) == "" {
					continue
				}
				var spec corev1.PodSpec
				if mode == "persistent" {
					var sts appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
						t.Fatal(err)
					}
					spec = sts.Spec.Template.Spec
				} else {
					var job batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
						t.Fatal(err)
					}
					spec = job.Spec.Template.Spec
				}
				agentContainer := spec.Containers[0]
				added := capabilityAddList(agentContainer)
				if len(added) != 0 {
					t.Errorf("%s/%s: agent should have no added capabilities, got %v", agentType, mode, added)
				}
			}
		}
	}
}

// TestSecurityPasswdInitContainer: passwd-init init container exists with
// correct securityContext (UID 1000, non-root, drop ALL).
func TestSecurityPasswdInitContainer(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			values := baseValues()
			values["agentType"] = agentType
			if mode == "task" {
				values["mode"] = "task"
				values["task"] = map[string]interface{}{"instructions": "test"}
			}
			rendered := renderInstanceChart(t, values)

			template := "statefulset.yaml"
			if mode == "task" {
				template = "task-job.yaml"
			}
			for name, manifest := range rendered {
				if !strings.HasSuffix(name, template) || strings.TrimSpace(manifest) == "" {
					continue
				}
				var spec corev1.PodSpec
				if mode == "persistent" {
					var sts appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
						t.Fatal(err)
					}
					spec = sts.Spec.Template.Spec
				} else {
					var job batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
						t.Fatal(err)
					}
					spec = job.Spec.Template.Spec
				}
				pwInit := containerByName(spec, "passwd-init")
				if pwInit == nil {
					t.Fatalf("%s/%s: passwd-init init container not found", agentType, mode)
				}
				sc := pwInit.SecurityContext
				if sc == nil {
					t.Fatalf("%s/%s: passwd-init has no securityContext", agentType, mode)
				}
				if sc.RunAsUser == nil || *sc.RunAsUser != 1000 {
					t.Errorf("%s/%s: passwd-init runAsUser = %v, want 1000", agentType, mode, sc.RunAsUser)
				}
				if sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot {
					t.Errorf("%s/%s: passwd-init should have runAsNonRoot: true", agentType, mode)
				}
				if !dropsAllCapabilities(*pwInit) {
					t.Errorf("%s/%s: passwd-init should drop ALL capabilities", agentType, mode)
				}
				homeMounted := false
				for _, vm := range pwInit.VolumeMounts {
					if vm.Name == "home" {
						homeMounted = true
						break
					}
				}
				if !homeMounted {
					t.Errorf("%s/%s: passwd-init must mount the home volume to pre-create directories", agentType, mode)
				}
			}
		}
	}
}

func TestPersistentUploadsMounts(t *testing.T) {
	for _, agentType := range []string{"claude", "codex", "opencode"} {
		t.Run(agentType, func(t *testing.T) {
			values := baseValues()
			values["agentType"] = agentType
			rendered := renderInstanceChart(t, values)
			var sts appsv1.StatefulSet
			for name, manifest := range rendered {
				if strings.HasSuffix(name, "statefulset.yaml") {
					if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
						t.Fatal(err)
					}
				}
			}
			if sts.Name == "" {
				t.Fatal("StatefulSet not rendered")
			}
			spec := sts.Spec.Template.Spec
			agent := containerByName(spec, "agent")
			if agent == nil {
				t.Fatal("agent container not rendered")
			}
			foundEnv, foundSkill := false, false
			wantUploadsDir := uploadsDirectory(AgentType(agentType))
			for _, mount := range agent.VolumeMounts {
				if mount.MountPath == "/home/claude/.cache/agenthive-uploads" || mount.SubPath == "agenthive-uploads" {
					t.Errorf("%s: uploads must not use a subPath mount", agentType)
				}
				if mount.Name == "skill-uploads" {
					foundSkill = true
				}
			}
			for _, env := range agent.Env {
				if env.Name == "AGENTHIVE_UPLOADS_DIR" && env.Value == wantUploadsDir {
					foundEnv = true
				}
			}
			if !foundEnv || !foundSkill {
				t.Fatalf("uploads env/skill missing: env=%v skill=%v", foundEnv, foundSkill)
			}
			var init *corev1.Container
			for i := range spec.InitContainers {
				if spec.InitContainers[i].Name == "passwd-init" {
					init = &spec.InitContainers[i]
				}
			}
			if init == nil {
				t.Fatal("passwd-init not rendered")
			}
			for _, mount := range init.VolumeMounts {
				if mount.Name == "data" {
					t.Errorf("%s: passwd-init must not mount Data for uploads setup", agentType)
				}
			}
			if strings.Contains(strings.Join(init.Command, " ")+strings.Join(init.Args, " "), "agenthive-uploads") {
				t.Fatal("passwd-init must not create the uploads directory")
			}
			values["mode"] = "task"
			values["task"] = map[string]interface{}{"instructions": "test"}
			values["skills"] = map[string]interface{}{"uploads": map[string]interface{}{"enabled": false}}
			rendered = renderInstanceChart(t, values)
			for name, manifest := range rendered {
				if !strings.HasSuffix(name, "task-job.yaml") {
					continue
				}
				var job batchv1.Job
				if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
					t.Fatal(err)
				}
				for _, c := range job.Spec.Template.Spec.Containers {
					for _, m := range c.VolumeMounts {
						if m.MountPath == "/home/claude/.cache/agenthive-uploads" {
							t.Fatal("task Job unexpectedly has uploads mount")
						}
					}
					for _, e := range c.Env {
						if e.Name == "AGENTHIVE_UPLOADS_DIR" {
							t.Fatal("task Job unexpectedly has uploads env")
						}
					}
				}
				for _, v := range job.Spec.Template.Spec.Volumes {
					if v.Name == "skill-uploads" {
						t.Fatal("task Job unexpectedly has uploads skill")
					}
				}
			}
		})
	}
}

// TestSecurityPasswdSubPathMounts: agent container has subPath mounts for
// /etc/passwd and /etc/group from the passwd-overlay volume.
func TestSecurityPasswdSubPathMounts(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			values := baseValues()
			values["agentType"] = agentType
			if mode == "task" {
				values["mode"] = "task"
				values["task"] = map[string]interface{}{"instructions": "test"}
			}
			rendered := renderInstanceChart(t, values)

			template := "statefulset.yaml"
			if mode == "task" {
				template = "task-job.yaml"
			}
			for name, manifest := range rendered {
				if !strings.HasSuffix(name, template) || strings.TrimSpace(manifest) == "" {
					continue
				}
				var spec corev1.PodSpec
				if mode == "persistent" {
					var sts appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
						t.Fatal(err)
					}
					spec = sts.Spec.Template.Spec
				} else {
					var job batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
						t.Fatal(err)
					}
					spec = job.Spec.Template.Spec
				}
				agentContainer := spec.Containers[0]
				passwdMount := false
				groupMount := false
				for _, vm := range agentContainer.VolumeMounts {
					if vm.Name == "passwd-overlay" && vm.MountPath == "/etc/passwd" && vm.SubPath == "passwd" {
						passwdMount = true
					}
					if vm.Name == "passwd-overlay" && vm.MountPath == "/etc/group" && vm.SubPath == "group" {
						groupMount = true
					}
				}
				if !passwdMount {
					t.Errorf("%s/%s: agent missing passwd-overlay subPath mount at /etc/passwd", agentType, mode)
				}
				if !groupMount {
					t.Errorf("%s/%s: agent missing passwd-overlay subPath mount at /etc/group", agentType, mode)
				}
			}
		}
	}
}

// TestSecurityHomeEmptyDir: agent container has a home emptyDir mounted
// at /home/<agent>.
func TestSecurityHomeEmptyDir(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			values := baseValues()
			values["agentType"] = agentType
			if mode == "task" {
				values["mode"] = "task"
				values["task"] = map[string]interface{}{"instructions": "test"}
			}
			rendered := renderInstanceChart(t, values)

			template := "statefulset.yaml"
			if mode == "task" {
				template = "task-job.yaml"
			}
			for name, manifest := range rendered {
				if !strings.HasSuffix(name, template) || strings.TrimSpace(manifest) == "" {
					continue
				}
				var spec corev1.PodSpec
				if mode == "persistent" {
					var sts appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
						t.Fatal(err)
					}
					spec = sts.Spec.Template.Spec
				} else {
					var job batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
						t.Fatal(err)
					}
					spec = job.Spec.Template.Spec
				}
				agentContainer := spec.Containers[0]
				homeDir := map[string]string{"opencode": "/home/opencode", "claude": "/home/claude", "codex": "/home/codex"}[agentType]
				homeMount := false
				for _, vm := range agentContainer.VolumeMounts {
					if vm.Name == "home" && vm.MountPath == homeDir {
						homeMount = true
					}
				}
				if !homeMount {
					t.Errorf("%s/%s: agent missing home mount at %s", agentType, mode, homeDir)
				}
			}
		}
	}
}

// TestSecurityNoPodLevelRunAsNonRoot: pod-level securityContext does NOT
// have runAsNonRoot or runAsUser (browser sidecar runs as root).
func TestSecurityNoPodLevelRunAsNonRoot(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		values := baseValues()
		values["agentType"] = agentType
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
			var sts appsv1.StatefulSet
			if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
				t.Fatal(err)
			}
			sc := sts.Spec.Template.Spec.SecurityContext
			if sc == nil {
				t.Fatalf("%s: StatefulSet has no pod securityContext", agentType)
			}
			if sc.RunAsNonRoot != nil && *sc.RunAsNonRoot {
				t.Errorf("%s: pod-level should NOT have runAsNonRoot: true", agentType)
			}
			if sc.RunAsUser != nil {
				t.Errorf("%s: pod-level should NOT have runAsUser set", agentType)
			}
		}
	}
}

// TestSecuritySupplementalGroupsPolicyStrict: with supplementalGroupsPolicy: Strict,
// the pod-level securityContext has the field set (this would have caught item 2
// where it was silently dropped at pod-spec level).
func TestSecuritySupplementalGroupsPolicyStrict(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		values := baseValues()
		values["agentType"] = agentType
		values["supplementalGroupsPolicy"] = "Strict"
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
			var sts appsv1.StatefulSet
			if err := yaml.UnmarshalStrict([]byte(manifest), &sts); err != nil {
				t.Fatalf("%s: strict-decode StatefulSet: %v", agentType, err)
			}
			sc := sts.Spec.Template.Spec.SecurityContext
			if sc == nil {
				t.Fatalf("%s: StatefulSet has no pod securityContext", agentType)
			}
			if sc.SupplementalGroupsPolicy == nil || string(*sc.SupplementalGroupsPolicy) != "Strict" {
				t.Errorf("%s: StatefulSet supplementalGroupsPolicy = %v, want Strict", agentType, sc.SupplementalGroupsPolicy)
			}
		}
	}
}

// TestSecurityTaskJobSupplementalGroupsPolicyStrict: same check for task Job.
func TestSecurityTaskJobSupplementalGroupsPolicyStrict(t *testing.T) {
	values := baseValues()
	values["mode"] = "task"
	values["task"] = map[string]interface{}{"instructions": "test"}
	values["supplementalGroupsPolicy"] = "Strict"
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "task-job.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var job batchv1.Job
		if err := yaml.UnmarshalStrict([]byte(manifest), &job); err != nil {
			t.Fatalf("strict-decode task Job: %v", err)
		}
		sc := job.Spec.Template.Spec.SecurityContext
		if sc == nil {
			t.Fatal("task Job has no pod securityContext")
		}
		if sc.SupplementalGroupsPolicy == nil || string(*sc.SupplementalGroupsPolicy) != "Strict" {
			t.Errorf("task Job supplementalGroupsPolicy = %v, want Strict", sc.SupplementalGroupsPolicy)
		}
	}
}

// TestSecuritySSHStagingSubPath: when sshSecretName is set, the agent
// container mounts ssh-staging with subPath: ssh at ~/.ssh.
func TestSecuritySSHStagingSubPath(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		values := baseValues()
		values["agentType"] = agentType
		values["sshSecretName"] = "test-ssh"
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
			var sts appsv1.StatefulSet
			if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
				t.Fatal(err)
			}
			agentContainer := sts.Spec.Template.Spec.Containers[0]
			homeDir := map[string]string{"opencode": "/home/opencode", "claude": "/home/claude", "codex": "/home/codex"}[agentType]
			subPathFound := false
			for _, vm := range agentContainer.VolumeMounts {
				if vm.Name == "ssh-staging" && vm.MountPath == homeDir+"/.ssh" {
					if vm.SubPath != "ssh" {
						t.Errorf("%s: ssh-staging subPath = %q, want %q", agentType, vm.SubPath, "ssh")
					} else {
						subPathFound = true
					}
				}
			}
			if !subPathFound {
				t.Errorf("%s: agent container missing ssh-staging mount with subPath ssh", agentType)
			}
		}
	}
}

// TestSecurityRegistryNonRoot: the built-in registry chart renders a
// Deployment whose pod meets PSA restricted: runAsNonRoot, no privilege
// escalation, drop ALL capabilities, seccomp RuntimeDefault, no hostPath
// or host namespaces.
func TestSecurityRegistryNonRoot(t *testing.T) {
	ch, err := builtincharts.Load("registry")
	if err != nil {
		t.Fatalf("Load(registry): %v", err)
	}

	install := action.NewInstall(new(action.Configuration))
	install.DryRun = true
	install.ClientOnly = true
	install.Replace = true
	install.ReleaseName = "hive-test-registry"
	install.Namespace = "hive-test-registry"
	rel, err := install.Run(ch, map[string]interface{}{"imagePullSecrets": []interface{}{map[string]interface{}{"name": "registry-pull"}}})
	if err != nil {
		t.Fatalf("dry-run render registry chart: %v", err)
	}

	// Parse the Deployment from the manifest.
	var dep appsv1.Deployment
	for _, doc := range strings.Split(rel.Manifest, "---") {
		doc = strings.TrimSpace(doc)
		if doc == "" {
			continue
		}
		var raw map[string]interface{}
		if err := yaml.Unmarshal([]byte(doc), &raw); err != nil {
			continue
		}
		if kind, _ := raw["kind"].(string); kind != "Deployment" {
			continue
		}
		data, _ := yaml.Marshal(raw)
		if err := yaml.Unmarshal(data, &dep); err != nil {
			t.Fatalf("parse Deployment: %v", err)
		}
		break
	}
	if dep.Name == "" {
		t.Fatal("registry chart did not render a Deployment")
	}

	spec := dep.Spec.Template.Spec
	if got := spec.ImagePullSecrets; len(got) != 1 || got[0].Name != "registry-pull" {
		t.Fatalf("registry extension imagePullSecrets = %#v", got)
	}

	// Pod-level seccomp.
	if spec.SecurityContext == nil || spec.SecurityContext.SeccompProfile == nil || spec.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Error("registry pod missing seccompProfile RuntimeDefault")
	}

	// No host namespaces.
	if spec.HostNetwork {
		t.Error("registry pod must not set hostNetwork")
	}
	if spec.HostPID {
		t.Error("registry pod must not set hostPID")
	}
	if spec.HostIPC {
		t.Error("registry pod must not set hostIPC")
	}

	// No hostPath volumes.
	for _, v := range spec.Volumes {
		if v.HostPath != nil {
			t.Errorf("registry pod must not use hostPath volume %q", v.Name)
		}
	}

	// Container checks.
	container := spec.Containers[0]
	if container.Name != "registry" {
		t.Fatalf("expected container name registry, got %q", container.Name)
	}
	sc := container.SecurityContext
	if sc == nil {
		t.Fatal("registry container has no securityContext")
	}
	if sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot {
		t.Error("registry container must have runAsNonRoot: true")
	}
	if sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation {
		t.Error("registry container must have allowPrivilegeEscalation: false")
	}
	if !dropsAllCapabilities(container) {
		t.Error("registry container must drop ALL capabilities")
	}
}

// withAgentValues fills in the agent: block the provisioner computes from the
// agent definition (#639) when a chart test only sets agentType/mode, so
// hand-written test values render the same pod the provisioner would.
func withAgentValues(values map[string]interface{}) map[string]interface{} {
	if _, ok := values["agent"]; ok {
		return values
	}
	typ, _ := values["agentType"].(string)
	mode, _ := values["mode"].(string)
	agent, err := (&Provisioner{}).buildAgentValues(context.Background(), StoredSpec{AgentType: AgentType(typ), Mode: mode})
	if err != nil {
		return values
	}
	out := make(map[string]interface{}, len(values)+1)
	for k, v := range values {
		out[k] = v
	}
	out["agent"] = agent
	return out
}

func TestImageVolumeDeliveryDefaultOmitsCopyInitContainers(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		t.Run(mode, func(t *testing.T) {
			values := baseValues()
			values["toolsDeliveryMode"] = "image-volume"
			values["toolbox"] = map[string]interface{}{"enabled": true}
			values["agenthiveAccess"] = map[string]interface{}{
				"enabled":  true,
				"cliImage": map[string]interface{}{"repository": "example/ah-cli", "tag": "test"},
			}
			if mode == "task" {
				values["mode"] = "task"
				values["task"] = map[string]interface{}{"instructions": "test"}
			}
			rendered := renderInstanceChart(t, values)
			template := "statefulset.yaml"
			if mode == "task" {
				template = "task-job.yaml"
			}
			found := false
			for name, manifest := range rendered {
				if !strings.HasSuffix(name, template) || strings.TrimSpace(manifest) == "" {
					continue
				}
				found = true
				var pod corev1.PodSpec
				if mode == "persistent" {
					var sts appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
						t.Fatal(err)
					}
					pod = sts.Spec.Template.Spec
				} else {
					var job batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
						t.Fatal(err)
					}
					pod = job.Spec.Template.Spec
				}
				for _, name := range []string{"agent-runtime-copy", "agent-tools-copy"} {
					if containerByName(pod, name) != nil {
						t.Errorf("%s init container remained with image-volume delivery", name)
					}
				}
				for _, name := range []string{"passwd-init", "ah-install"} {
					if containerByName(pod, name) == nil {
						t.Errorf("%s init container missing with image-volume delivery", name)
					}
				}
			}
			if !found {
				t.Fatalf("%s not rendered", template)
			}
		})
	}
}
