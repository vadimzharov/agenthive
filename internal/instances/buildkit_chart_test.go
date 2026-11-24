package instances

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"sigs.k8s.io/yaml"

	"github.com/vadimzharov/agenthive/charts"
)

func buildkitValues(isolation string, userNamespace bool) map[string]interface{} {
	v := baseValues()
	v["buildkit"] = map[string]interface{}{
		"enabled":          true,
		"namespace":        "test-build",
		"isolation":        isolation,
		"userNamespace":    userNamespace,
		"runtimeClassName": "kata-qemu",
		"tls": map[string]interface{}{
			"serverSecretName": "test-buildkit-tls",
			"clientSecretName": "test-buildkit-client-tls",
		},
		"image": map[string]interface{}{
			"repository": "moby/buildkit",
			"tag":        "v0.35.1-rootless",
		},
		"resources": map[string]interface{}{},
		"persistence": map[string]interface{}{
			"size": "10Gi",
		},
	}
	return v
}

// TestBuildkitDefaultNoPrivileged: default render (rootless) has no
// privileged: true on buildkitd container.
func TestBuildkitSelectorMatchesRenderedDeployment(t *testing.T) {
	spec := StoredSpec{Namespace: "test-instance"}
	namespace, labels := (buildkitCapability{}).selector(spec)
	values := buildkitValues("rootless", true)
	values["buildkit"].(map[string]interface{})["namespace"] = namespace
	rendered := renderInstanceChart(t, values)

	found := false
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		for _, doc := range strings.Split(manifest, "---") {
			doc = strings.TrimSpace(doc)
			if doc == "" || !strings.Contains(doc, "kind: Deployment") {
				continue
			}
			var dep appsv1.Deployment
			if err := yaml.Unmarshal([]byte(doc), &dep); err != nil {
				t.Fatal(err)
			}
			found = true
			if dep.Namespace != namespace {
				t.Errorf("namespace = %q, want %q", dep.Namespace, namespace)
			}
			if !labelsMatch(dep.Spec.Selector.MatchLabels, labels) {
				t.Errorf("selector labels = %v, want %v", dep.Spec.Selector.MatchLabels, labels)
			}
			if !labelsMatch(dep.Spec.Template.Labels, labels) {
				t.Errorf("pod labels = %v, want %v", dep.Spec.Template.Labels, labels)
			}
		}
	}
	if !found {
		t.Fatal("rendered buildkitd Deployment not found")
	}
}

func labelsMatch(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	for key, value := range want {
		if got[key] != value {
			return false
		}
	}
	return true
}

func TestBuildkitDefaultNoPrivileged(t *testing.T) {
	values := buildkitValues("rootless", true)
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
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
			c := dep.Spec.Template.Spec.Containers[0]
			if c.SecurityContext != nil && c.SecurityContext.Privileged != nil && *c.SecurityContext.Privileged {
				t.Error("rootless buildkitd should not have privileged: true")
			}
		}
	}
}

// TestBuildkitNoHostPID: no hostPID: true on buildkitd pod spec.
func TestBuildkitNoHostPID(t *testing.T) {
	for _, isolation := range []string{"rootless", "kata", "privileged"} {
		values := buildkitValues(isolation, true)
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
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
				if dep.Spec.Template.Spec.HostPID {
					t.Errorf("isolation=%s: buildkitd should not set hostPID", isolation)
				}
			}
		}
	}
}

// TestBuildkitNoQemuInit: no qemu-binfmt initContainer on buildkitd pod.
func TestBuildkitNoQemuInit(t *testing.T) {
	for _, isolation := range []string{"rootless", "kata", "privileged"} {
		values := buildkitValues(isolation, true)
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
			if strings.Contains(manifest, "qemu-binfmt") {
				t.Errorf("isolation=%s: buildkitd manifest contains qemu-binfmt", isolation)
			}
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
				for _, ic := range dep.Spec.Template.Spec.InitContainers {
					if ic.Name == "qemu-binfmt" {
						t.Errorf("isolation=%s: buildkitd has qemu-binfmt initContainer", isolation)
					}
				}
			}
		}
	}
}

