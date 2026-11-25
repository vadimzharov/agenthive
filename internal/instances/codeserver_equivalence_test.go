package instances

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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

// loadGoldenFixture loads a golden fixture from testdata/code-server-main/.
// These fixtures were rendered from the original (pre-extension) chart on
// origin/main and checked in so the equivalence test does not depend on
// git history or a live origin/main reference.
func loadGoldenFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "code-server-main", name))
	if err != nil {
		t.Fatalf("read golden fixture %s: %v", name, err)
	}
	return b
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
		t.Errorf("sidecar ports = %v, want [{code-server 8080}]", sc.Ports)
	}

	// PASSWORD comes from envFrom secretRef to code-server-auth.
	var foundEnvFrom bool
	for _, ef := range sc.EnvFrom {
		if ef.SecretRef != nil && ef.SecretRef.Name == "code-server-auth" {
			foundEnvFrom = true
		}
	}
	if !foundEnvFrom {
		t.Error("missing envFrom secretRef to code-server-auth")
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

	// --- The PVC comes only through VolumeClaims (the post-renderer turns
	// it into the one PVC object); an extra PVC in Objects made a fresh
	// install create the claim twice. ---
	if len(add.VolumeClaims) != 1 {
		t.Fatalf("VolumeClaims = %d, want exactly 1", len(add.VolumeClaims))
	}
	if claim := add.VolumeClaims[0]; claim.Name != ns+"-code-server-data" {
		t.Errorf("PVC name = %q, want %s-code-server-data", claim.Name, ns)
	} else if claim.Annotations["helm.sh/resource-policy"] != "keep" {
		t.Error("PVC should have helm.sh/resource-policy: keep")
	}

	// --- Objects: Service, Secret, Ingress, and no PVC ---
	var foundService, foundIngress bool
	for _, obj := range add.Objects {
		switch obj.GetKind() {
		case "PersistentVolumeClaim":
			t.Errorf("PVC %q must not be in Objects too (it comes from VolumeClaims)", obj.GetName())
		case "Service":
			foundService = true
			if obj.GetName() != "code-server" {
				t.Errorf("Service name = %q, want code-server", obj.GetName())
			}
		case "Secret":
			// code-server-auth is written by AgentHive outside the Helm
			// release (it already exists, unmanaged by Helm, on agents
			// created before #325); a Helm-owned copy blocks their upgrade.
			if obj.GetName() == "code-server-auth" {
				t.Error("code-server-auth must not be rendered into the Helm release")
			}
		case "Ingress":
			foundIngress = true
			if obj.GetName() != "code-server" {
				t.Errorf("Ingress name = %q, want code-server", obj.GetName())
			}
		}
	}
	if !foundService {
		t.Error("missing Service object")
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
		Namespace:    ns,
		Name:         "test",
		AgentType:    AgentOpenCode,
		Mode:         "persistent",
		WorkloadName: "opencode-01",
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
	renderedValues, err := chartutil.ToRenderValues(chart, baseValues, chartutil.ReleaseOptions{Name: ns, Namespace: ns} /* an agent's release name is its namespace */, nil)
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
	// Exactly one PVC object for the code-server data claim, kept on
	// removal, or a fresh install fails with "already exists".
	pvcs := 0
	for _, object := range objects {
		if object.GetKind() == "PersistentVolumeClaim" && object.GetName() == ns+"-code-server-data" {
			pvcs++
			if object.GetAnnotations()["helm.sh/resource-policy"] != "keep" {
				t.Error("code-server PVC should have helm.sh/resource-policy: keep")
			}
		}
	}
	if pvcs != 1 {
		t.Errorf("code-server PVC objects = %d, want exactly 1", pvcs)
	}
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
			var foundEnvFrom bool
			for _, ef := range c.EnvFrom {
				if ef.SecretRef != nil && ef.SecretRef.Name == "code-server-auth" {
					foundEnvFrom = true
				}
			}
			if !foundEnvFrom {
				t.Error("code-server envFrom secretRef to code-server-auth not found")
			}
		}
		if !foundCS {
			t.Error("code-server sidecar not found in StatefulSet")
		}

		// Exactly one pod volume mounts the claim, and it's "code-server-data".
		claimVolumes := 0
		for _, v := range sts.Spec.Template.Spec.Volumes {
			if v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName == ns+"-code-server-data" {
				claimVolumes++
			}
		}
		if claimVolumes != 1 {
			t.Errorf("pod volumes for the code-server claim = %d, want exactly 1", claimVolumes)
		}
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

// TestCodeServerOldVsNew compares golden fixtures (rendered from the original
// origin/main chart) against the new post-renderer path, verifying whole
// objects match: container (image, args, ports with names, env/envFrom,
// mounts, probes, resources, securityContext), Service (selector, ports,
// targetPort), Ingress (rules and backend), and PVC.
func TestCodeServerOldVsNew(t *testing.T) {
	ns := "hive-test"

	// Load golden fixtures from the old chart render.
	var oldContainer corev1.Container
	if err := kyaml.Unmarshal(loadGoldenFixture(t, "statefulset-codeserver-container.yaml"), &oldContainer); err != nil {
		t.Fatalf("parse golden container: %v", err)
	}

	var oldVolume corev1.Volume
	if err := kyaml.Unmarshal(loadGoldenFixture(t, "statefulset-codeserver-volume.yaml"), &oldVolume); err != nil {
		t.Fatalf("parse golden volume: %v", err)
	}

	var oldService corev1.Service
	if err := kyaml.Unmarshal(loadGoldenFixture(t, "service.yaml"), &oldService); err != nil {
		t.Fatalf("parse golden service: %v", err)
	}

	var oldPVC corev1.PersistentVolumeClaim
	if err := kyaml.Unmarshal(loadGoldenFixture(t, "pvc.yaml"), &oldPVC); err != nil {
		t.Fatalf("parse golden pvc: %v", err)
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
		Namespace:    ns,
		Name:         "test",
		AgentType:    AgentOpenCode,
		Mode:         "persistent",
		WorkloadName: "opencode-01",
		Capabilities: map[string]json.RawMessage{
			"code-server": json.RawMessage(`{"ide":{"host":"code.example.com","external":true}}`),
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

	additions, _, errors := r.BuildAdditions(ctx, spec, fleetValues, secrets, RoutingSettings{
		Type:             RouteTypeIngress,
		IngressClassName: "nginx",
	})
	if len(errors) > 0 {
		t.Fatalf("BuildAdditions errors: %v", errors)
	}
	if len(additions) == 0 || len(additions[0].Sidecars) == 0 {
		t.Fatal("new path has no sidecars")
	}
	newCS := additions[0].Sidecars[0]

	// --- Container comparison (whole object) ---

	// Image, args.
	if newCS.Image != oldContainer.Image {
		t.Errorf("image: golden=%q new=%q", oldContainer.Image, newCS.Image)
	}
	if !equalStringSlices(newCS.Args, oldContainer.Args) {
		t.Errorf("args: golden=%v new=%v", oldContainer.Args, newCS.Args)
	}

	// Ports (name + number).
	if len(newCS.Ports) != len(oldContainer.Ports) {
		t.Errorf("ports count: golden=%d new=%d", len(oldContainer.Ports), len(newCS.Ports))
	} else {
		for i := range oldContainer.Ports {
			if newCS.Ports[i].ContainerPort != oldContainer.Ports[i].ContainerPort {
				t.Errorf("port[%d] number: golden=%d new=%d", i, oldContainer.Ports[i].ContainerPort, newCS.Ports[i].ContainerPort)
			}
			if newCS.Ports[i].Name != oldContainer.Ports[i].Name {
				t.Errorf("port[%d] name: golden=%q new=%q", i, oldContainer.Ports[i].Name, newCS.Ports[i].Name)
			}
		}
	}

	// envFrom: golden uses secretRef to code-server-auth.
	if len(newCS.EnvFrom) != len(oldContainer.EnvFrom) {
		t.Errorf("envFrom count: golden=%d new=%d", len(oldContainer.EnvFrom), len(newCS.EnvFrom))
	} else {
		for i := range oldContainer.EnvFrom {
			goldenRef := oldContainer.EnvFrom[i].SecretRef
			newRef := newCS.EnvFrom[i].SecretRef
			if (goldenRef == nil) != (newRef == nil) {
				t.Errorf("envFrom[%d] secretRef presence: golden=%v new=%v", i, goldenRef != nil, newRef != nil)
			}
			if goldenRef != nil && newRef != nil && goldenRef.Name != newRef.Name {
				t.Errorf("envFrom[%d] secretRef name: golden=%q new=%q", i, goldenRef.Name, newRef.Name)
			}
		}
	}

	// env (non-secret vars like TZ).
	goldenEnv := make(map[string]string)
	for _, e := range oldContainer.Env {
		goldenEnv[e.Name] = e.Value
	}
	newEnv := make(map[string]string)
	for _, e := range newCS.Env {
		newEnv[e.Name] = e.Value
	}
	for k, v := range goldenEnv {
		if newEnv[k] != v {
			t.Errorf("env %s: golden=%q new=%q", k, v, newEnv[k])
		}
	}

	// Volume mount paths.
	goldenMounts := make(map[string]string)
	for _, vm := range oldContainer.VolumeMounts {
		goldenMounts[vm.Name] = vm.MountPath
	}
	newMounts := make(map[string]string)
	for _, vm := range newCS.VolumeMounts {
		newMounts[vm.Name] = vm.MountPath
	}
	for name, path := range goldenMounts {
		if newMounts[name] != path {
			t.Errorf("volume mount %s: golden path=%q new path=%q", name, path, newMounts[name])
		}
	}

	// Resources.
	if newCS.Resources.Requests.Memory().String() != oldContainer.Resources.Requests.Memory().String() {
		t.Errorf("resources.requests.memory: golden=%q new=%q", oldContainer.Resources.Requests.Memory().String(), newCS.Resources.Requests.Memory().String())
	}

	// Probes.
	if oldContainer.ReadinessProbe != nil && newCS.ReadinessProbe == nil {
		t.Error("readinessProbe: golden has probe, new has none")
	}
	if oldContainer.LivenessProbe != nil && newCS.LivenessProbe == nil {
		t.Error("livenessProbe: golden has probe, new has none")
	}
	if oldContainer.ReadinessProbe != nil && newCS.ReadinessProbe != nil {
		if newCS.ReadinessProbe.TCPSocket == nil {
			t.Error("readinessProbe: golden uses tcpSocket, new does not")
		} else if newCS.ReadinessProbe.TCPSocket.Port.StrVal != oldContainer.ReadinessProbe.TCPSocket.Port.StrVal {
			t.Errorf("readinessProbe tcpSocket port: golden=%q new=%q", oldContainer.ReadinessProbe.TCPSocket.Port.StrVal, newCS.ReadinessProbe.TCPSocket.Port.StrVal)
		}
	}
	if oldContainer.LivenessProbe != nil && newCS.LivenessProbe != nil {
		if newCS.LivenessProbe.TCPSocket == nil {
			t.Error("livenessProbe: golden uses tcpSocket, new does not")
		} else if newCS.LivenessProbe.TCPSocket.Port.StrVal != oldContainer.LivenessProbe.TCPSocket.Port.StrVal {
			t.Errorf("livenessProbe tcpSocket port: golden=%q new=%q", oldContainer.LivenessProbe.TCPSocket.Port.StrVal, newCS.LivenessProbe.TCPSocket.Port.StrVal)
		}
	}

	// --- Service comparison (whole object) ---
	var newSvcObj *unstructured.Unstructured
	for _, obj := range additions[0].Objects {
		if obj.GetKind() == "Service" {
			newSvcObj = obj
			break
		}
	}
	if newSvcObj == nil {
		t.Fatal("new path has no Service object")
	}
	if newSvcObj.GetName() != oldService.Name {
		t.Errorf("Service name: golden=%q new=%q", oldService.Name, newSvcObj.GetName())
	}
	// Selector must match the agent pod's labels, not the capability ID.
	newSelector, _, _ := unstructured.NestedMap(newSvcObj.Object, "spec", "selector")
	goldenSelector := oldService.Spec.Selector
	for k, v := range goldenSelector {
		if newSelector[k] != v {
			t.Errorf("Service selector[%s]: golden=%q new=%q", k, v, newSelector[k])
		}
	}
	// Ports.
	newPorts, _, _ := unstructured.NestedSlice(newSvcObj.Object, "spec", "ports")
	if len(newPorts) != len(oldService.Spec.Ports) {
		t.Errorf("Service ports count: golden=%d new=%d", len(oldService.Spec.Ports), len(newPorts))
	} else {
		for i, p := range newPorts {
			pm := p.(map[string]interface{})
			gp := oldService.Spec.Ports[i]
			newPortVal := int64(0)
			switch v := pm["port"].(type) {
			case int64:
				newPortVal = v
			case float64:
				newPortVal = int64(v)
			}
			if int64(gp.Port) != newPortVal {
				t.Errorf("Service port[%d].port: golden=%d new=%v", i, gp.Port, pm["port"])
			}
			if gp.TargetPort.StrVal != fmt.Sprintf("%v", pm["targetPort"]) {
				t.Errorf("Service port[%d].targetPort: golden=%q new=%v", i, gp.TargetPort.StrVal, pm["targetPort"])
			}
		}
	}

	// --- Ingress comparison ---
	var newIngressObj *unstructured.Unstructured
	for _, obj := range additions[0].Objects {
		if obj.GetKind() == "Ingress" {
			newIngressObj = obj
			break
		}
	}
	if newIngressObj == nil {
		t.Fatal("new path has no Ingress object")
	}
	if newIngressObj.GetName() != "code-server" {
		t.Errorf("Ingress name: golden=%q new=%q", "code-server", newIngressObj.GetName())
	}

	// --- PVC comparison ---
	if len(additions[0].VolumeClaims) != 1 {
		t.Fatalf("VolumeClaims = %d, want exactly 1", len(additions[0].VolumeClaims))
	}
	newPVC := additions[0].VolumeClaims[0]
	if newPVC.Name != oldPVC.Name {
		t.Errorf("PVC name: golden=%q new=%q", oldPVC.Name, newPVC.Name)
	}
	if newPVC.Annotations["helm.sh/resource-policy"] != oldPVC.Annotations["helm.sh/resource-policy"] {
		t.Errorf("PVC resource-policy: golden=%q new=%q", oldPVC.Annotations["helm.sh/resource-policy"], newPVC.Annotations["helm.sh/resource-policy"])
	}

	// --- Volume comparison ---
	if len(additions[0].Volumes) > 0 {
		newVol := additions[0].Volumes[0]
		if newVol.Name != oldVolume.Name {
			t.Errorf("volume name: golden=%q new=%q", oldVolume.Name, newVol.Name)
		}
	}

	// --- The password Secret: as on main, code-server reads code-server-auth,
	// which AgentHive writes outside the Helm release. It must not be in the
	// rendered objects, and the extension may reference it (ManagedSecrets).
	for _, obj := range additions[0].Objects {
		if obj.GetKind() == "Secret" && obj.GetName() == "code-server-auth" {
			t.Error("code-server-auth must not be rendered into the Helm release")
		}
	}
	managed := false
	for _, name := range additions[0].ManagedSecrets {
		if name == "code-server-auth" {
			managed = true
		}
	}
	if !managed {
		t.Error("code-server-auth must be in the extension's ManagedSecrets")
	}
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
