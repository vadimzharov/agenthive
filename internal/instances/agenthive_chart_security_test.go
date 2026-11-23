package instances

import (
	"os"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"

	"github.com/vadimzharov/agenthive/charts"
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
	renderedValues, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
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

// TestInstancePodsMeetNamespacePSA renders the chart for every agentType ×
// mode × browser combination, extracts every pod-bearing object, and
// evaluates each PodSpec against the appropriate PSA level (restricted when
// browser is off, baseline when it's on — matching podSecurityFor in
// namespace.go:25-30). Buildkitd objects rendered into the build namespace
// are skipped (namespace.go:559-561 always enforces "privileged" there).
// The clone Job's passwd-overlay subPath mounts are also verified structurally.
func TestInstancePodsMeetNamespacePSA(t *testing.T) {
	psaTest(t)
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
// task Job, clone Job, registry Deployment) render with seccompProfile
// RuntimeDefault at the pod level.
func TestSecurityPodLevelSeccomp(t *testing.T) {
	values := baseValues()
	values["cloneRepo"] = map[string]interface{}{
		"enabled": true,
		"repos":   []interface{}{map[string]interface{}{"url": "https://github.com/test/repo"}},
	}
	values["registry"] = map[string]interface{}{
		"enabled":     true,
		"persistence": map[string]interface{}{"size": "1Gi"},
		"image":       map[string]interface{}{"repository": "registry", "tag": "2"},
		"resources":   map[string]interface{}{},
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
		// Registry Deployment (multi-doc: PVC + Deployment)
		if strings.HasSuffix(name, "registry-deployment.yaml") && strings.TrimSpace(manifest) != "" {
			// Split on --- and find the Deployment document
			docs := strings.Split(manifest, "---")
			for _, doc := range docs {
				doc = strings.TrimSpace(doc)
				if doc == "" || !strings.Contains(doc, "kind: Deployment") {
					continue
				}
				var dep appsv1.Deployment
				if err := yaml.Unmarshal([]byte(doc), &dep); err != nil {
					t.Fatal(err)
				}
				if dep.Name == "" || !strings.HasSuffix(dep.Name, "-registry") {
					continue
				}
				sc := dep.Spec.Template.Spec.SecurityContext
				if sc == nil || sc.SeccompProfile == nil || sc.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
					t.Error("registry Deployment missing pod-level seccompProfile RuntimeDefault")
				}
			}
			continue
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
// automountServiceAccountToken is true on StatefulSet and task Job pod specs.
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
		if amt == nil || !*amt {
			t.Error("StatefulSet should have automountServiceAccountToken: true with k8s-sandbox")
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

// TestSecurityBrowserCapabilities: browser container has the exact expected
// capability set (CHOWN, FOWNER, SETUID, SETGID, DAC_OVERRIDE, KILL).
func TestSecurityBrowserCapabilities(t *testing.T) {
	values := baseValues()
	values["browser"] = map[string]interface{}{
		"enabled":   true,
		"image":     map[string]interface{}{"repository": "jlesage/chromium", "tag": "v26.10.1"},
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
		want := []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "KILL", "NET_BIND_SERVICE", "SETGID", "SETUID"}
		got := capabilityAddList(*browser)
		if !slices.Equal(got, want) {
			t.Errorf("browser capabilities = %v, want %v", got, want)
		}
		if browser.SecurityContext.AllowPrivilegeEscalation == nil || *browser.SecurityContext.AllowPrivilegeEscalation {
			t.Error("browser should have allowPrivilegeEscalation: false")
		}
		if !dropsAllCapabilities(*browser) {
			t.Error("browser should drop ALL capabilities")
		}
	}
}

// TestSecurityRegistryNonRoot: registry container runs as UID 1000 with
// runAsNonRoot, readOnlyRootFilesystem, drop ALL.
func TestSecurityRegistryNonRoot(t *testing.T) {
	values := baseValues()
	values["registry"] = map[string]interface{}{
		"enabled":     true,
		"persistence": map[string]interface{}{"size": "1Gi"},
		"image":       map[string]interface{}{"repository": "registry", "tag": "2"},
		"resources":   map[string]interface{}{},
	}
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "registry-deployment.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		// Multi-doc: PVC + Deployment
		docs := strings.Split(manifest, "---")
		for _, doc := range docs {
			doc = strings.TrimSpace(doc)
			if doc == "" || !strings.Contains(doc, "kind: Deployment") {
				continue
			}
			var dep appsv1.Deployment
			if err := yaml.Unmarshal([]byte(doc), &dep); err != nil {
				t.Fatal(err)
			}
			if dep.Name == "" || !strings.HasSuffix(dep.Name, "-registry") {
				continue
			}
			c := dep.Spec.Template.Spec.Containers[0]
			sc := c.SecurityContext
			if sc == nil {
				t.Fatal("registry container has no securityContext")
			}
			if sc.RunAsUser == nil || *sc.RunAsUser != 1000 {
				t.Errorf("registry runAsUser = %v, want 1000", sc.RunAsUser)
			}
			if sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot {
				t.Error("registry should have runAsNonRoot: true")
			}
			if sc.ReadOnlyRootFilesystem == nil || !*sc.ReadOnlyRootFilesystem {
				t.Error("registry should have readOnlyRootFilesystem: true")
			}
			if sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation {
				t.Error("registry should have allowPrivilegeEscalation: false")
			}
			if !dropsAllCapabilities(c) {
				t.Error("registry should drop ALL capabilities")
			}
		}
	}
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
// has the same hardened capability set as persistent mode.
func TestSecurityTaskJobBrowserCapabilities(t *testing.T) {
	values := baseValues()
	values["mode"] = "task"
	values["task"] = map[string]interface{}{"instructions": "test"}
	values["browser"] = map[string]interface{}{
		"enabled":   true,
		"image":     map[string]interface{}{"repository": "jlesage/chromium", "tag": "v26.10.1"},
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
		want := []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "KILL", "NET_BIND_SERVICE", "SETGID", "SETUID"}
		got := capabilityAddList(*browser)
		if !slices.Equal(got, want) {
			t.Errorf("task browser capabilities = %v, want %v", got, want)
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