// TestBuildkitRootlessSecurityContext: rootless mode has the correct
// securityContext (UID 1000, seccomp/AppArmor Unconfined, drop ALL + add
// SETUID/SETGID).
func TestBuildkitRootlessSecurityContext(t *testing.T) {
	values := buildkitValues("rootless", true)
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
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
			c := dep.Spec.Template.Spec.Containers[0]
			sc := c.SecurityContext
			if sc == nil {
				t.Fatal("rootless buildkitd has no securityContext")
			}
			if sc.RunAsUser == nil || *sc.RunAsUser != 1000 {
				t.Errorf("runAsUser = %v, want 1000", sc.RunAsUser)
			}
			if sc.SeccompProfile == nil || sc.SeccompProfile.Type != "Unconfined" {
				t.Error("seccompProfile should be Unconfined")
			}
			if sc.AppArmorProfile == nil || sc.AppArmorProfile.Type != "Unconfined" {
				t.Error("appArmorProfile should be Unconfined")
			}
			if !dropsAllCapabilities(c) {
				t.Error("should drop ALL capabilities")
			}
			if !hasCapability(c, "SETUID") || !hasCapability(c, "SETGID") {
				t.Error("should add SETUID and SETGID")
			}
		}
	}
}

// TestBuildkitHostUsersToggles: hostUsers: false at pod-spec level only when
// userNamespace is true; never inside a container securityContext.
func TestBuildkitHostUsersToggles(t *testing.T) {
	for _, userNS := range []bool{true, false} {
		values := buildkitValues("rootless", userNS)
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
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
				pod := dep.Spec.Template.Spec
				if userNS {
					if pod.HostUsers == nil || *pod.HostUsers {
						t.Errorf("userNamespace=true: hostUsers should be false, got %v", pod.HostUsers)
					}
				} else {
					if pod.HostUsers != nil {
						t.Error("userNamespace=false: hostUsers should be nil")
					}
				}
			}

			// Also verify hostUsers does not appear inside a container
			// securityContext block in the raw YAML (it would be silently
			// dropped there, since it's a pod-spec field).
			if userNS {
				inContainerSC := false
				for _, line := range strings.Split(manifest, "\n") {
					trimmed := strings.TrimSpace(line)
					if strings.HasPrefix(trimmed, "securityContext:") {
						// Check if this is at the container level (indented
						// under "containers:") by looking at the indentation.
						indent := len(line) - len(strings.TrimLeft(line, " "))
						if indent >= 10 {
							// Container-level securityContext
							inContainerSC = true
							continue
						}
					}
					if inContainerSC && trimmed == "" {
						inContainerSC = false
					}
					if inContainerSC && strings.Contains(trimmed, "hostUsers") {
						t.Error("hostUsers found inside container securityContext")
					}
					if inContainerSC && !strings.HasPrefix(trimmed, "-") && !strings.Contains(trimmed, ":") && trimmed != "" {
						inContainerSC = false
					}
				}
			}
		}
	}
}

// TestBuildkitKataPrivileged: kata and privileged modes have privileged: true.
func TestBuildkitKataPrivileged(t *testing.T) {
	for _, isolation := range []string{"kata", "privileged"} {
		values := buildkitValues(isolation, true)
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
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
				c := dep.Spec.Template.Spec.Containers[0]
				if c.SecurityContext == nil || c.SecurityContext.Privileged == nil || !*c.SecurityContext.Privileged {
					t.Errorf("isolation=%s: should have privileged: true", isolation)
				}
			}
		}
	}
}

// TestBuildkitKataRuntimeClass: kata mode sets runtimeClassName.
func TestBuildkitKataRuntimeClass(t *testing.T) {
	values := buildkitValues("kata", true)
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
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
			if dep.Spec.Template.Spec.RuntimeClassName == nil || *dep.Spec.Template.Spec.RuntimeClassName != "kata-qemu" {
				t.Errorf("runtimeClassName = %v, want kata-qemu", dep.Spec.Template.Spec.RuntimeClassName)
			}
		}
	}
}

// TestBuildkitNoPEM: no PEM key material in any rendered object or in the
// values passed to the chart.
func TestBuildkitNoPEM(t *testing.T) {
	values := buildkitValues("rootless", true)
	rendered := renderInstanceChart(t, values)

	pemRe := regexp.MustCompile(`BEGIN\s+(RSA |EC |DSA )?PRIVATE KEY|BEGIN CERTIFICATE`)
	for name, manifest := range rendered {
		if strings.TrimSpace(manifest) == "" {
			continue
		}
		if pemRe.MatchString(manifest) {
			t.Errorf("%s contains PEM key material", name)
		}
	}
}

