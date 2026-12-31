package instances

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	kyaml "sigs.k8s.io/yaml"
)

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

// TestCodeServerEquivalence verifies the code-server extension path
// (seed CR + post-renderer) produces the correct objects: container,
// volumes, Service, route, PVC, and password from the managed Secret.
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
		AgentType: AgentClaude,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"code-server": json.RawMessage(`{"inheritAgentConfig":true,"ide":{"host":"code.example.com","external":true}}`),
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
	if sc.Ports[0].Name != "code-server" {
		t.Errorf("sidecar port name = %q, want code-server", sc.Ports[0].Name)
	}

	// PASSWORD comes from secretKeyRef to the managed extension secret.
	var foundPasswordRef bool
	for _, ev := range sc.Env {
		if ev.Name == "PASSWORD" && ev.ValueFrom != nil && ev.ValueFrom.SecretKeyRef != nil {
			ref := ev.ValueFrom.SecretKeyRef
			if ref.Name != ns+"-code-server-ext" {
				t.Errorf("PASSWORD secretKeyRef name = %q, want %s-code-server-ext", ref.Name, ns)
			}
			if ref.Key != "surface-ide-password" {
				t.Errorf("PASSWORD secretKeyRef key = %q, want surface-ide-password", ref.Key)
			}
			foundPasswordRef = true
		}
	}
	if !foundPasswordRef {
		t.Error("missing PASSWORD env with secretKeyRef to managed extension secret")
	}

	// TZ env var.
	var foundTZ bool
	for _, ev := range sc.Env {
		if ev.Name == "TZ" {
			foundTZ = true
			// Value is templated from .instance.timezone
			if ev.Value == "" {
				t.Error("TZ env var should have a value")
			}
		}
	}
	if !foundTZ {
		t.Error("missing TZ env var")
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

	// Probes.
	if sc.ReadinessProbe == nil {
		t.Error("missing readinessProbe")
	} else if sc.ReadinessProbe.TCPSocket == nil {
		t.Error("readinessProbe should use tcpSocket")
	} else if sc.ReadinessProbe.TCPSocket.Port.StrVal != "code-server" {
		t.Errorf("readinessProbe tcpSocket port = %q, want code-server", sc.ReadinessProbe.TCPSocket.Port.StrVal)
	}
	if sc.LivenessProbe == nil {
		t.Error("missing livenessProbe")
	} else if sc.LivenessProbe.TCPSocket == nil {
		t.Error("livenessProbe should use tcpSocket")
	} else if sc.LivenessProbe.TCPSocket.Port.StrVal != "code-server" {
		t.Errorf("livenessProbe tcpSocket port = %q, want code-server", sc.LivenessProbe.TCPSocket.Port.StrVal)
	}

	// Volume mounts: workspace and code-server-data.
	var hasWorkspace, hasData bool
	for _, vm := range sc.VolumeMounts {
		if vm.Name == "workspace" && vm.MountPath == "/workspace" {
			hasWorkspace = true
		}
		if vm.Name == "code-server-data" && vm.MountPath == "/home/opencode/.local/share/code-server" {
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

	// --- Objects: Service, Ingress, no PVC, no rendered Secret ---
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
			// No Helm-rendered Secret for surface passwords.
			t.Errorf("unexpected rendered Secret %q — surface passwords are wired to the managed extension secret", obj.GetName())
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

	// ManagedSecrets should contain the extension secret, not code-server-auth.
	if len(add.ManagedSecrets) != 1 {
		t.Errorf("ManagedSecrets = %v, want exactly 1", add.ManagedSecrets)
	}
	if len(add.ManagedSecrets) > 0 && add.ManagedSecrets[0] != ns+"-code-server-ext" {
		t.Errorf("ManagedSecrets[0] = %q, want %s-code-server-ext", add.ManagedSecrets[0], ns)
	}
}

// TestCodeServerEquivalencePostRenderer verifies the post-renderer path
// produces the correct StatefulSet pod spec: one PVC, one pod volume,
// PASSWORD from the managed Secret, probes, TZ, and correct mounts.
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
		AgentType:    AgentClaude,
		Mode:         "persistent",
		WorkloadName: "claude-01",
		Capabilities: map[string]json.RawMessage{
			"code-server": json.RawMessage(`{"inheritAgentConfig":true,"ide":{"host":"code.example.com","external":true}}`),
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
		"agentType":       "opencode",
		"mode":            "persistent",
		"keepHomeFolders": []interface{}{".local"},
		"runtimeImage":    map[string]interface{}{"repository": "example/runtime", "tag": "test"},
		"toolsImage":      map[string]interface{}{"repository": "example/tools", "tag": "test"},
		"toolbox":         map[string]interface{}{"enabled": false},
		"buildkit":        map[string]interface{}{"enabled": false, "namespace": "hive-build"},
	}
	renderedValues, err := chartutil.ToRenderValues(chart, withAgentValues(baseValues), chartutil.ReleaseOptions{Name: ns, Namespace: ns} /* an agent's release name is its namespace */, nil)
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
			var inheritsKeptLocal, inheritsCover, keptCodeServerPath bool
			for _, vm := range c.VolumeMounts {
				if vm.Name == "workspace" && vm.MountPath == "/workspace" {
					hasWS = true
				}
				if vm.Name == "code-server-data" && vm.MountPath == "/home/opencode/.local/share/code-server" {
					hasData = true
				}
				if vm.Name == "data" && vm.MountPath == "/home/opencode/.local" && vm.SubPath == "home-keep/.local" {
					inheritsKeptLocal = true
				}
				if vm.Name == "home-keep-cover" && vm.ReadOnly {
					inheritsCover = true
				}
				if vm.Name == "code-server-data" && vm.MountPath == "/home/opencode/.local/share/code-server" {
					keptCodeServerPath = true
				}
			}
			if !hasWS {
				t.Error("code-server missing workspace mount")
			}
			if !hasData {
				t.Error("code-server missing code-server-data mount")
			}
			if !inheritsKeptLocal || !inheritsCover || !keptCodeServerPath {
				t.Errorf("code-server retained mounts local=%t cover=%t codeServerPath=%t", inheritsKeptLocal, inheritsCover, keptCodeServerPath)
			}

			// PASSWORD must come from secretKeyRef to the managed extension secret.
			var foundPassword bool
			for _, ev := range c.Env {
				if ev.Name == "PASSWORD" && ev.ValueFrom != nil && ev.ValueFrom.SecretKeyRef != nil {
					ref := ev.ValueFrom.SecretKeyRef
					if ref.Name != ns+"-code-server-ext" {
						t.Errorf("PASSWORD secretKeyRef name = %q, want %s-code-server-ext", ref.Name, ns)
					}
					if ref.Key != "surface-ide-password" {
						t.Errorf("PASSWORD secretKeyRef key = %q, want surface-ide-password", ref.Key)
					}
					foundPassword = true
				}
			}
			if !foundPassword {
				t.Error("code-server PASSWORD not from managed extension secret")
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

// TestCodeServerServiceSelector verifies the Service selects the agent pod,
// not the capability ID, and uses the correct targetPort.
func TestCodeServerServiceSelector(t *testing.T) {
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
		AgentType:    AgentClaude,
		Mode:         "persistent",
		WorkloadName: "claude-01",
		Capabilities: map[string]json.RawMessage{
			"code-server": json.RawMessage(`{"inheritAgentConfig":true,"ide":{"host":"code.example.com","external":true}}`),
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

	additions, _, errors := r.BuildAdditions(ctx, spec, fleetValues, secrets, RoutingSettings{
		Type:             RouteTypeIngress,
		IngressClassName: "nginx",
	})
	if len(errors) > 0 {
		t.Fatalf("BuildAdditions errors: %v", errors)
	}
	if len(additions) == 0 {
		t.Fatal("no additions")
	}

	// Find Service object.
	var svcObj *unstructured.Unstructured
	for _, obj := range additions[0].Objects {
		if obj.GetKind() == "Service" {
			svcObj = obj
			break
		}
	}
	if svcObj == nil {
		t.Fatal("missing Service object")
	}

	// Selector must match the agent pod's labels (app: <workloadName>).
	selector, _, _ := unstructured.NestedMap(svcObj.Object, "spec", "selector")
	if selector["app"] != "claude-01" {
		t.Errorf("Service selector[app] = %q, want claude-01", selector["app"])
	}

	// Ports: targetPort should be the named port "code-server".
	ports, _, _ := unstructured.NestedSlice(svcObj.Object, "spec", "ports")
	if len(ports) != 1 {
		t.Fatalf("Service ports = %d, want 1", len(ports))
	}
	pm := ports[0].(map[string]interface{})
	if pm["targetPort"] != "code-server" {
		t.Errorf("Service targetPort = %v, want code-server", pm["targetPort"])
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

func TestCodeServerRemainsCompatibleWithOpenCode(t *testing.T) {
	cap := seededCodeServerCR(t, "agenthive")
	if got := cap.Spec.Compatibility.AgentTypes; len(got) != 1 || got[0] != "*" {
		t.Fatalf("code-server agent types = %v, want wildcard compatibility", got)
	}
}

func TestCodeServerInheritanceRequiresEmbeddedSpecAndSupportedAgent(t *testing.T) {
	for _, tc := range []struct {
		name      string
		agent     AgentType
		edit      bool
		wantError bool
	}{
		{name: "claude allowed", agent: AgentClaude},
		{name: "codex allowed", agent: AgentCodex},
		{name: "pi allowed", agent: AgentType("pi")},
		{name: "opencode allowed", agent: AgentOpenCode},
		{name: "unsupported agent denied", agent: AgentType("other"), wantError: true},
		{name: "edited definition denied", agent: AgentClaude, edit: true, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := seededCodeServerCR(t, "agenthive")
			if tc.edit {
				cap.Spec.DisplayName += " edited"
			}
			scheme := runtime.NewScheme()
			_ = clientgoscheme.AddToScheme(scheme)
			_ = v1alpha1.AddToScheme(scheme)
			c := fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(cap).Build()
			r := NewExtensionRenderer(c, "agenthive")
			spec := StoredSpec{Namespace: "hive-test", Name: "test", AgentType: tc.agent, Mode: "persistent", Capabilities: map[string]json.RawMessage{"code-server": json.RawMessage(`{"inheritAgentConfig":true,"ide":{"host":"code.example.com","external":true}}`)}}
			adds, _, errs := r.BuildAdditions(context.Background(), spec, nil, map[string]map[string]string{"code-server": {"surface-ide-password": "ide-secret"}}, RoutingSettings{})
			if tc.wantError {
				if len(errs) == 0 {
					t.Fatal("expected validation error")
				}
				return
			}
			if len(errs) > 0 {
				t.Fatalf("BuildAdditions: %v", errs)
			}
			if len(adds) != 1 || !adds[0].InheritAgentContainer {
				t.Fatalf("addition did not authorize inheritance: %#v", adds)
			}
			// Only opencode stages its binary and wrapper for the IDE (#1041).
			if got, want := adds[0].StageOpencodeForIDE, tc.agent == AgentOpenCode; got != want {
				t.Errorf("StageOpencodeForIDE = %v, want %v", got, want)
			}
		})
	}
}
