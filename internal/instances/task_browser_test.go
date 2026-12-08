package instances

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	"k8s.io/apimachinery/pkg/version"
	discoveryfake "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"

	"github.com/vadimzharov/agenthive/charts"
)

func newTestProvisionerWithVersion(t *testing.T, gitVersion string) *Provisioner {
	t.Helper()
	client := fake.NewSimpleClientset()
	client.Discovery().(*discoveryfake.FakeDiscovery).FakedServerVersion = &version.Info{
		GitVersion: gitVersion,
		Major:      strings.TrimPrefix(strings.Split(gitVersion, ".")[0], "v"),
		Minor:      strings.Split(gitVersion, ".")[1],
	}
	store := NewStore(client, newFakeDynamic(), "agenthive")
	settings := NewAgentSettingsStore(client, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	return &Provisioner{
		k8s:           client,
		store:         store,
		agentSettings: settings,
		cfg:           DefaultConfig(),
	}
}

// browserHost is rejected for task mode (CDP-only, no web UI to expose).
func TestBrowserHostRejectedForTaskMode(t *testing.T) {
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	ctx := context.Background()

	// browserHost set on task mode must be rejected.
	req := CreateRequest{
		AgentType:        "opencode",
		Name:             "test-task-browser",
		Mode:             "task",
		TaskInstructions: "do something",
		Capabilities:     map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "browser": json.RawMessage(`{"web":{"external":true,"host":"demo.example.com"}}`)},
	}
	_, err := p.Create(ctx, req, false)
	if err == nil || !strings.Contains(err.Error(), `browserHost is not supported for mode "task"`) {
		t.Fatalf("got %v, want browserHost rejection", err)
	}

	// browserHost empty on task mode is fine (passes this check).
	req.Capabilities = map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "browser": json.RawMessage(`{"web":{"external":false}}`)}
	_, err = p.Create(ctx, req, false)
	// Should pass the browserHost check; will fail on image resolution, which is fine.
	if err != nil && strings.Contains(err.Error(), "browserHost") {
		t.Fatalf("should not reject browserHost when empty: %v", err)
	}
}

// browserEnabled is allowed for task mode when the cluster supports
// native sidecars (>= 1.29), and rejected on older clusters.
func TestTaskBrowserK8sVersionGate(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name      string
		version   string
		browserOn bool
		wantErr   string
	}{
		{"k8s 1.30, browser on", "v1.30.0", true, ""},
		{"k8s 1.29, browser on", "v1.29.0", true, ""},
		{"k8s 1.28, browser on", "v1.28.0", true, "requires Kubernetes >= 1.29"},
		{"k8s 1.28, browser off", "v1.28.0", false, ""},
		{"k8s 1.31, browser off", "v1.31.0", false, ""},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := newTestProvisionerWithVersion(t, c.version)
			req := CreateRequest{
				AgentType:        "opencode",
				Name:             "test-task-browser",
				Mode:             "task",
				TaskInstructions: "do something",
				Capabilities: func() map[string]json.RawMessage {
					if c.browserOn {
						return map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "browser": json.RawMessage(`{}`)}
					}
					return nil
				}(),
			}
			_, err := p.Create(ctx, req, false)
			if c.wantErr == "" {
				if err != nil && strings.Contains(err.Error(), "requires Kubernetes >= 1.29") {
					t.Fatalf("unexpected version gate error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("got %v, want error containing %q", err, c.wantErr)
			}
		})
	}
}

// CheckCreateAvailable also gates task-mode browser on k8s version,
// so the dialog gets a fast rejection.
func TestCheckCreateAvailableTaskBrowser(t *testing.T) {
	ctx := context.Background()

	// Old cluster should reject.
	p := newTestProvisionerWithVersion(t, "v1.28.0")
	req := CreateRequest{
		AgentType:    "opencode",
		Name:         "test-check",
		Mode:         "task",
		Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "browser": json.RawMessage(`{}`)},
	}
	_, err := p.CheckCreateAvailable(ctx, req)
	if err == nil || !strings.Contains(err.Error(), "requires Kubernetes >= 1.29") {
		t.Fatalf("got %v, want version gate error", err)
	}

	// New cluster should pass.
	p = newTestProvisionerWithVersion(t, "v1.31.0")
	_, err = p.CheckCreateAvailable(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error on new cluster: %v", err)
	}

	// Browser off on old cluster should pass.
	req.Capabilities = nil
	p = newTestProvisionerWithVersion(t, "v1.28.0")
	_, err = p.CheckCreateAvailable(ctx, req)
	if err != nil {
		t.Fatalf("should not reject when browser is off: %v", err)
	}
}