// TestBuildkitNetworkPolicyPeers: NetworkPolicy allows ingress only from
// agent pods in the release namespace.
func TestBuildkitNetworkPolicyPeers(t *testing.T) {
	values := buildkitValues("rootless", true)
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-networkpolicy.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var np networkingv1.NetworkPolicy
		if err := yaml.Unmarshal([]byte(manifest), &np); err != nil {
			t.Fatal(err)
		}
		if np.Namespace != "test-build" {
			t.Errorf("NetworkPolicy namespace = %q, want test-build", np.Namespace)
		}
		if len(np.Spec.Ingress) != 1 {
			t.Fatalf("expected 1 ingress rule, got %d", len(np.Spec.Ingress))
		}
		rule := np.Spec.Ingress[0]
		if len(rule.From) != 1 {
			t.Fatalf("expected 1 from peer, got %d", len(rule.From))
		}
		peer := rule.From[0]
		if peer.NamespaceSelector == nil {
			t.Error("missing namespaceSelector")
		} else {
			ns := peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]
			if ns != "default" {
				t.Errorf("namespaceSelector = %q, want default (release namespace)", ns)
			}
		}
		if peer.PodSelector == nil {
			t.Error("missing podSelector")
		} else {
			client := peer.PodSelector.MatchLabels["agenthive.io/buildkit-client"]
			if client != "true" {
				t.Errorf("podSelector buildkit-client = %q, want true", client)
			}
		}
		if len(rule.Ports) != 1 || rule.Ports[0].Port == nil {
			t.Error("expected port 1234")
		}
	}
}

// TestBuildkitBuildctlWrapperOnPath: the buildctl wrapper ConfigMap exists
// and /opt/agenthive/bin is on PATH.
func TestBuildkitBuildctlWrapperOnPath(t *testing.T) {
	values := buildkitValues("rootless", true)
	values["toolbox"] = map[string]interface{}{"enabled": true}
	rendered := renderInstanceChart(t, values)

	// Check ConfigMap exists
	wrapperFound := false
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildctl-wrapper-configmap.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		wrapperFound = true
		if !strings.Contains(manifest, "#!/bin/sh") {
			t.Error("buildctl wrapper should be a shell script")
		}
		if !strings.Contains(manifest, "BUILDKIT_TLS_DIR") {
			t.Error("buildctl wrapper should reference BUILDKIT_TLS_DIR")
		}
		if !strings.Contains(manifest, "--tlsdir") {
			t.Error("buildctl wrapper should pass --tlsdir")
		}
	}
	if !wrapperFound {
		t.Error("buildctl-wrapper-configmap.yaml not rendered")
	}

	// Check PATH includes /opt/agenthive/bin
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		if !strings.Contains(manifest, "/opt/agenthive/bin") {
			t.Error("PATH should include /opt/agenthive/bin")
		}
	}
}

// TestBuildkitBuildkitdNamespace: buildkitd Deployment/Service/PVC render
// in the build namespace, not the release namespace.
func TestBuildkitBuildkitdNamespace(t *testing.T) {
	values := buildkitValues("rootless", true)
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		docs := strings.Split(manifest, "---")
		for _, doc := range docs {
			doc = strings.TrimSpace(doc)
			if doc == "" {
				continue
			}
			if strings.Contains(doc, "kind: Deployment") || strings.Contains(doc, "kind: PersistentVolumeClaim") {
				if !strings.Contains(doc, "namespace: test-build") {
					t.Errorf("%s: %s should have namespace test-build", name, strings.TrimSpace(doc[:min(50, len(doc))]))
				}
			}
		}
	}

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-service.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		if !strings.Contains(manifest, "namespace: test-build") {
			t.Error("buildkitd Service should have namespace test-build")
		}
	}
}

