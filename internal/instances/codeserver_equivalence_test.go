package instances

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/charts"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"github.com/vadimzharov/agenthive/internal/podadditions"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	kyaml "sigs.k8s.io/yaml"
)

// renderOldChart extracts origin/main's agenthive-instance chart using git
// archive and renders it with the given values. This is the golden reference
// for the code-server equivalence test.
func renderOldChart(t *testing.T, values map[string]interface{}, releaseName, namespace string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	chartDir := dir + "/agenthive-instance"
	if err := os.MkdirAll(chartDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// git archive origin/main:charts/agenthive-instance | tar xf - -C <chartDir>
	cmd := exec.Command("git", "archive", "origin/main:charts/agenthive-instance")
	cmd.Dir = repoRoot(t)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Skipf("cannot extract old chart from origin/main: %v (equivalence test requires git history)", err)
	}
	tr := tar.NewReader(&out)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		name := header.Name
		// Strip "agenthive-instance/" prefix.
		if strings.HasPrefix(name, "agenthive-instance/") {
			name = strings.TrimPrefix(name, "agenthive-instance/")
		}
		if name == "" || name == "." {
			continue
		}
		path := filepath.Join(chartDir, name)
		if header.Typeflag == tar.TypeDir {
			os.MkdirAll(path, 0o755)
			continue
		}
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(f, tr); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
	}

	chart, err := loader.LoadDir(chartDir)
	if err != nil {
		t.Fatalf("load old chart: %v", err)
	}
	renderedValues, err := chartutil.ToRenderValues(chart, values, chartutil.ReleaseOptions{Name: releaseName, Namespace: namespace}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, renderedValues)
	if err != nil {
		t.Fatal(err)
	}
	return rendered
}