// nativeSidecarsSupported directly returns the expected value based on
// the k8s server version.
func TestNativeSidecarsSupported(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		version   string
		supported bool
	}{
		{"v1.30.0", true},
		{"v1.31.0", true},
		{"v1.29.0", true},
		{"v1.28.0", false},
		{"v1.27.0", false},
	}

	for _, c := range cases {
		t.Run(c.version, func(t *testing.T) {
			p := newTestProvisionerWithVersion(t, c.version)
			supported, err := p.nativeSidecarsSupported(ctx)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if supported != c.supported {
				t.Fatalf("got %v, want %v", supported, c.supported)
			}
		})
	}
}

// Vendor-suffixed versions (k3s, EKS, GKE) must parse correctly with
// ParseGeneric and produce the expected feature-gate result.
func TestVendorSuffixedVersions(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		version   string
		supported bool
	}{
		{"v1.34.9+k3s1", true},
		{"v1.30.4-eks-a737599", true},
		{"v1.29.1-gke.1589000", true},
		{"v1.28.8+k3s2", false},
	}

	for _, c := range cases {
		t.Run(c.version, func(t *testing.T) {
			p := newTestProvisionerWithVersion(t, c.version)
			supported, err := p.nativeSidecarsSupported(ctx)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if supported != c.supported {
				t.Fatalf("got %v, want %v", supported, c.supported)
			}
		})
	}
}

// Version cache must not cache errors: a transient discovery failure
// followed by a successful call must succeed on the second attempt.
func TestVersionCacheDoesNotCacheErrors(t *testing.T) {
	ctx := context.Background()

	client := fake.NewSimpleClientset()
	discovery := client.Discovery().(*discoveryfake.FakeDiscovery)
	callCount := 0
	mu := new(sync.Mutex)

	// Override ServerVersion to return an error on first call, then succeed.
	original := discovery.FakedServerVersion
	discovery.FakedServerVersion = nil

	// We simulate a transient error by temporarily setting a version that
	// ParseGeneric cannot parse, then setting a valid one.
	// First call: invalid version string that ParseGeneric rejects.
	discovery.FakedServerVersion = &version.Info{
		GitVersion: "invalid-version-string",
	}

	store := NewStore(client, newFakeDynamic(), "agenthive")
	settings := NewAgentSettingsStore(client, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	p := &Provisioner{
		k8s:           client,
		store:         store,
		agentSettings: settings,
		cfg:           DefaultConfig(),
	}

	// First call fails (invalid version string).
	_, err := p.nativeSidecarsSupported(ctx)
	if err == nil {
		t.Fatal("expected error on first call")
	}

	// Now set a valid version and retry.
	mu.Lock()
	callCount++
	mu.Unlock()
	discovery.FakedServerVersion = &version.Info{
		GitVersion: "v1.31.0",
		Major:      "1",
		Minor:      "31",
	}
	_ = original

	supported, err := p.nativeSidecarsSupported(ctx)
	if err != nil {
		t.Fatalf("second call should succeed after transient error: %v", err)
	}
	if !supported {
		t.Fatal("expected sidecars to be supported on v1.31.0")
	}
}

// The task-job.yaml must render the browser sidecar under initContainers
// with the correct fields when browser is enabled.
func TestTaskJobBrowserSidecar(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}

	rawValues := map[string]interface{}{
		"agentType": "opencode",
		"mode":      "task",
		"task":      map[string]interface{}{"instructions": "probe"},
		"browser":   map[string]interface{}{"enabled": true},
		"runtimeImage": map[string]interface{}{
			"repository": "example/runtime",
			"tag":        "test",
		},
		"image": map[string]interface{}{
			"repository": "example/agent",
			"tag":        "test",
		},
		"toolbox":  map[string]interface{}{"enabled": false},
		"buildkit": map[string]interface{}{"enabled": true, "namespace": "test-build"},
	}

	values, err := chartutil.ToRenderValues(chart, withAgentValues(rawValues), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatalf("rendering task chart: %v", err)
	}

	var found bool
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "task-job.yaml") {
			continue
		}
		found = true
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
			t.Fatalf("unmarshaling task-job.yaml: %v\n%s", err, manifest)
		}

		// Check browser init container exists with restartPolicy: Always.
		browserFound := false
		for _, ic := range job.Spec.Template.Spec.InitContainers {
			if ic.Name == "browser" {
				browserFound = true
				if ic.RestartPolicy == nil || *ic.RestartPolicy != "Always" {
					t.Errorf("browser init container missing restartPolicy: Always, got: %v", ic.RestartPolicy)
				}
				// Check startup probe on port 9222 (exec probe checking /dev/tcp/127.0.0.1/9222).
				if ic.StartupProbe == nil {
					t.Error("browser init container missing startup probe")
				} else if ic.StartupProbe.Exec == nil {
					t.Error("browser init container startup probe must be exec type")
				} else if !strings.Contains(strings.Join(ic.StartupProbe.Exec.Command, " "), "9222") {
					t.Error("browser init container startup probe must check port 9222")
				}
			}
		}
		if !browserFound {
			t.Error("browser init container not found in task job")
		}

		// Check BROWSER_CDP_URL env var in the task container.
		for _, c := range job.Spec.Template.Spec.Containers {
			if c.Name == "agent" {
				cdpFound := false
				for _, e := range c.Env {
					if e.Name == "BROWSER_CDP_URL" && e.Value == "http://127.0.0.1:9222" {
						cdpFound = true
					}
				}
				if !cdpFound {
					t.Error("BROWSER_CDP_URL env var not found in task container")
				}
			}
		}

		// Check browser-tmp and browser-shm volumes exist.
		volumes := make(map[string]bool)
		for _, v := range job.Spec.Template.Spec.Volumes {
			volumes[v.Name] = true
		}
		if !volumes["browser-tmp"] {
			t.Error("browser-tmp volume not found")
		}
		if !volumes["browser-shm"] {
			t.Error("browser-shm volume not found")
		}
	}

	if !found {
		t.Fatal("task-job.yaml not rendered")
	}
}