// TestBuildkitBuildkitdTLSArgs: buildkitd has --tlscacert/--tlscert/--tlskey args.
func TestBuildkitBuildkitdTLSArgs(t *testing.T) {
	values := buildkitValues("rootless", true)
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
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
			c := dep.Spec.Template.Spec.Containers[0]
			hasTLS := false
			for _, arg := range c.Args {
				if strings.HasPrefix(arg, "--tls") {
					hasTLS = true
				}
			}
			if !hasTLS {
				t.Error("buildkitd should have TLS args")
			}
		}
	}
}

// TestBuildkitAgentClientCertMount: agent container has client cert volume
// mount and BUILDKIT_TLS_DIR env.
func TestBuildkitAgentClientCertMount(t *testing.T) {
	values := buildkitValues("rootless", true)
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}
		// Check for BUILDKIT_TLS_DIR env
		foundTLS := false
		for _, c := range sts.Spec.Template.Spec.Containers {
			for _, e := range c.Env {
				if e.Name == "BUILDKIT_TLS_DIR" {
					foundTLS = true
					if e.Value != "/etc/buildkit-tls" {
						t.Errorf("BUILDKIT_TLS_DIR = %q, want /etc/buildkit-tls", e.Value)
					}
				}
			}
			// Check for buildkit-client-tls mount
			for _, vm := range c.VolumeMounts {
				if vm.Name == "buildkit-client-tls" {
					if vm.MountPath != "/etc/buildkit-tls" {
						t.Errorf("buildkit-client-tls mountPath = %q, want /etc/buildkit-tls", vm.MountPath)
					}
				}
				if vm.Name == "buildctl-wrapper" {
					if vm.MountPath != "/opt/agenthive/bin/buildctl" {
						t.Errorf("buildctl-wrapper mountPath = %q, want /opt/agenthive/bin/buildctl", vm.MountPath)
					}
				}
			}
		}
		if !foundTLS {
			t.Error("agent container missing BUILDKIT_TLS_DIR env")
		}
	}
}

// TestBuildkitCrossNamespaceBUILDKIT_HOST: BUILDKIT_HOST points to the
// cross-namespace Service DNS.
func TestBuildkitCrossNamespaceBUILDKIT_HOST(t *testing.T) {
	values := buildkitValues("rootless", true)
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		if !strings.Contains(manifest, "test-buildkitd.test-build.svc:1234") {
			t.Error("BUILDKIT_HOST should use cross-namespace Service DNS")
		}
	}
}

// TestBuildkitClientLabelOnAgentPods: the buildkit-client label is present
// on both StatefulSet and task Job pod templates when buildkit is enabled.
func TestBuildkitClientLabelOnAgentPods(t *testing.T) {
	values := buildkitValues("rootless", true)
	rendered := renderInstanceChart(t, values)

	// Check StatefulSet
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}
		label := sts.Spec.Template.Labels["agenthive.io/buildkit-client"]
		if label != "true" {
			t.Errorf("StatefulSet pod label agenthive.io/buildkit-client = %q, want true", label)
		}
	}

	// Check task Job
	values["mode"] = "task"
	values["task"] = map[string]interface{}{"instructions": "test"}
	rendered = renderInstanceChart(t, values)
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "task-job.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
			t.Fatal(err)
		}
		label := job.Spec.Template.Labels["agenthive.io/buildkit-client"]
		if label != "true" {
			t.Errorf("task Job pod label agenthive.io/buildkit-client = %q, want true", label)
		}
	}
}

// TestBuildkitEmptyNamespaceFails: rendering with buildkit enabled and an
// empty buildkit.namespace must fail loudly.
func TestBuildkitEmptyNamespaceFails(t *testing.T) {
	v := baseValues()
	v["buildkit"] = map[string]interface{}{
		"enabled":   true,
		"namespace": "",
	}
	_, err := renderInstanceChartErr(v)
	if err == nil {
		t.Error("rendering with empty buildkit.namespace should fail")
	}
}

func renderInstanceChartErr(values map[string]interface{}) (map[string]string, error) {
	dir, err := os.MkdirTemp("", "helmtest")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		return nil, err
	}
	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		return nil, err
	}
	rv, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		return nil, err
	}
	return engine.Render(chart, rv)
}