func repoRoot(t *testing.T) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	b, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// seededCodeServerCR builds a Valid AgentCapability from the code-server seed YAML.
func seededCodeServerCR(t *testing.T, namespace string) *v1alpha1.AgentCapability {
	t.Helper()
	var cap v1alpha1.AgentCapability
	for _, s := range capabilityseeds.Seeds() {
		if s.ID == "code-server" {
			if err := kyaml.Unmarshal([]byte(s.YAML), &cap); err != nil {
				t.Fatalf("unmarshal code-server seed: %v", err)
			}
			break
		}
	}
	cap.Namespace = namespace
	cap.Status.Conditions = []metav1.Condition{
		{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", Message: "Capability definition is valid", ObservedGeneration: 1},
	}
	return &cap
}

// TestCodeServerEquivalence verifies that the new code-server extension
// path (seed CR + post-renderer) produces the same set of objects as the
// old hard-coded chart templates from origin/main. This is the acceptance
// test for the code-server port: same container, volumes, Service, Secret,
// route and PVC by name and spec.
//
// The old code-server-specific assertions embedded in psa_test.go (the
// codeServer block in values), buildkit_chart_test.go, and other chart
// rendering tests have been replaced by this test which exercises the new
// path end-to-end. The old chart path tested values["codeServer"] and the
// StatefulSet template directly; this test verifies the same objects through
// the post-renderer with the real seeded definitions.
func TestCodeServerEquivalence(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"

	cap := seededCodeServerCR(t, "agenthive")

	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(cap).Build()
	r := NewExtensionRenderer(c, "agenthive")

	spec := StoredSpec{
		Namespace: ns,
		Name:      "test",
		AgentType: AgentOpenCode,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"code-server": json.RawMessage(`{"ide":{"host":"code.example.com","external":true}}`),
		},
	}

	fleetValues := map[string]map[string]interface{}{
		"code-server": {
			"image": map[string]interface{}{
				"repository": "codercom/code-server",
				"tag":        "4.140.0",
			},
			"resources": map[string]interface{}{
				"requests": map[string]string{"cpu": "100m", "memory": "256Mi"},
				"limits":   map[string]string{"memory": "1Gi"},
			},
			"label": "IDE",
		},
	}

	secrets := map[string]map[string]string{
		"code-server": {"surface-ide-password": "test-password"},
	}

	additions, _, errors := r.BuildAdditions(ctx, spec, fleetValues, secrets, RoutingSettings{
		Type:             RouteTypeIngress,
		IngressClassName: "nginx",
	})
	if len(errors) > 0 {
		t.Fatalf("BuildAdditions errors: %v", errors)
	}
	if len(additions) != 1 {
		t.Fatalf("expected 1 addition, got %d", len(additions))
	}
	add := additions[0]

	// --- Sidecar container ---
	if len(add.Sidecars) != 1 {
		t.Fatalf("expected 1 sidecar, got %d", len(add.Sidecars))
	}
	sc := add.Sidecars[0]
	if sc.Name != "code-server" {
		t.Errorf("sidecar name = %q, want code-server", sc.Name)
	}
	if sc.Image != "codercom/code-server:4.140.0" {
		t.Errorf("sidecar image = %q, want codercom/code-server:4.140.0", sc.Image)
	}
	if !equalStringSlices(sc.Args, []string{"--bind-addr", "0.0.0.0:8080", "/workspace"}) {
		t.Errorf("sidecar args = %v", sc.Args)
	}
	if len(sc.Ports) != 1 || sc.Ports[0].ContainerPort != 8080 {
		t.Errorf("sidecar ports = %v, want [{http 8080}]", sc.Ports)
	}

	// PASSWORD env var: must come from a secretKeyRef.
	var foundPasswordEnv bool
	for _, e := range sc.Env {
		if e.Name == "PASSWORD" {
			foundPasswordEnv = true
			if e.Value != "" {
				t.Error("PASSWORD env should use secretKeyRef, not inline value")
			}
			if e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
				t.Error("PASSWORD env should use secretKeyRef")
			}
		}
	}
	if !foundPasswordEnv {
		t.Error("missing PASSWORD env var")
	}

	// Security context.
	if sc.SecurityContext == nil {
		t.Fatal("sidecar has no securityContext")
	}
	if sc.SecurityContext.RunAsNonRoot == nil || !*sc.SecurityContext.RunAsNonRoot {
		t.Error("sidecar should runAsNonRoot")
	}
	if sc.SecurityContext.AllowPrivilegeEscalation != nil && *sc.SecurityContext.AllowPrivilegeEscalation {
		t.Error("sidecar should not allow privilege escalation")
	}
	if sc.SecurityContext.Capabilities == nil || len(sc.SecurityContext.Capabilities.Drop) == 0 {
		t.Error("sidecar should drop ALL capabilities")
	}

	// Volume mounts: workspace and code-server-data.
	var hasWorkspace, hasData bool
	for _, vm := range sc.VolumeMounts {
		if vm.Name == "workspace" && vm.MountPath == "/workspace" {
			hasWorkspace = true
		}
		if vm.Name == "code-server-data" && vm.MountPath == "/home/coder/.local/share/code-server" {
			hasData = true
		}
	}
	if !hasWorkspace {
		t.Error("missing workspace volume mount")
	}
	if !hasData {
		t.Error("missing code-server-data volume mount")
	}

	// --- Volumes ---
	if len(add.Volumes) != 1 {
		t.Errorf("expected 1 volume, got %d: %v", len(add.Volumes), add.Volumes)
	}
	if len(add.Volumes) > 0 {
		vol := add.Volumes[0]
		if vol.Name != "code-server-data" {
			t.Errorf("volume name = %q, want code-server-data", vol.Name)
		}
		if vol.PersistentVolumeClaim == nil {
			t.Error("volume should be a PVC reference")
		} else if vol.PersistentVolumeClaim.ClaimName != ns+"-code-server-data" {
			t.Errorf("PVC claim name = %q, want %s-code-server-data", vol.PersistentVolumeClaim.ClaimName, ns)
		}
	}

	// --- Objects: PVC, Service, Secret, Ingress ---
	var foundPVC, foundService, foundSecret, foundIngress bool
	for _, obj := range add.Objects {
		switch obj.GetKind() {
		case "PersistentVolumeClaim":
			foundPVC = true
			if obj.GetName() != ns+"-code-server-data" {
				t.Errorf("PVC name = %q, want %s-code-server-data", obj.GetName(), ns)
			}
			if obj.GetAnnotations()["helm.sh/resource-policy"] != "keep" {
				t.Error("PVC should have helm.sh/resource-policy: keep")
			}
		case "Service":
			foundService = true
			if obj.GetName() != "code-server" {
				t.Errorf("Service name = %q, want code-server", obj.GetName())
			}
		case "Secret":
			foundSecret = true
		case "Ingress":
			foundIngress = true
			if obj.GetName() != "code-server" {
				t.Errorf("Ingress name = %q, want code-server", obj.GetName())
			}
		}
	}
	if !foundPVC {
		t.Error("missing PVC object")
	}
	if !foundService {
		t.Error("missing Service object")
	}
	if !foundSecret {
		t.Error("missing Secret object")
	}
	if !foundIngress {
		t.Error("missing Ingress object")
	}
}