// task-job.yaml must not render an empty initContainers key when
// toolsDeliveryMode is image-volume and browser is off.
func TestTaskJobNoEmptyInitContainers(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}

	rawValues := map[string]interface{}{
		"agentType": "opencode",
		"mode":      "task",
		"task":      map[string]interface{}{"instructions": "probe"},
		"browser":   map[string]interface{}{"enabled": false},
		"runtimeImage": map[string]interface{}{
			"repository": "example/runtime",
			"tag":        "test",
		},
		"image": map[string]interface{}{
			"repository": "example/agent",
			"tag":        "test",
		},
		"toolbox":           map[string]interface{}{"enabled": false},
		"toolsDeliveryMode": "image-volume",
		"buildkit":          map[string]interface{}{"enabled": true, "namespace": "test-build"},
	}

	values, err := chartutil.ToRenderValues(chart, withAgentValues(rawValues), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatalf("rendering task chart: %v", err)
	}

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "task-job.yaml") {
			continue
		}
		// With passwd-init always present, initContainers: should exist
		// and contain passwd-init. It must NOT be empty or contain only
		// comments (which would confuse the API server).
		if !strings.Contains(manifest, "initContainers:") {
			t.Fatal("task-job.yaml should contain initContainers key (passwd-init)")
		}
		if !strings.Contains(manifest, "name: passwd-init") {
			t.Fatal("task-job.yaml initContainers should contain passwd-init")
		}
		return
	}
	t.Fatal("task-job.yaml not rendered")
}

// The browser Service must NOT render for task mode.
func TestBrowserServiceNotRenderedForTaskMode(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}

	rawValues := map[string]interface{}{
		"agentType": "opencode",
		"mode":      "task",
		"task":      map[string]interface{}{"instructions": "probe"},
		"browser":   map[string]interface{}{"enabled": true},
		"runtimeImage": map[string]interface{}{
			"repository": "example/runtime",
			"tag":        "test",
		},
		"image": map[string]interface{}{
			"repository": "example/agent",
			"tag":        "test",
		},
		"toolbox":  map[string]interface{}{"enabled": false},
		"buildkit": map[string]interface{}{"enabled": true, "namespace": "test-build"},
	}

	values, err := chartutil.ToRenderValues(chart, withAgentValues(rawValues), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatalf("rendering task chart: %v", err)
	}

	for name, content := range rendered {
		if strings.HasSuffix(name, "browser-service.yaml") && strings.TrimSpace(content) != "" {
			t.Fatal("browser-service.yaml should not render for task mode")
		}
	}
}