// TestBuildkitCodexNoAnthropicEnv: the codex agent container has no
// ANTHROPIC_* and no CODEX_CONFIG_FILE env vars.
func TestBuildkitCodexNoAnthropicEnv(t *testing.T) {
	values := buildkitValues("rootless", true)
	values["agentType"] = "codex"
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
			if c.Name != "agent" {
				continue
			}
			for _, e := range c.Env {
				if strings.HasPrefix(e.Name, "ANTHROPIC_") {
					t.Errorf("codex container should not have ANTHROPIC_* env: %s", e.Name)
				}
				if e.Name == "CODEX_CONFIG_FILE" {
					t.Error("codex container should not have CODEX_CONFIG_FILE env")
				}
			}
		}
	}

	// Also check task-job
	values["mode"] = "task"
	values["task"] = map[string]interface{}{"instructions": "test"}
	rendered = renderInstanceChart(t, values)
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "task-job.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
			t.Fatal(err)
		}
		for _, c := range job.Spec.Template.Spec.Containers {
			if c.Name != "task" {
				continue
			}
			for _, e := range c.Env {
				if strings.HasPrefix(e.Name, "ANTHROPIC_") {
					t.Errorf("codex task container should not have ANTHROPIC_* env: %s", e.Name)
				}
				if e.Name == "CODEX_CONFIG_FILE" {
					t.Error("codex task container should not have CODEX_CONFIG_FILE env")
				}
			}
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// TestBuildkitUnixSocketProbes: probes use the unix socket, not TCP.
func TestBuildkitUnixSocketProbes(t *testing.T) {
	for _, isolation := range []string{"rootless", "kata", "privileged"} {
		values := buildkitValues(isolation, true)
		values["dockerConfigSecretName"] = "test-docker-config"
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
			docs := strings.Split(manifest, "---")
			for _, doc := range docs {
				doc = strings.TrimSpace(doc)
				if doc == "" || !strings.Contains(doc, "kind: Deployment") {
					continue
				}
				// Probes must use unix socket, not tcp://localhost.
				if strings.Contains(doc, "tcp://localhost") {
					t.Errorf("isolation=%s: probe references tcp://localhost", isolation)
				}
				if !strings.Contains(doc, "unix:///run/buildkit-probe/buildkitd.sock") {
					t.Errorf("isolation=%s: probe does not use unix socket", isolation)
				}
				var dep appsv1.Deployment
				if err := yaml.Unmarshal([]byte(doc), &dep); err != nil {
					t.Fatal(err)
				}
				c := dep.Spec.Template.Spec.Containers[0]
				// Check readiness probe
				if c.ReadinessProbe == nil || len(c.ReadinessProbe.Exec.Command) == 0 {
					t.Fatalf("isolation=%s: no readiness probe", isolation)
				}
				cmd := strings.Join(c.ReadinessProbe.Exec.Command, " ")
				if !strings.Contains(cmd, "unix:///run/buildkit-probe/buildkitd.sock") {
					t.Errorf("isolation=%s: readiness probe does not use unix socket: %s", isolation, cmd)
				}
				// Check liveness probe
				if c.LivenessProbe == nil || len(c.LivenessProbe.Exec.Command) == 0 {
					t.Fatalf("isolation=%s: no liveness probe", isolation)
				}
				cmd = strings.Join(c.LivenessProbe.Exec.Command, " ")
				if !strings.Contains(cmd, "unix:///run/buildkit-probe/buildkitd.sock") {
					t.Errorf("isolation=%s: liveness probe does not use unix socket: %s", isolation, cmd)
				}
				// Check args include unix socket listener
				args := strings.Join(c.Args, " ")
				if !strings.Contains(args, "--addr=unix:///run/buildkit-probe/buildkitd.sock") {
					t.Errorf("isolation=%s: buildkitd args missing unix socket listener", isolation)
				}
			}
		}
	}
}

// TestBuildkitRootFlag: --root=/var/lib/buildkit is in every mode's args.
func TestBuildkitRootFlag(t *testing.T) {
	for _, isolation := range []string{"rootless", "kata", "privileged"} {
		values := buildkitValues(isolation, true)
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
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
				c := dep.Spec.Template.Spec.Containers[0]
				found := false
				for _, arg := range c.Args {
					if arg == "--root=/var/lib/buildkit" {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("isolation=%s: missing --root=/var/lib/buildkit in args", isolation)
				}
			}
		}
	}
}