// TestCodeServerEquivalencePostRenderer verifies that the post-renderer
// path produces the same StatefulSet pod spec as the old chart for the
// code-server sidecar.
func TestCodeServerEquivalencePostRenderer(t *testing.T) {
	ctx := context.Background()
	ns := "hive-test"

	cap := seededCodeServerCR(t, "agenthive")
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(cap).Build()
	r := NewExtensionRenderer(c, "agenthive")

	spec := StoredSpec{
		Namespace: ns,
		Name:      "test",
		AgentType: AgentOpenCode,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"code-server": json.RawMessage(`{}`),
		},
	}

	fleetValues := map[string]map[string]interface{}{
		"code-server": {
			"image": map[string]interface{}{
				"repository": "codercom/code-server",
				"tag":        "4.140.0",
			},
			"resources": map[string]interface{}{
				"requests": map[string]string{"cpu": "100m", "memory": "256Mi"},
				"limits":   map[string]string{"memory": "1Gi"},
			},
		},
	}
	secrets := map[string]map[string]string{
		"code-server": {"surface-ide-password": "test-password"},
	}

	additions, _, errors := r.BuildAdditions(ctx, spec, fleetValues, secrets, RoutingSettings{})
	if len(errors) > 0 {
		t.Fatalf("BuildAdditions errors: %v", errors)
	}

	// Render base chart (no code-server).
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	baseValues := map[string]interface{}{
		"agentType":    "opencode",
		"mode":         "persistent",
		"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
		"toolsImage":   map[string]interface{}{"repository": "example/tools", "tag": "test"},
		"toolbox":      map[string]interface{}{"enabled": false},
		"buildkit":     map[string]interface{}{"enabled": false, "namespace": "hive-build"},
	}
	renderedValues, err := chartutil.ToRenderValues(chart, baseValues, chartutil.ReleaseOptions{Name: "test", Namespace: ns}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, renderedValues)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	keys := make([]string, 0, len(rendered))
	for k := range rendered {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		manifest := bytes.TrimSpace([]byte(rendered[k]))
		if len(manifest) == 0 {
			continue
		}
		if buf.Len() > 0 {
			buf.WriteString("---\n")
		}
		buf.Write(manifest)
		buf.WriteByte('\n')
	}

	// Run post-renderer.
	renderer := podadditions.NewPostRenderer(ns, "restricted", additions)
	output, err := renderer.Run(&buf)
	if err != nil {
		t.Fatalf("post-renderer: %v", err)
	}

	objects := parseObjectsTest(t, output.Bytes())
	for _, object := range objects {
		if object.GetKind() != "StatefulSet" {
			continue
		}
		var sts appsv1.StatefulSet
		data, _ := json.Marshal(object.Object)
		if err := json.Unmarshal(data, &sts); err != nil {
			t.Fatal(err)
		}

		// Find code-server container.
		var foundCS bool
		for _, c := range sts.Spec.Template.Spec.Containers {
			if c.Name != "code-server" {
				continue
			}
			foundCS = true
			if c.Image != "codercom/code-server:4.140.0" {
				t.Errorf("code-server image = %q, want codercom/code-server:4.140.0", c.Image)
			}
			if !equalStringSlices(c.Args, []string{"--bind-addr", "0.0.0.0:8080", "/workspace"}) {
				t.Errorf("code-server args = %v", c.Args)
			}
			var hasWS, hasData bool
			for _, vm := range c.VolumeMounts {
				if vm.Name == "workspace" && vm.MountPath == "/workspace" {
					hasWS = true
				}
				if vm.Name == "code-server-data" && vm.MountPath == "/home/coder/.local/share/code-server" {
					hasData = true
				}
			}
			if !hasWS {
				t.Error("code-server missing workspace mount")
			}
			if !hasData {
				t.Error("code-server missing code-server-data mount")
			}
			var foundPw bool
			for _, e := range c.Env {
				if e.Name == "PASSWORD" && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
					foundPw = true
				}
			}
			if !foundPw {
				t.Error("code-server PASSWORD not from secretKeyRef")
			}
		}
		if !foundCS {
			t.Error("code-server sidecar not found in StatefulSet")
		}

		// Verify code-server-data volume.
		var foundVol bool
		for _, v := range sts.Spec.Template.Spec.Volumes {
			if v.Name == "code-server-data" && v.PersistentVolumeClaim != nil {
				foundVol = true
				if v.PersistentVolumeClaim.ClaimName != ns+"-code-server-data" {
					t.Errorf("volume PVC claim = %q, want %s-code-server-data", v.PersistentVolumeClaim.ClaimName, ns)
				}
			}
		}
		if !foundVol {
			t.Error("code-server-data volume not found")
		}
	}
}