// The browser skill ConfigMap must contain the task-mode note about
// agent-exclusive control when the skill is enabled for task mode.
func TestBrowserSkillContainsTaskModeNote(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}

	rawValues := map[string]interface{}{
		"agentType": "opencode",
		"mode":      "task",
		"task":      map[string]interface{}{"instructions": "probe"},
		"browser":   map[string]interface{}{"enabled": true},
		"runtimeImage": map[string]interface{}{
			"repository": "example/runtime",
			"tag":        "test",
		},
		"image": map[string]interface{}{
			"repository": "example/agent",
			"tag":        "test",
		},
		"toolbox": map[string]interface{}{"enabled": false},
		"skills": map[string]interface{}{
			"browser": map[string]interface{}{"enabled": true},
		},
		"buildkit": map[string]interface{}{"enabled": true, "namespace": "test-build"},
	}

	values, err := chartutil.ToRenderValues(chart, withAgentValues(rawValues), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatalf("rendering task chart: %v", err)
	}

	for name, content := range rendered {
		if strings.HasSuffix(name, "skill-configmaps.yaml") {
			if !strings.Contains(content, "task mode is agent-exclusive") {
				t.Fatal("browser skill ConfigMap should contain task-mode note")
			}
			return
		}
	}
	t.Fatal("skill-configmaps.yaml not rendered")
}

func TestHeadlessSkillConfigMapNonEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}

	rawValues := map[string]interface{}{
		"agentType":       "opencode",
		"mode":            "task",
		"task":            map[string]interface{}{"instructions": "probe"},
		"browserHeadless": map[string]interface{}{"enabled": true},
		"runtimeImage": map[string]interface{}{
			"repository": "example/runtime",
			"tag":        "test",
		},
		"image": map[string]interface{}{
			"repository": "example/agent",
			"tag":        "test",
		},
		"toolbox": map[string]interface{}{"enabled": false},
		"skills": map[string]interface{}{
			"browser-headless": map[string]interface{}{
				"enabled": true,
				"content": "headless browser skill content\n",
			},
		},
		"buildkit": map[string]interface{}{"enabled": true, "namespace": "test-build"},
	}

	values, err := chartutil.ToRenderValues(chart, withAgentValues(rawValues), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatalf("rendering task chart: %v", err)
	}

	var found bool
	for name, content := range rendered {
		if strings.HasSuffix(name, "skill-configmaps.yaml") {
			// Parse the ConfigMap documents
			docs := strings.Split(content, "---\n")
			for _, doc := range docs {
				if !strings.Contains(doc, "test-skill-browser-headless") {
					continue
				}
				found = true
				// Check SKILL.md is non-empty and substantial
				if !strings.Contains(doc, "headless browser skill content") {
					t.Error("headless skill ConfigMap should have non-empty SKILL.md")
				}
				// Check cdpshot.mjs is present
				if !strings.Contains(doc, "cdpshot.mjs") {
					t.Error("headless skill ConfigMap should include cdpshot.mjs")
				}
			}
		}
	}
	if !found {
		t.Fatal("headless skill ConfigMap not rendered")
	}
}

// TestHeadlessCDPShotIdentical asserts that the cdpshot.mjs shipped with
// the headless skill is byte-identical to the one shipped with the full
// browser skill, so they stay in sync.
func TestHeadlessCDPShotIdentical(t *testing.T) {
	browserData, err := charts.AgentHiveInstanceFS.ReadFile("agenthive-instance/files/skills/browser/cdpshot.mjs")
	if err != nil {
		t.Fatal(err)
	}
	headlessData, err := charts.AgentHiveInstanceFS.ReadFile("agenthive-instance/files/skills/browser-headless/cdpshot.mjs")
	if err != nil {
		t.Fatal(err)
	}
	if len(browserData) != len(headlessData) {
		t.Fatalf("browser cdpshot.mjs (%d bytes) != headless cdpshot.mjs (%d bytes)", len(browserData), len(headlessData))
	}
	for i := range browserData {
		if browserData[i] != headlessData[i] {
			t.Fatalf("browser cdpshot.mjs and headless cdpshot.mjs differ at byte %d", i)
		}
	}
}
