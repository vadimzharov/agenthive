package instances

import (
	"fmt"
	"os"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/pod-security-admission/api"
	"k8s.io/pod-security-admission/policy"
	"sigs.k8s.io/yaml"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"

	"github.com/vadimzharov/agenthive/charts"
)

// TestInstancePodsMeetNamespacePSA renders the chart for every agentType x
// mode x browser x toolsDeliveryMode combination, extracts every pod-bearing
// object, and evaluates each PodSpec against the appropriate PSA level
// (restricted when browser is off, baseline when it's on -- matching
// podSecurityFor in namespace.go:25-30). Buildkitd objects rendered into
// the build namespace are skipped (namespace.go:559-561 always enforces
// "privileged" there). The clone Job's passwd-overlay subPath mounts are
// also verified structurally. The test asserts that the expected objects
// (clone Job, StatefulSet/task Job, registry Deployment, exactly one
// skipped buildkitd Deployment) were actually seen, so a values change
// that stops rendering any of them would cause the test to fail.
func TestRestoreHelperMeetsRestrictedPSA(t *testing.T) {
	evaluator, err := policy.NewEvaluator(policy.DefaultChecks(), nil)
	if err != nil {
		t.Fatal(err)
	}

	pod := restoreHelperPod(StoredSpec{ToolsImageRepository: "example/tools", ToolsImageTag: "test"}, "test", "test-config")
	results := evaluator.EvaluatePod(api.LevelVersion{Level: api.LevelRestricted, Version: api.LatestVersion()}, &pod.ObjectMeta, &pod.Spec)
	for _, result := range results {
		if !result.Allowed {
			t.Errorf("restore helper violates restricted PSA: %s %s", result.ForbiddenReason, result.ForbiddenDetail)
		}
	}

	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		t.Error("restore helper must disable service account token automount")
	}
	if pod.Spec.SecurityContext == nil {
		t.Fatal("restore helper is missing pod security context")
	}
	security := pod.Spec.SecurityContext
	if security.RunAsUser == nil || *security.RunAsUser != 1000 || security.RunAsGroup == nil || *security.RunAsGroup != 1000 {
		t.Errorf("restore helper must run as uid/gid 1000: %#v", security)
	}
	if security.RunAsNonRoot == nil || !*security.RunAsNonRoot {
		t.Error("restore helper must require non-root")
	}
	if security.FSGroup == nil || *security.FSGroup != 1000 {
		t.Error("restore helper must set fsGroup 1000")
	}
	if security.SeccompProfile == nil || security.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Error("restore helper must use RuntimeDefault seccomp")
	}
	if len(pod.Spec.Containers) != 1 {
		t.Fatalf("got %d restore containers, want 1", len(pod.Spec.Containers))
	}
	containerSecurity := pod.Spec.Containers[0].SecurityContext
	if containerSecurity == nil || containerSecurity.AllowPrivilegeEscalation == nil || *containerSecurity.AllowPrivilegeEscalation {
		t.Error("restore container must disable privilege escalation")
	}
	if containerSecurity == nil || containerSecurity.Capabilities == nil || len(containerSecurity.Capabilities.Drop) != 1 || containerSecurity.Capabilities.Drop[0] != "ALL" {
		t.Error("restore container must drop all capabilities")
	}
}