// TestBuildkitRootlessFsGroup: fsGroup: 1000 is set in rootless mode only.
func TestBuildkitRootlessFsGroup(t *testing.T) {
	for _, isolation := range []string{"rootless", "kata", "privileged"} {
		values := buildkitValues(isolation, true)
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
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
				podSC := dep.Spec.Template.Spec.SecurityContext
				if isolation == "rootless" {
					if podSC == nil || podSC.FSGroup == nil || *podSC.FSGroup != 1000 {
						t.Errorf("rootless: pod-level fsGroup should be 1000, got %v", podSC)
					}
				} else {
					if podSC != nil && podSC.FSGroup != nil {
						t.Errorf("isolation=%s: pod-level fsGroup should not be set", isolation)
					}
				}
			}
		}
	}
}

// TestBuildkitDockerConfigMount: with dockerConfigSecretName set,
// buildkitd has DOCKER_CONFIG=/etc/buildkit-docker, the matching mount,
// and no /root/.docker.
func TestBuildkitDockerConfigMount(t *testing.T) {
	for _, isolation := range []string{"rootless", "kata", "privileged"} {
		values := buildkitValues(isolation, true)
		values["dockerConfigSecretName"] = "test-docker-config"
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
			// No /root/.docker in the manifest
			if strings.Contains(manifest, "/root/.docker") {
				t.Errorf("isolation=%s: manifest contains /root/.docker", isolation)
			}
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
				c := dep.Spec.Template.Spec.Containers[0]
				// Check DOCKER_CONFIG env
				dcFound := false
				for _, e := range c.Env {
					if e.Name == "DOCKER_CONFIG" {
						dcFound = true
						if e.Value != "/etc/buildkit-docker" {
							t.Errorf("isolation=%s: DOCKER_CONFIG = %q, want /etc/buildkit-docker", isolation, e.Value)
						}
					}
				}
				if !dcFound {
					t.Errorf("isolation=%s: missing DOCKER_CONFIG env", isolation)
				}
				// Check mount at /etc/buildkit-docker
				mountFound := false
				for _, vm := range c.VolumeMounts {
					if vm.Name == "docker-config" {
						mountFound = true
						if vm.MountPath != "/etc/buildkit-docker" {
							t.Errorf("isolation=%s: docker-config mountPath = %q, want /etc/buildkit-docker", isolation, vm.MountPath)
						}
					}
				}
				if !mountFound {
					t.Errorf("isolation=%s: missing docker-config volume mount", isolation)
				}
			}
		}
	}
}