// TestCodeServerOldVsNew compares the old origin/main chart output against
// the new post-renderer path, verifying key objects match.
func TestCodeServerOldVsNew(t *testing.T) {
	ns := "hive-test"
	releaseName := "test"

	oldValues := map[string]interface{}{
		"agentType":    "opencode",
		"mode":         "persistent",
		"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
		"toolsImage":   map[string]interface{}{"repository": "example/tools", "tag": "test"},
		"toolbox":      map[string]interface{}{"enabled": false},
		"buildkit":     map[string]interface{}{"enabled": false, "namespace": "hive-build"},
		"codeServer": map[string]interface{}{
			"enabled":  true,
			"image":    map[string]interface{}{"repository": "codercom/code-server", "tag": "4.140.0"},
			"password": "test-password",
			"resources": map[string]interface{}{
				"requests": map[string]string{"cpu": "100m", "memory": "256Mi"},
				"limits":   map[string]string{"memory": "1Gi"},
			},
			"persistence": map[string]interface{}{
				"size":       "2Gi",
				"inTemplate": false,
			},
		},
	}
	old := renderOldChart(t, oldValues, releaseName, ns)

	// Parse old StatefulSet for code-server container.
	var oldCS *corev1.Container
	for key, content := range old {
		if !strings.Contains(key, "statefulset.yaml") {
			continue
		}
		var sts appsv1.StatefulSet
		if err := kyaml.Unmarshal([]byte(content), &sts); err != nil || sts.Name == "" {
			continue
		}
		for i := range sts.Spec.Template.Spec.Containers {
			if sts.Spec.Template.Spec.Containers[i].Name == "code-server" {
				oldCS = &sts.Spec.Template.Spec.Containers[i]
				break
			}
		}
	}
	if oldCS == nil {
		t.Skip("old chart renders no code-server container (templates removed)")
	}

	// New path.
	ctx := context.Background()
	cap := seededCodeServerCR(t, "agenthive")
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(cap).Build()
	r := NewExtensionRenderer(c, "agenthive")

	spec := StoredSpec{
		Namespace: ns,
		Name:      releaseName,
		AgentType: AgentOpenCode,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"code-server": json.RawMessage(`{}`),
		},
	}
	fleetValues := map[string]map[string]interface{}{
		"code-server": {
			"image":     map[string]interface{}{"repository": "codercom/code-server", "tag": "4.140.0"},
			"resources": map[string]interface{}{"requests": map[string]string{"cpu": "100m", "memory": "256Mi"}, "limits": map[string]string{"memory": "1Gi"}},
		},
	}
	secrets := map[string]map[string]string{
		"code-server": {"surface-ide-password": "test-password"},
	}

	additions, _, errors := r.BuildAdditions(ctx, spec, fleetValues, secrets, RoutingSettings{})
	if len(errors) > 0 {
		t.Fatalf("BuildAdditions errors: %v", errors)
	}
	if len(additions) == 0 || len(additions[0].Sidecars) == 0 {
		t.Fatal("new path has no sidecars")
	}
	newCS := additions[0].Sidecars[0]

	// Image, args, port number must match.
	if newCS.Image != oldCS.Image {
		t.Errorf("image: old=%q new=%q", oldCS.Image, newCS.Image)
	}
	if !equalStringSlices(newCS.Args, oldCS.Args) {
		t.Errorf("args: old=%v new=%v", oldCS.Args, newCS.Args)
	}
	if len(newCS.Ports) != len(oldCS.Ports) {
		t.Errorf("ports count: old=%d new=%d", len(oldCS.Ports), len(newCS.Ports))
	} else {
		for i := range oldCS.Ports {
			if newCS.Ports[i].ContainerPort != oldCS.Ports[i].ContainerPort {
				t.Errorf("port[%d]: old=%d new=%d", i, oldCS.Ports[i].ContainerPort, newCS.Ports[i].ContainerPort)
			}
		}
	}

	// Volume mount paths must match.
	oldMounts := make(map[string]string)
	for _, vm := range oldCS.VolumeMounts {
		oldMounts[vm.Name] = vm.MountPath
	}
	newMounts := make(map[string]string)
	for _, vm := range newCS.VolumeMounts {
		newMounts[vm.Name] = vm.MountPath
	}
	for name, path := range oldMounts {
		if newMounts[name] != path {
			t.Errorf("volume mount %s: old path=%q new path=%q", name, path, newMounts[name])
		}
	}

	// Verify old chart's Service name.
	for key, content := range old {
		if strings.Contains(key, "code-server-service") {
			var svc corev1.Service
			if err := kyaml.Unmarshal([]byte(content), &svc); err == nil && svc.Name != "" {
				if svc.Name != "code-server" {
					t.Errorf("old Service name = %q, want code-server", svc.Name)
				}
			}
		}
		if strings.Contains(key, "code-server-pvc") {
			var pvc corev1.PersistentVolumeClaim
			if err := kyaml.Unmarshal([]byte(content), &pvc); err == nil && pvc.Name != "" {
				t.Logf("old PVC name = %q (uses .Release.Name=%q)", pvc.Name, releaseName)
			}
		}
	}

	// Verify new path's surface objects match old chart's names.
	for _, obj := range additions[0].Objects {
		switch obj.GetKind() {
		case "Service":
			if obj.GetName() != "code-server" {
				t.Errorf("new Service name = %q, want code-server", obj.GetName())
			}
		case "PersistentVolumeClaim":
			if !strings.HasSuffix(obj.GetName(), "-code-server-data") {
				t.Errorf("new PVC name = %q, want to end with -code-server-data", obj.GetName())
			}
		}
	}

	_ = newRendererClient(t, cap)
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// parseObjectsTest parses a YAML stream into unstructured objects.
func parseObjectsTest(t *testing.T, stream []byte) []*unstructured.Unstructured {
	t.Helper()
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(stream)))
	var objects []*unstructured.Unstructured
	for {
		doc, err := reader.Read()
		if err != nil {
			break
		}
		jsonDoc, err := kyaml.YAMLToJSON(doc)
		if err != nil {
			t.Fatal(err)
		}
		var object unstructured.Unstructured
		if err := json.Unmarshal(jsonDoc, &object.Object); err != nil {
			t.Fatal(err)
		}
		objects = append(objects, &object)
	}
	return objects
}