func TestInstancePodsMeetNamespacePSA(t *testing.T) {
	t.Helper()
	evaluator, err := policy.NewEvaluator(policy.DefaultChecks(), nil)
	if err != nil {
		t.Fatal(err)
	}

	testCases := []struct {
		agentType         string
		mode              string
		browser           bool
		toolsDeliveryMode string
	}{
		{"opencode", "persistent", false, "copy"},
		{"opencode", "persistent", true, "copy"},
		{"claude", "persistent", false, "copy"},
		{"claude", "persistent", true, "copy"},
		{"codex", "persistent", false, "copy"},
		{"codex", "persistent", true, "copy"},
		{"opencode", "task", false, "copy"},
		{"opencode", "task", true, "copy"},
		{"claude", "task", false, "copy"},
		{"claude", "task", true, "copy"},
		{"codex", "task", false, "copy"},
		{"codex", "task", true, "copy"},
		{"opencode", "persistent", false, "image-volume"},
		{"opencode", "persistent", true, "image-volume"},
		{"opencode", "task", false, "image-volume"},
		{"opencode", "task", true, "image-volume"},
	}

	for _, tc := range testCases {
		t.Run(fmt.Sprintf("%s-%s-browser=%t-tools=%s", tc.agentType, tc.mode, tc.browser, tc.toolsDeliveryMode), func(t *testing.T) {
			values := map[string]interface{}{
				"agentType":    tc.agentType,
				"mode":         tc.mode,
				"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
				"toolsImage":   map[string]interface{}{"repository": "example/tools", "tag": "test"},
				"toolbox":      map[string]interface{}{"enabled": true},
				"buildkit": map[string]interface{}{
					"enabled":   true,
					"namespace": "test-build",
				},
				"cloneRepo": map[string]interface{}{
					"enabled": true,
					"repos":   []interface{}{map[string]interface{}{"url": "git@github.com:test/repo"}},
				},
				"sshSecretName": "test-ssh",
				"codeServer": map[string]interface{}{
					"enabled":   true,
					"image":     map[string]interface{}{"repository": "codercom/code-server", "tag": "4.140.0"},
					"resources": map[string]interface{}{},
				},
				"k8sSandbox": map[string]interface{}{"enabled": true, "namespace": "test-sandbox"},
				"registry": map[string]interface{}{
					"enabled":     true,
					"persistence": map[string]interface{}{"size": "1Gi"},
					"image":       map[string]interface{}{"repository": "registry", "tag": "2"},
					"resources":   map[string]interface{}{},
				},
				"toolsDeliveryMode": tc.toolsDeliveryMode,
			}

			if tc.browser {
				values["browser"] = map[string]interface{}{
					"enabled":   true,
					"image":     map[string]interface{}{"repository": "jlesage/chromium", "tag": "v26.10.1"},
					"resources": map[string]interface{}{},
					"shmSize":   "512Mi",
				}
			}

			if tc.mode == "task" {
				values["task"] = map[string]interface{}{"instructions": "test"}
			}

			rendered := renderChartForPSA(t, values)
			psaLevel := api.LevelRestricted
			if tc.browser {
				psaLevel = api.LevelBaseline
			}
			levelVersion := api.LevelVersion{Level: psaLevel, Version: api.LatestVersion()}

			// Track that expected objects were actually seen.
			sawCloneJob := false
			sawStatefulSet := false
			sawTaskJob := false
			sawRegistryDeployment := false
			skippedBuildkitdCount := 0
			skippedBuildkitdDeploymentCount := 0
			buildkitNamespace := "test-build"

			for _, manifest := range rendered {
				docs := releaseutil.SplitManifests(manifest)
				for _, doc := range docs {
					doc = strings.TrimSpace(doc)
					if doc == "" {
						continue
					}

					// Unmarshal into a partial struct to get Kind + Namespace
					// before deciding whether to skip or process.
					var partial struct {
						Kind              string `json:"kind"`
						metav1.ObjectMeta `json:"metadata"`
					}
					if err := yaml.Unmarshal([]byte(doc), &partial); err != nil {
						t.Fatalf("unmarshal partial (Kind+metadata): %v", err)
					}

					// Skip buildkitd objects by their typed namespace, for any kind.
					if partial.ObjectMeta.Namespace == buildkitNamespace {
						skippedBuildkitdCount++
						if partial.Kind == "Deployment" {
							skippedBuildkitdDeploymentCount++
						}
						continue
					}

					var podSpec *corev1.PodSpec
					var objMeta *metav1.ObjectMeta
					var objName string

					switch partial.Kind {
					case "StatefulSet":
						var sts appsv1.StatefulSet
						if err := yaml.Unmarshal([]byte(doc), &sts); err != nil {
							t.Fatalf("unmarshal StatefulSet: %v", err)
						}
						podSpec = &sts.Spec.Template.Spec
						objMeta = &sts.Spec.Template.ObjectMeta
						objName = sts.Name
						sawStatefulSet = true
					case "Deployment":
						var dep appsv1.Deployment
						if err := yaml.Unmarshal([]byte(doc), &dep); err != nil {
							t.Fatalf("unmarshal Deployment: %v", err)
						}
						podSpec = &dep.Spec.Template.Spec
						objMeta = &dep.Spec.Template.ObjectMeta
						objName = dep.Name
						if strings.HasSuffix(objName, "-registry") {
							sawRegistryDeployment = true
						}
					case "Job":
						var job batchv1.Job
						if err := yaml.Unmarshal([]byte(doc), &job); err != nil {
							t.Fatalf("unmarshal Job: %v", err)
						}
						podSpec = &job.Spec.Template.Spec
						objMeta = &job.Spec.Template.ObjectMeta
						objName = job.Name

						if strings.Contains(objName, "clone-repo") {
							sawCloneJob = true

							// Structural check: clone Job must have passwd-overlay subPath mounts.
							cloneContainer := findContainer(*podSpec, "clone")
							if cloneContainer == nil {
								t.Errorf("clone Job %s: clone container not found", objName)
							} else {
								passwdMounted := false
								groupMounted := false
								for _, vm := range cloneContainer.VolumeMounts {
									if vm.Name == "passwd-overlay" && vm.MountPath == "/etc/passwd" && vm.SubPath == "passwd" {
										passwdMounted = true
									}
									if vm.Name == "passwd-overlay" && vm.MountPath == "/etc/group" && vm.SubPath == "group" {
										groupMounted = true
									}
								}
								if !passwdMounted {
									t.Errorf("clone Job %s: clone container missing passwd-overlay subPath mount at /etc/passwd", objName)
								}
								if !groupMounted {
									t.Errorf("clone Job %s: clone container missing passwd-overlay subPath mount at /etc/group", objName)
								}
							}
						} else {
							// This is the task Job.
							sawTaskJob = true
						}
					default:
						continue
					}

					if podSpec == nil {
						continue
					}

					results := evaluator.EvaluatePod(levelVersion, objMeta, podSpec)
					for _, r := range results {
						if !r.Allowed {
							t.Errorf("%s (%s/%s): %s %s", objName, tc.agentType, tc.mode, r.ForbiddenReason, r.ForbiddenDetail)
						}
					}
				}
			}

			// Assert that expected objects were actually seen.
			if !sawCloneJob {
				t.Error("clone Job was not rendered -- the test did not exercise clone Job PSA compliance")
			}
			if tc.mode == "persistent" && !sawStatefulSet {
				t.Error("StatefulSet was not rendered -- the test did not exercise StatefulSet PSA compliance")
			}
			if tc.mode == "task" && !sawTaskJob {
				t.Error("task Job was not rendered -- the test did not exercise task Job PSA compliance")
			}
			if !sawRegistryDeployment {
				t.Error("registry Deployment was not rendered -- the test did not exercise registry Deployment PSA compliance")
			}
			if skippedBuildkitdCount == 0 {
				t.Error("no buildkitd objects were skipped -- the skip path was not exercised")
			}
			if skippedBuildkitdDeploymentCount != 1 {
				t.Errorf("expected exactly 1 skipped buildkitd Deployment, got %d (total skipped objects: %d)", skippedBuildkitdDeploymentCount, skippedBuildkitdCount)
			}
		})
	}
}

func renderChartForPSA(t *testing.T, values map[string]interface{}) map[string]string {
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

func findContainer(spec corev1.PodSpec, name string) *corev1.Container {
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
