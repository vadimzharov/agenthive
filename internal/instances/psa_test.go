package instances

import (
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

func psaTest(t *testing.T) {
	t.Helper()
	evaluator, err := policy.NewEvaluator(policy.DefaultChecks(), nil)
	if err != nil {
		t.Fatal(err)
	}

	testCases := []struct {
		agentType string
		mode      string
		browser   bool
	}{
		{"opencode", "persistent", false},
		{"opencode", "persistent", true},
		{"claude", "persistent", false},
		{"claude", "persistent", true},
		{"codex", "persistent", false},
		{"codex", "persistent", true},
		{"opencode", "task", false},
		{"opencode", "task", true},
		{"claude", "task", false},
		{"claude", "task", true},
		{"codex", "task", false},
		{"codex", "task", true},
	}

	for _, tc := range testCases {
		t.Run(tc.agentType+"-"+tc.mode+"-browser="+strings.ToLower(strings.Map(func(r rune) rune {
			if r == 'f' || r == 't' {
				return r
			}
			return -1
		}, strconvBool(tc.browser))), func(t *testing.T) {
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
				"toolsDeliveryMode": "init-container",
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

			for _, manifest := range rendered {
				docs := releaseutil.SplitManifests(manifest)
				for _, doc := range docs {
					doc = strings.TrimSpace(doc)
					if doc == "" {
						continue
					}

					var meta metav1.TypeMeta
					if err := yaml.Unmarshal([]byte(doc), &meta); err != nil {
						continue
					}

					// Skip buildkitd — rendered into build namespace which
					// enforces "privileged" (namespace.go:559-561).
					if meta.Kind == "Deployment" || meta.Kind == "NetworkPolicy" {
						// Check if this is the buildkitd deployment.
						var obj struct {
							Metadata struct {
								Name      string `yaml:"name"`
								Namespace string `yaml:"namespace"`
							} `yaml:"metadata"`
						}
						if err := yaml.Unmarshal([]byte(doc), &obj); err == nil {
							if obj.Metadata.Namespace == "test-build" {
								continue
							}
						}
					}

					var podSpec *corev1.PodSpec
					var objMeta *metav1.ObjectMeta
					var objName string

					switch meta.Kind {
					case "StatefulSet":
						var sts appsv1.StatefulSet
						if err := yaml.Unmarshal([]byte(doc), &sts); err != nil {
							t.Fatalf("unmarshal StatefulSet: %v", err)
						}
						podSpec = &sts.Spec.Template.Spec
						objMeta = &sts.Spec.Template.ObjectMeta
						objName = sts.Name
					case "Deployment":
						var dep appsv1.Deployment
						if err := yaml.Unmarshal([]byte(doc), &dep); err != nil {
							t.Fatalf("unmarshal Deployment: %v", err)
						}
						podSpec = &dep.Spec.Template.Spec
						objMeta = &dep.Spec.Template.ObjectMeta
						objName = dep.Name
					case "Job":
						var job batchv1.Job
						if err := yaml.Unmarshal([]byte(doc), &job); err != nil {
							t.Fatalf("unmarshal Job: %v", err)
						}
						podSpec = &job.Spec.Template.Spec
						objMeta = &job.Spec.Template.ObjectMeta
						objName = job.Name

						// Structural check: clone Job must have passwd-overlay subPath mounts.
						if strings.Contains(objName, "clone-repo") {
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

func strconvBool(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