func TestRootlessBuildkitTag(t *testing.T) {
	tests := []struct {
		input, want string
	}{
		{"", "rootless"},
		{"latest", "rootless"},
		{"v0.35.1", "v0.35.1-rootless"},
		{"v0.35.1-rootless", "v0.35.1-rootless"},
		{"rootless", "rootless"},
		{"mytag", "mytag-rootless"},
	}
	for _, tt := range tests {
		got := rootlessBuildkitTag(tt.input)
		if got != tt.want {
			t.Errorf("rootlessBuildkitTag(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestResolveBuildkitImage(t *testing.T) {
	tests := []struct {
		repo, tag, isolation string
		wantRepo, wantTag    string
	}{
		{"", "", "rootless", "moby/buildkit", "rootless"},
		{"", "latest", "rootless", "moby/buildkit", "rootless"},
		{"", "v0.35.1", "rootless", "moby/buildkit", "v0.35.1-rootless"},
		{"", "v0.35.1", "privileged", "moby/buildkit", "v0.35.1"},
		{"", "v0.35.1", "kata", "moby/buildkit", "v0.35.1"},
		{"myrepo", "latest", "rootless", "myrepo", "rootless"},
		{"myrepo", "v0.10.0", "privileged", "myrepo", "v0.10.0"},
	}
	for _, tt := range tests {
		gotRepo, gotTag := resolveBuildkitImage(tt.repo, tt.tag, tt.isolation)
		if gotRepo != tt.wantRepo || gotTag != tt.wantTag {
			t.Errorf("resolveBuildkitImage(%q, %q, %q) = %q:%q, want %q:%q",
				tt.repo, tt.tag, tt.isolation, gotRepo, gotTag, tt.wantRepo, tt.wantTag)
		}
	}
}

// TestBuildkitSubuidSubgid: rootless + userNamespace mounts /etc/subuid
// and /etc/subgid from a ConfigMap; other modes do not.
func TestBuildkitSubuidSubgid(t *testing.T) {
	// Rootless + userNamespace: should have subuid/subgid mounts.
	values := buildkitValues("rootless", true)
	rendered := renderInstanceChart(t, values)

	foundConfigMap := false
	foundSubuidMount := false
	foundSubgidMount := false
	foundSubuidVolume := false
	foundSubgidVolume := false

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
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
			c := dep.Spec.Template.Spec.Containers[0]
			for _, vm := range c.VolumeMounts {
				if vm.Name == "subuid" && vm.MountPath == "/etc/subuid" && vm.SubPath == "subuid" {
					foundSubuidMount = true
				}
				if vm.Name == "subgid" && vm.MountPath == "/etc/subgid" && vm.SubPath == "subgid" {
					foundSubgidMount = true
				}
			}
			for _, v := range dep.Spec.Template.Spec.Volumes {
				if v.Name == "subuid" {
					foundSubuidVolume = true
				}
				if v.Name == "subgid" {
					foundSubgidVolume = true
				}
			}
		}
	}
	// Check ConfigMap exists.
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-subuid-configmap.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		foundConfigMap = true
		if !strings.Contains(manifest, "user:1:999") {
			t.Error("subuid ConfigMap missing user:1:999")
		}
		if !strings.Contains(manifest, "user:1001:64535") {
			t.Error("subuid ConfigMap missing user:1001:64535")
		}
	}

	if !foundConfigMap {
		t.Error("missing buildkitd-subuid-configmap.yaml")
	}
	if !foundSubuidMount {
		t.Error("missing subuid volume mount")
	}
	if !foundSubgidMount {
		t.Error("missing subgid volume mount")
	}
	if !foundSubuidVolume {
		t.Error("missing subuid volume")
	}
	if !foundSubgidVolume {
		t.Error("missing subgid volume")
	}

	// Rootless + NO userNamespace: should NOT have subuid/subgid.
	values = buildkitValues("rootless", false)
	rendered = renderInstanceChart(t, values)
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		if strings.Contains(manifest, "subuid") || strings.Contains(manifest, "subgid") {
			t.Error("rootless without userNamespace should not have subuid/subgid mounts")
		}
	}

	// Privileged: should NOT have subuid/subgid.
	values = buildkitValues("privileged", true)
	rendered = renderInstanceChart(t, values)
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "buildkitd-deployment.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		if strings.Contains(manifest, "subuid") || strings.Contains(manifest, "subgid") {
			t.Error("privileged should not have subuid/subgid mounts")
		}
	}
}

// TestRegistryHostFullyQualified: REGISTRY_HOST is the registry Service's
// full DNS name, because buildkitd -- which does the push -- runs in
// hive-<id>-build and can't resolve the short name (#301). Checked for the
// persistent StatefulSet and the task Job, for every agent type.
func TestRegistryHostFullyQualified(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		for _, agentType := range []string{"opencode", "claude", "codex"} {
			values := buildkitValues("rootless", true)
			values["agentType"] = agentType
			values["registry"] = map[string]interface{}{
				"enabled":     true,
				"persistence": map[string]interface{}{"size": "1Gi"},
				"image":       map[string]interface{}{"repository": "registry", "tag": "2"},
				"resources":   map[string]interface{}{},
			}
			file := "statefulset.yaml"
			if mode == "task" {
				values["mode"] = "task"
				values["task"] = map[string]interface{}{"instructions": "test"}
				file = "task-job.yaml"
			}
			rendered := renderInstanceChart(t, values)
			found := false
			for name, manifest := range rendered {
				if !strings.HasSuffix(name, file) || strings.TrimSpace(manifest) == "" {
					continue
				}
				found = true
				if !strings.Contains(manifest, `value: "test-registry.default.svc:5000"`) {
					t.Errorf("%s/%s: REGISTRY_HOST is not the registry's full Service name", mode, agentType)
				}
				if strings.Contains(manifest, `"test-registry:5000"`) {
					t.Errorf("%s/%s: REGISTRY_HOST still uses the short name", mode, agentType)
				}
			}
			if !found {
				t.Errorf("%s/%s: %s not rendered", mode, agentType, file)
			}
		}
	}
}
