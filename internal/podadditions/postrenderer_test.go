package podadditions

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"

	"github.com/vadimzharov/agenthive/charts"
)

func TestChartContractAndEmptyPassThrough(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			t.Run(agentType+"/"+mode, func(t *testing.T) {
				input := renderChart(t, agentType, mode, nil)
				output, err := NewPostRenderer("hive-test", "restricted", nil).Run(bytes.NewBuffer(input))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(input, output.Bytes()) {
					t.Fatal("empty additions changed rendered bytes")
				}
				objects := parseObjects(t, output.Bytes())
				markers := 0
				for _, object := range objects {
					isAgent := object.GetLabels()[roleLabel] == agentRole
					if isAgent {
						markers++
					}
					if object.GetKind() == "StatefulSet" || object.GetKind() == "Job" {
						if isAgent {
							assertWorkloadContract(t, object, mode)
						} else if object.GetName() != "" && object.GetLabels()[roleLabel] != "" {
							t.Errorf("unexpected workload role marker on %s/%s", object.GetKind(), object.GetName())
						}
					}
				}
				if markers != 1 {
					t.Fatalf("found %d marked workloads, want exactly one", markers)
				}
			})
		}
	}
}

func TestChartContractWithAllFeatures(t *testing.T) {
	// Render with buildkit, registry, browser, codeServer, k8sSandbox, and clone enabled
	// to prove non-agent workloads (buildkitd Deployment, registry Deployment, clone Job)
	// do NOT carry the agent marker, and the contract still holds.
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			t.Run(agentType+"/"+mode, func(t *testing.T) {
				extras := map[string]interface{}{
					"buildkit":   map[string]interface{}{"enabled": true, "namespace": "hive-build"},
					"registry":   map[string]interface{}{"enabled": true},
					"browser":    map[string]interface{}{"enabled": true},
					"codeServer": map[string]interface{}{"enabled": true},
					"k8sSandbox": map[string]interface{}{"enabled": true},
					"cloneRepo":  map[string]interface{}{"enabled": true, "repos": []interface{}{map[string]interface{}{"url": "git@example.com:repo.git"}}},
				}
				input := renderChart(t, agentType, mode, extras)
				output, err := NewPostRenderer("hive-test", "restricted", nil).Run(bytes.NewBuffer(input))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(input, output.Bytes()) {
					t.Fatal("empty additions changed rendered bytes with all features enabled")
				}
				objects := parseObjects(t, output.Bytes())
				markers := 0
				var markedKind, markedName string
				for _, object := range objects {
					kind := object.GetKind()
					name := object.GetName()
					isAgent := object.GetLabels()[roleLabel] == agentRole
					if isAgent {
						markers++
						markedKind = kind
						markedName = name
					}
					// Non-agent workloads must not have the role label
					if (kind == "Deployment" || kind == "StatefulSet" || kind == "Job") && object.GetName() != "" && object.GetLabels()[roleLabel] == agentRole {
						if kind != "StatefulSet" && kind != "Job" {
							t.Errorf("unexpected agent marker on %s/%s", kind, name)
						}
					}
				}
				if markers != 1 {
					t.Fatalf("found %d marked workloads, want exactly one", markers)
				}
				// Assert the marked object is the right workload type
				if mode == "persistent" && markedKind != "StatefulSet" {
					t.Fatalf("persistent mode: expected marked StatefulSet, got %s/%s", markedKind, markedName)
				}
				if mode == "task" && markedKind != "Job" {
					t.Fatalf("task mode: expected marked Job, got %s/%s", markedKind, markedName)
				}
			})
		}
	}
}

func TestInheritAgentContainerCopiesRenderedInputsAndKeepsIDEOverrides(t *testing.T) {
	input := renderChart(t, "claude", "persistent", map[string]interface{}{"sshSecretName": "test-ssh"})
	ide := corev1.Container{Name: "code-server", Image: "example/ide", Args: []string{"--bind-addr", "0.0.0.0:8080", "/workspace"}, Env: []corev1.EnvVar{{Name: "PASSWORD", Value: "ide-secret"}, {Name: "TZ", Value: "UTC"}}, Ports: []corev1.ContainerPort{{Name: "web", ContainerPort: 8080}}, Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Gi")}}, SecurityContext: restrictedSecurityContext(), ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt(8080)}}}, VolumeMounts: []corev1.VolumeMount{{Name: "code-server-data", MountPath: "/home/coder/.local/share/code-server"}}}
	add := Addition{Name: "code-server", PodAdditions: PodAdditions{InheritAgentContainer: true, AgentServiceAccountToken: true, Sidecars: []corev1.Container{ide}, Volumes: []corev1.Volume{{Name: "code-server-data", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}}}
	baseline := add
	baseline.InheritAgentContainer = false
	baseline.AgentServiceAccountToken = false
	baselineOutput, err := NewPostRenderer("hive-test", "restricted", []Addition{baseline}).Run(bytes.NewBuffer(input))
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range parseObjects(t, baselineOutput.Bytes()) {
		if obj.GetKind() == "StatefulSet" && obj.GetLabels()[roleLabel] == agentRole {
			var st appsv1.StatefulSet
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &st); err != nil {
				t.Fatal(err)
			}
			for _, c := range st.Spec.Template.Spec.Containers {
				if c.Name == "code-server" && !reflect.DeepEqual(c, ide) {
					t.Error("inheritance-off code-server container differs from the supplied sidecar")
				}
			}
		}
	}
	output, err := NewPostRenderer("hive-test", "restricted", []Addition{add}).Run(bytes.NewBuffer(input))
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range parseObjects(t, output.Bytes()) {
		if object.GetKind() != "StatefulSet" || object.GetLabels()[roleLabel] != agentRole {
			continue
		}
		var workload appsv1.StatefulSet
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, &workload); err != nil {
			t.Fatal(err)
		}
		var agent, sidecar *corev1.Container
		for i := range workload.Spec.Template.Spec.Containers {
			c := &workload.Spec.Template.Spec.Containers[i]
			if c.Name == "agent" {
				agent = c
			}
			if c.Name == "code-server" {
				sidecar = c
			}
		}
		if agent == nil || sidecar == nil {
			t.Fatalf("agent/sidecar missing: agent=%v sidecar=%v", agent != nil, sidecar != nil)
		}
		var agentSSH, ideSSH *corev1.VolumeMount
		for i := range agent.VolumeMounts {
			if agent.VolumeMounts[i].Name == "ssh-staging" {
				agentSSH = &agent.VolumeMounts[i]
			}
		}
		for i := range sidecar.VolumeMounts {
			if sidecar.VolumeMounts[i].Name == "ssh-staging" {
				ideSSH = &sidecar.VolumeMounts[i]
			}
		}
		if agentSSH == nil || ideSSH == nil {
			t.Fatal("staged SSH mount missing from agent or inherited IDE")
		}
		if ideSSH.MountPath != agentSSH.MountPath || ideSSH.SubPath != agentSSH.SubPath || !ideSSH.ReadOnly {
			t.Errorf("inherited SSH mount = %+v, want same path/subPath as agent and read-only", *ideSSH)
		}
		for _, name := range []string{"HOME", "AGENT_WORKDIR"} {
			if !hasEnv(sidecar.Env, name) {
				t.Errorf("inherited env %s missing", name)
			}
		}
		if got := envValue(sidecar.Env, "PASSWORD"); got != "ide-secret" {
			t.Errorf("PASSWORD = %q", got)
		}
		wantEnv := make([]corev1.EnvVar, 0, len(agent.Env)+1)
		ideEnvNames := map[string]bool{"PASSWORD": true, "TZ": true}
		for _, env := range agent.Env {
			if !ideEnvNames[env.Name] {
				wantEnv = append(wantEnv, env)
			}
		}
		wantEnv = append(wantEnv, ide.Env...)
		if !reflect.DeepEqual(sidecar.Env, wantEnv) {
			t.Errorf("IDE env does not equal agent env with explicit IDE overrides: got %d entries, want %d", len(sidecar.Env), len(wantEnv))
		}
		seenEnv := map[string]bool{}
		for _, env := range sidecar.Env {
			if seenEnv[env.Name] {
				t.Errorf("IDE env contains duplicate name %q", env.Name)
			}
			seenEnv[env.Name] = true
		}
		if !reflect.DeepEqual(sidecar.EnvFrom, agent.EnvFrom) {
			t.Error("IDE envFrom differs from rendered agent envFrom")
		}
		if len(sidecar.Ports) != 1 || sidecar.ReadinessProbe == nil || sidecar.Resources.Limits.Memory().String() != "1Gi" || sidecar.SecurityContext == nil || sidecar.SecurityContext.AllowPrivilegeEscalation == nil || *sidecar.SecurityContext.AllowPrivilegeEscalation {
			t.Error("IDE ports, probe, resources, or security context changed")
		}
		if len(sidecar.Args) == 0 || sidecar.Args[len(sidecar.Args)-1] != envValue(agent.Env, "AGENT_WORKDIR") {
			t.Errorf("IDE args = %v, want agent workdir", sidecar.Args)
		}
		if !hasMount(sidecar.VolumeMounts, "home") || !hasMount(sidecar.VolumeMounts, "config") || !hasMount(sidecar.VolumeMounts, "data") {
			t.Errorf("inherited mounts missing: %v", sidecar.VolumeMounts)
		}
		if !hasMount(sidecar.VolumeMounts, "code-server-data") {
			t.Error("IDE data volume missing")
		}
		if got, want := mountPath(sidecar.VolumeMounts, "code-server-data"), envValue(agent.Env, "HOME")+"/.local/share/code-server"; got != want {
			t.Errorf("code-server data mount path = %q, want %q", got, want)
		}
		for _, m := range agent.VolumeMounts {
			if !m.ReadOnly && m.Name != "home" && m.Name != "config" && m.Name != "data" {
				continue
			}
			if !reflect.DeepEqual(m, findMount(sidecar.VolumeMounts, m.Name, m.MountPath)) {
				t.Errorf("agent mount %s:%s was not copied exactly", m.Name, m.MountPath)
			}
		}
		if !hasMount(sidecar.VolumeMounts, saTokenVolumeName) {
			t.Error("authorized service-account token mount missing from inherited IDE")
		}
		return
	}
	t.Fatal("marked StatefulSet not found")
}

func hasEnv(env []corev1.EnvVar, name string) bool {
	for _, e := range env {
		if e.Name == name {
			return true
		}
	}
	return false
}
func envValue(env []corev1.EnvVar, name string) string {
	for _, e := range env {
		if e.Name == name {
			return e.Value
		}
	}
	return ""
}
func hasMount(mounts []corev1.VolumeMount, name string) bool {
	for _, m := range mounts {
		if m.Name == name {
			return true
		}
	}
	return false
}

func TestPostRendererRequiresExactlyOneMarkedWorkload(t *testing.T) {
	for _, count := range []int{0, 2} {
		t.Run(fmt.Sprintf("%d markers", count), func(t *testing.T) {
			var input bytes.Buffer
			for i := 0; i < count; i++ {
				if i > 0 {
					input.WriteString("---\n")
				}
				fmt.Fprintf(&input, "apiVersion: apps/v1\nkind: StatefulSet\nmetadata:\n  name: agent-%d\n  labels:\n    agenthive.io/role: agent\nspec:\n  selector:\n    matchLabels: {app: agent}\n  template:\n    metadata:\n      labels: {app: agent}\n    spec:\n      containers:\n      - name: agent\n        image: test\n", i)
			}
			_, err := NewPostRenderer("ns", "restricted", nil).Run(&input)
			if err == nil {
				t.Fatal("expected marker count error")
			}
			if count == 0 && !bytes.Contains([]byte(err.Error()), []byte("found 0")) {
				t.Fatalf("unexpected error: %v", err)
			}
			if count == 2 && !bytes.Contains([]byte(err.Error()), []byte("found 2")) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestPostRendererAppliesAdditionsAndForcesNamespace(t *testing.T) {
	input := renderChart(t, "opencode", "persistent", nil)
	cm := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]interface{}{"name": "extension-config", "namespace": "other"}, "data": map[string]interface{}{"config": "value"},
	}}
	add := Addition{Name: "sample", PodAdditions: PodAdditions{
		Env:            []corev1.EnvVar{{Name: "EXTENSION_MODE", Value: "enabled"}},
		InitContainers: []corev1.Container{{Name: "extension-init", Image: "busybox", Command: []string{"true"}, SecurityContext: restrictedSecurityContext(), VolumeMounts: []corev1.VolumeMount{{Name: "extension-data", MountPath: "/data"}, {Name: "workspace", MountPath: "/workspace"}}}},
		Sidecars:       []corev1.Container{{Name: "extension-sidecar", Image: "busybox", SecurityContext: restrictedSecurityContext(), VolumeMounts: []corev1.VolumeMount{{Name: "workspace", MountPath: "/workspace"}}}},
		Volumes:        []corev1.Volume{{Name: "extension-data", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}},
		AgentMounts:    []corev1.VolumeMount{{Name: "extension-data", MountPath: "/etc/extension", SubPath: "config"}},
		Objects:        []*unstructured.Unstructured{cm},
	}}
	second := Addition{Name: "second", PodAdditions: PodAdditions{Env: []corev1.EnvVar{{Name: "SECOND_EXTENSION", Value: "ordered"}}}}
	output, err := NewPostRenderer("hive-target", "restricted", []Addition{add, second}).Run(bytes.NewBuffer(input))
	if err != nil {
		t.Fatal(err)
	}
	objects := parseObjects(t, output.Bytes())
	for _, object := range objects {
		if object.GetKind() == "StatefulSet" && object.GetLabels()[roleLabel] == agentRole {
			var workload appsv1.StatefulSet
			decodeObject(t, object, &workload)
			pod := workload.Spec.Template.Spec
			agent := pod.Containers[0]
			if agent.Name != "agent" || agent.Env[len(agent.Env)-2].Name != "EXTENSION_MODE" || agent.Env[len(agent.Env)-1].Name != "SECOND_EXTENSION" {
				t.Fatalf("agent env not applied: %#v", agent)
			}
			if len(pod.InitContainers) == 0 || pod.InitContainers[len(pod.InitContainers)-1].Name != "extension-init" {
				t.Fatalf("init container not appended: %#v", pod.InitContainers)
			}
			if pod.Containers[len(pod.Containers)-1].Name != "extension-sidecar" {
				t.Fatalf("sidecar not appended: %#v", pod.Containers)
			}
			if pod.Volumes[len(pod.Volumes)-1].Name != "extension-data" {
				t.Fatal("volume was not appended")
			}
			foundMount := false
			for _, mount := range agent.VolumeMounts {
				if mount.Name == "extension-data" {
					foundMount = true
				}
			}
			if !foundMount {
				t.Fatal("agent mount was not appended")
			}
		}
		if object.GetName() == "extension-config" {
			if object.GetNamespace() != "hive-target" {
				t.Fatalf("object namespace = %q", object.GetNamespace())
			}
		}
	}
}

func TestPostRendererAddsPersistentClaimsForStatefulSetAndJob(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		t.Run(mode, func(t *testing.T) {
			input := renderChart(t, "opencode", mode, nil)
			claim := corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "extension-storage"}, Spec: corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resourceQuantity("1Gi")}}}}
			output, err := NewPostRenderer("hive-target", "restricted", []Addition{{Name: "storage", PodAdditions: PodAdditions{VolumeClaims: []corev1.PersistentVolumeClaim{claim}}}}).Run(bytes.NewBuffer(input))
			if err != nil {
				t.Fatal(err)
			}
			objects := parseObjects(t, output.Bytes())
			// Both StatefulSet and Job now get standalone PVC objects.
			found := false
			baseClaims := map[string]bool{}
			for _, object := range objects {
				if object.GetKind() == "PersistentVolumeClaim" {
					baseClaims[object.GetName()] = true
				}
				if object.GetKind() == "PersistentVolumeClaim" && object.GetName() == "extension-storage" {
					found = true
					if object.GetNamespace() != "hive-target" {
						t.Fatalf("PVC namespace = %q", object.GetNamespace())
					}
				}
			}
			if !found {
				t.Fatalf("%s mode: standalone PVC object was not appended", mode)
			}
			if mode == "persistent" {
				for _, name := range []string{"test-config", "test-data", "test-workspace", "extension-storage"} {
					if !baseClaims[name] {
						t.Errorf("persistent chart + extension PVCs missing %q", name)
					}
				}
				for _, object := range objects {
					if object.GetKind() == "StatefulSet" {
						spec, _ := object.Object["spec"].(map[string]interface{})
						if templates, ok := spec["volumeClaimTemplates"].([]interface{}); ok && len(templates) != 0 {
							t.Error("persistent chart retained StatefulSet volumeClaimTemplates")
						}
					}
				}
			}
		})
	}
}

func TestPostRendererPreservesExistingCapabilityClaimSize(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing string
		grow     bool
		wantSize string
	}{
		{name: "new claim uses definition", wantSize: "5Gi"},
		{name: "existing smaller claim keeps its size without an explicit size", existing: "2Gi", wantSize: "2Gi"},
		{name: "existing larger claim is not shrunk", existing: "8Gi", wantSize: "8Gi"},
		{name: "explicit size grows a smaller claim", existing: "2Gi", grow: true, wantSize: "5Gi"},
		{name: "explicit size never shrinks a larger claim", existing: "8Gi", grow: true, wantSize: "8Gi"},
		{name: "explicit size on a new claim", grow: true, wantSize: "5Gi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var objects []runtime.Object
			if tc.existing != "" {
				objects = append(objects, &corev1.PersistentVolumeClaim{
					ObjectMeta: metav1.ObjectMeta{Name: "extension-storage", Namespace: "hive-target"},
					Spec:       corev1.PersistentVolumeClaimSpec{Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resourceQuantity(tc.existing)}}},
				})
			}
			client := fake.NewSimpleClientset(objects...)
			claim := corev1.PersistentVolumeClaim{
				ObjectMeta: metav1.ObjectMeta{Name: "extension-storage", Annotations: map[string]string{}},
				Spec:       corev1.PersistentVolumeClaimSpec{Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resourceQuantity("5Gi")}}},
			}
			if tc.grow {
				claim.Annotations["agenthive.io/grow-existing"] = "true"
			}
			input := renderChart(t, "opencode", "persistent", nil)
			add := Addition{Name: "storage", PodAdditions: PodAdditions{VolumeClaims: []corev1.PersistentVolumeClaim{claim}}}
			output, err := NewPostRenderer("hive-target", "restricted", []Addition{add}, client).Run(bytes.NewBuffer(input))
			if err != nil {
				t.Fatal(err)
			}
			for _, object := range parseObjects(t, output.Bytes()) {
				if object.GetKind() != "PersistentVolumeClaim" || object.GetName() != "extension-storage" {
					continue
				}
				got, found, err := unstructured.NestedString(object.Object, "spec", "resources", "requests", "storage")
				if err != nil || !found {
					t.Fatalf("reading rendered storage request: found=%v err=%v", found, err)
				}
				if got != tc.wantSize {
					t.Errorf("rendered storage = %q, want %q", got, tc.wantSize)
				}
				return
			}
			t.Fatal("rendered capability PVC missing")
		})
	}
}

func TestAgentContainerAllowsOnlyAppendedEnvAndMounts(t *testing.T) {
	original := corev1.Container{Name: "agent", Image: "image", Env: []corev1.EnvVar{{Name: "A"}}, VolumeMounts: []corev1.VolumeMount{{Name: "workspace", MountPath: "/workspace"}}}
	appended := *original.DeepCopy()
	appended.Env = append(appended.Env, corev1.EnvVar{Name: "B"})
	appended.VolumeMounts = append(appended.VolumeMounts, corev1.VolumeMount{Name: "extension", MountPath: "/extension"})
	if err := validateAgentContainer(original, appended, 1, 1); err != nil {
		t.Fatalf("valid append rejected: %v", err)
	}
	reordered := *appended.DeepCopy()
	reordered.Env[0], reordered.Env[1] = reordered.Env[1], reordered.Env[0]
	if err := validateAgentContainer(original, reordered, 1, 1); err == nil {
		t.Fatal("reordered original env was accepted")
	}
	changed := *appended.DeepCopy()
	changed.Image = "changed"
	if err := validateAgentContainer(original, changed, 1, 1); err == nil {
		t.Fatal("changed image was accepted")
	}
}

func TestPostRendererRejectsConflictingNames(t *testing.T) {
	base := renderChart(t, "opencode", "persistent", nil)
	object := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]interface{}{"name": "shared"}}}
	additions := []Addition{
		{Name: "first", PodAdditions: PodAdditions{Env: []corev1.EnvVar{{Name: "FIRST"}}, Sidecars: []corev1.Container{{Name: "unique-one", Image: "busybox", SecurityContext: restrictedSecurityContext()}}, Volumes: []corev1.Volume{{Name: "unique-volume", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}, Objects: []*unstructured.Unstructured{object}}},
		{Name: "second", PodAdditions: PodAdditions{Env: []corev1.EnvVar{{Name: "SECOND"}}, Sidecars: []corev1.Container{{Name: "unique-two", Image: "busybox", SecurityContext: restrictedSecurityContext()}}, Volumes: []corev1.Volume{{Name: "unique-volume-two", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}, Objects: []*unstructured.Unstructured{object}}},
	}
	_, err := NewPostRenderer("ns", "restricted", additions).Run(bytes.NewBuffer(base))
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("extension \"second\" and extension \"first\" both define object")) {
		t.Fatalf("error = %v", err)
	}
}

func TestPostRendererValidation(t *testing.T) {
	base := renderChart(t, "opencode", "persistent", nil)
	tests := []struct {
		name string
		add  Addition
		want string
	}{
		{name: "duplicate env", add: Addition{Name: "x", PodAdditions: PodAdditions{Env: []corev1.EnvVar{{Name: "HOME", Value: "/tmp"}}}}, want: "extension \"x\" and the chart both define env HOME"},
		{name: "duplicate container", add: Addition{Name: "x", PodAdditions: PodAdditions{Sidecars: []corev1.Container{{Name: "agent", Image: "busybox"}}}}, want: "container agent"},
		{name: "unauthorized mount", add: Addition{Name: "x", PodAdditions: PodAdditions{Sidecars: []corev1.Container{{Name: "bad", Image: "busybox", VolumeMounts: []corev1.VolumeMount{{Name: "home", MountPath: "/home"}}}}}}, want: "mounts volume \"home\""},
		{name: "PSA", add: Addition{Name: "x", PodAdditions: PodAdditions{Sidecars: []corev1.Container{{Name: "bad", Image: "busybox", SecurityContext: &corev1.SecurityContext{Privileged: boolPointer(true)}}}}}, want: "violates restricted"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewPostRenderer("ns", "restricted", []Addition{tc.add}).Run(bytes.NewBuffer(base))
			if err == nil || !bytes.Contains([]byte(err.Error()), []byte(tc.want)) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestExtensionObjectKindAllowlist(t *testing.T) {
	base := renderChart(t, "opencode", "persistent", nil)
	tests := []struct {
		name string
		add  Addition
		want string
	}{
		{name: "disallowed RBAC", add: Addition{Name: "rbac", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding", "metadata": map[string]interface{}{"name": "bind"}}}}}}, want: "disallowed"},
		{name: "disallowed Role", add: Addition{Name: "role", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "Role", "metadata": map[string]interface{}{"name": "r"}}}}}}, want: "disallowed"},
		{name: "Service LoadBalancer rejected", add: Addition{Name: "svc", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "v1", "kind": "Service", "metadata": map[string]interface{}{"name": "s"}, "spec": map[string]interface{}{"type": "LoadBalancer"}}}}}}, want: "disallowed type \"LoadBalancer\""},
		{name: "Service NodePort rejected", add: Addition{Name: "svc", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "v1", "kind": "Service", "metadata": map[string]interface{}{"name": "s"}, "spec": map[string]interface{}{"type": "NodePort"}}}}}}, want: "disallowed type \"NodePort\""},
		{name: "Service ClusterIP allowed", add: Addition{Name: "svc", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "v1", "kind": "Service", "metadata": map[string]interface{}{"name": "s"}, "spec": map[string]interface{}{"type": "ClusterIP"}}}}}}, want: ""},
		{name: "Ingress allowed", add: Addition{Name: "ing", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": map[string]interface{}{"name": "i"}}}}}}, want: ""},
		{name: "HTTPRoute allowed", add: Addition{Name: "rt", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute", "metadata": map[string]interface{}{"name": "r"}}}}}}, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewPostRenderer("ns", "restricted", []Addition{tc.add}).Run(bytes.NewBuffer(base))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !bytes.Contains([]byte(err.Error()), []byte(tc.want)) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestExtensionCredentialIsolation(t *testing.T) {
	base := renderChart(t, "opencode", "persistent", nil)
	tests := []struct {
		name string
		add  Addition
		want string
	}{
		{name: "sidecar env secretKeyRef to chart Secret", add: Addition{Name: "x", PodAdditions: PodAdditions{Sidecars: []corev1.Container{{Name: "s", Image: "busybox", SecurityContext: restrictedSecurityContext(), Env: []corev1.EnvVar{{Name: "KEY", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{Key: "key", LocalObjectReference: corev1.LocalObjectReference{Name: "server-auth"}}}}}}}}}, want: "references Secret \"server-auth\""},
		{name: "sidecar env configMapKeyRef to chart ConfigMap", add: Addition{Name: "x", PodAdditions: PodAdditions{Sidecars: []corev1.Container{{Name: "s", Image: "busybox", SecurityContext: restrictedSecurityContext(), Env: []corev1.EnvVar{{Name: "K", ValueFrom: &corev1.EnvVarSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{Key: "k", LocalObjectReference: corev1.LocalObjectReference{Name: "agent-config"}}}}}}}}}, want: "references ConfigMap \"agent-config\""},
		{name: "sidecar envFrom SecretRef to chart Secret", add: Addition{Name: "x", PodAdditions: PodAdditions{Sidecars: []corev1.Container{{Name: "s", Image: "busybox", SecurityContext: restrictedSecurityContext(), EnvFrom: []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "env-secrets"}}}}}}}}, want: "envFrom references Secret \"env-secrets\""},
		{name: "sidecar envFrom ConfigMapRef to chart ConfigMap", add: Addition{Name: "x", PodAdditions: PodAdditions{Sidecars: []corev1.Container{{Name: "s", Image: "busybox", SecurityContext: restrictedSecurityContext(), EnvFrom: []corev1.EnvFromSource{{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "agent-config"}}}}}}}}, want: "envFrom references ConfigMap \"agent-config\""},
		{name: "own volume secret pointing at chart Secret", add: Addition{Name: "x", PodAdditions: PodAdditions{Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "server-auth"}}}}}}, want: "references Secret \"server-auth\""},
		{name: "own volume configMap pointing at chart ConfigMap", add: Addition{Name: "x", PodAdditions: PodAdditions{Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "agent-config"}}}}}}}, want: "references ConfigMap \"agent-config\""},
		{name: "projected volume with chart Secret", add: Addition{Name: "x", PodAdditions: PodAdditions{Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{Secret: &corev1.SecretProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "server-auth"}}}}}}}}}}, want: "projected Secret \"server-auth\""},
		{name: "projected volume with chart ConfigMap", add: Addition{Name: "x", PodAdditions: PodAdditions{Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "agent-config"}}}}}}}}}}, want: "projected ConfigMap \"agent-config\""},
		{name: "hostPath disallowed", add: Addition{Name: "x", PodAdditions: PodAdditions{Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/etc"}}}}}}, want: "disallowed volume source"},
		{name: "CSI disallowed", add: Addition{Name: "x", PodAdditions: PodAdditions{Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{CSI: &corev1.CSIVolumeSource{Driver: "ebs.csi.aws.com"}}}}}}, want: "disallowed volume source"},
		{name: "agent env secretKeyRef to chart Secret", add: Addition{Name: "x", PodAdditions: PodAdditions{Env: []corev1.EnvVar{{Name: "KEY", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{Key: "key", LocalObjectReference: corev1.LocalObjectReference{Name: "server-auth"}}}}}}}, want: "references Secret \"server-auth\""},
		// Positive cases: extension's own Secret and ConfigMap
		{name: "own Secret allowed in env", add: Addition{Name: "x", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]interface{}{"name": "my-secret"}}}}, Env: []corev1.EnvVar{{Name: "K", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{Key: "k", LocalObjectReference: corev1.LocalObjectReference{Name: "my-secret"}}}}}}}, want: ""},
		{name: "own ConfigMap allowed in env", add: Addition{Name: "x", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]interface{}{"name": "my-cm"}}}}, Env: []corev1.EnvVar{{Name: "K", ValueFrom: &corev1.EnvVarSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{Key: "k", LocalObjectReference: corev1.LocalObjectReference{Name: "my-cm"}}}}}}}, want: ""},
		{name: "own Secret allowed in volume", add: Addition{Name: "x", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]interface{}{"name": "my-secret"}}}}, Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "my-secret"}}}}}}, want: ""},
		{name: "own ConfigMap allowed in volume", add: Addition{Name: "x", PodAdditions: PodAdditions{Objects: []*unstructured.Unstructured{{Object: map[string]interface{}{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]interface{}{"name": "my-cm"}}}}, Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "my-cm"}}}}}}}, want: ""},
		{name: "own PVC allowed in volume", add: Addition{Name: "x", PodAdditions: PodAdditions{VolumeClaims: []corev1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Name: "my-pvc"}, Spec: corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resourceQuantity("1Gi")}}}}}, Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "my-pvc"}}}}}}, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewPostRenderer("ns", "restricted", []Addition{tc.add}).Run(bytes.NewBuffer(base))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !bytes.Contains([]byte(err.Error()), []byte(tc.want)) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func renderChart(t *testing.T, agentType, mode string, extras map[string]interface{}) []byte {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	baseValues := map[string]interface{}{
		"agentType":    agentType,
		"mode":         mode,
		"runtimeImage": map[string]interface{}{"repository": "example/runtime", "tag": "test"},
		"toolsImage":   map[string]interface{}{"repository": "example/tools", "tag": "test"},
		"toolbox":      map[string]interface{}{"enabled": false},
		"buildkit":     map[string]interface{}{"enabled": false, "namespace": "hive-build"},
	}
	for k, v := range extras {
		baseValues[k] = v
	}
	values, err := chartutil.ToRenderValues(chart, baseValues, chartutil.ReleaseOptions{Name: "test", Namespace: "hive-test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(rendered))
	for key := range rendered {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var output bytes.Buffer
	for _, key := range keys {
		manifest := bytes.TrimSpace([]byte(rendered[key]))
		if len(manifest) == 0 {
			continue
		}
		if output.Len() > 0 {
			output.WriteString("---\n")
		}
		output.Write(manifest)
		output.WriteByte('\n')
	}
	return output.Bytes()
}

func parseObjects(t *testing.T, stream []byte) []*unstructured.Unstructured {
	t.Helper()
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(stream)))
	var objects []*unstructured.Unstructured
	for {
		doc, err := reader.Read()
		if err != nil {
			break
		}
		jsonDoc, err := yaml.YAMLToJSON(doc)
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

func assertWorkloadContract(t *testing.T, object *unstructured.Unstructured, mode string) {
	t.Helper()
	if mode == "persistent" {
		var workload appsv1.StatefulSet
		decodeObject(t, object, &workload)
		if len(workload.Spec.Template.Spec.Containers) == 0 || workload.Spec.Template.Spec.Containers[0].Name != "agent" {
			t.Fatalf("StatefulSet has no first agent container")
		}
		if workload.Spec.Template.Annotations["kubectl.kubernetes.io/default-container"] != "agent" {
			t.Fatalf("StatefulSet default-container annotation missing: %#v", workload.Spec.Template.Annotations)
		}
		return
	}
	var workload batchv1.Job
	decodeObject(t, object, &workload)
	if len(workload.Spec.Template.Spec.Containers) == 0 || workload.Spec.Template.Spec.Containers[0].Name != "agent" {
		t.Fatalf("Job has no first agent container")
	}
	if workload.Spec.Template.Annotations["kubectl.kubernetes.io/default-container"] != "agent" {
		t.Fatalf("Job default-container annotation missing: %#v", workload.Spec.Template.Annotations)
	}
}

func decodeObject(t *testing.T, object *unstructured.Unstructured, target interface{}) {
	t.Helper()
	data, err := json.Marshal(object.Object)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatal(err)
	}
}

func boolPointer(value bool) *bool { return &value }

func restrictedSecurityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{RunAsNonRoot: boolPointer(true), AllowPrivilegeEscalation: boolPointer(false), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
}

func resourceQuantity(value string) resource.Quantity { return resource.MustParse(value) }

func TestVolumeAllowlist(t *testing.T) {
	base := renderChart(t, "opencode", "persistent", nil)
	tests := []struct {
		name string
		add  Addition
		want string
	}{
		{name: "projected serviceAccountToken rejected", add: Addition{Name: "x", PodAdditions: PodAdditions{Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token"}}}}}}}}}, want: "not allowed"},
		{name: "ephemeral volume rejected", add: Addition{Name: "x", PodAdditions: PodAdditions{Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{Ephemeral: &corev1.EphemeralVolumeSource{}}}}}}, want: "disallowed volume source"},
		{name: "image volume rejected", add: Addition{Name: "x", PodAdditions: PodAdditions{Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: "latest"}}}}}}, want: "disallowed volume source"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewPostRenderer("ns", "restricted", []Addition{tc.add}).Run(bytes.NewBuffer(base))
			if err == nil || !bytes.Contains([]byte(err.Error()), []byte(tc.want)) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestServiceAccountToken(t *testing.T) {
	base := renderChart(t, "opencode", "persistent", nil)

	t.Run("token volume and mount added on agent only", func(t *testing.T) {
		output, err := NewPostRenderer("hive-test", "restricted", []Addition{{
			Name:         "sandbox",
			PodAdditions: PodAdditions{AgentServiceAccountToken: true},
		}}).Run(bytes.NewBuffer(base))
		if err != nil {
			t.Fatal(err)
		}
		objects := parseObjects(t, output.Bytes())
		for _, object := range objects {
			if object.GetKind() == "StatefulSet" && object.GetLabels()[roleLabel] == agentRole {
				var ss appsv1.StatefulSet
				decodeObject(t, object, &ss)
				pod := ss.Spec.Template.Spec
				// Volume exists.
				foundVol := false
				for _, v := range pod.Volumes {
					if v.Name == saTokenVolumeName {
						foundVol = true
						if v.VolumeSource.Projected == nil {
							t.Fatal("expected projected volume")
						}
						sources := v.VolumeSource.Projected.Sources
						if len(sources) != 3 {
							t.Fatalf("expected 3 projected sources, got %d", len(sources))
						}
						// Check serviceAccountToken source has no audience.
						if sources[0].ServiceAccountToken == nil {
							t.Fatal("expected serviceAccountToken source")
						}
						if sources[0].ServiceAccountToken.Audience != "" {
							t.Fatalf("expected empty audience, got %q", sources[0].ServiceAccountToken.Audience)
						}
						// Check kube-root-ca.crt configmap source.
						if sources[1].ConfigMap == nil || sources[1].ConfigMap.Name != "kube-root-ca.crt" {
							t.Fatal("expected kube-root-ca.crt configmap source")
						}
						// Check downwardAPI source.
						if sources[2].DownwardAPI == nil {
							t.Fatal("expected downwardAPI source")
						}
					}
				}
				if !foundVol {
					t.Fatal("agent-sa-token volume not found")
				}
				// Agent container has the mount, read-only.
				agent := pod.Containers[0]
				foundMount := false
				for _, m := range agent.VolumeMounts {
					if m.Name == saTokenVolumeName {
						foundMount = true
						if m.MountPath != saTokenMountPath {
							t.Fatalf("mount path = %q, want %q", m.MountPath, saTokenMountPath)
						}
						if !m.ReadOnly {
							t.Fatal("token mount must be read-only")
						}
					}
				}
				if !foundMount {
					t.Fatal("agent container missing token mount")
				}
				// Sidecars do NOT have the mount.
				for i, c := range pod.Containers {
					if c.Name == "agent" {
						continue
					}
					for _, m := range c.VolumeMounts {
						if m.Name == saTokenVolumeName {
							t.Fatalf("sidecar %q (index %d) must not have token mount", c.Name, i)
						}
					}
				}
			}
		}
	})

	t.Run("sidecar mounting agent-sa-token is rejected", func(t *testing.T) {
		add := Addition{
			Name: "bad",
			PodAdditions: PodAdditions{
				Sidecars: []corev1.Container{{
					Name:            "sidecar",
					Image:           "busybox",
					SecurityContext: restrictedSecurityContext(),
					VolumeMounts:    []corev1.VolumeMount{{Name: saTokenVolumeName, MountPath: "/token"}},
				}},
			},
		}
		_, err := NewPostRenderer("ns", "restricted", []Addition{add}).Run(bytes.NewBuffer(base))
		if err == nil || !bytes.Contains([]byte(err.Error()), []byte("must not mount")) {
			t.Fatalf("error = %v, want 'must not mount'", err)
		}
	})

	t.Run("existing agent-sa-token volume is an error", func(t *testing.T) {
		add := Addition{
			Name: "sandbox",
			PodAdditions: PodAdditions{
				Volumes: []corev1.Volume{{
					Name:         saTokenVolumeName,
					VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
				}},
				AgentServiceAccountToken: true,
			},
		}
		_, err := NewPostRenderer("ns", "restricted", []Addition{add}).Run(bytes.NewBuffer(base))
		if err == nil || !bytes.Contains([]byte(err.Error()), []byte("already exists")) {
			t.Fatalf("error = %v, want 'already exists'", err)
		}
	})

	t.Run("no extension requesting token means no volume", func(t *testing.T) {
		add := Addition{
			Name: "other",
			PodAdditions: PodAdditions{
				Env: []corev1.EnvVar{{Name: "FOO", Value: "bar"}},
			},
		}
		output, err := NewPostRenderer("ns", "restricted", []Addition{add}).Run(bytes.NewBuffer(base))
		if err != nil {
			t.Fatal(err)
		}
		objects := parseObjects(t, output.Bytes())
		for _, object := range objects {
			if object.GetKind() == "StatefulSet" && object.GetLabels()[roleLabel] == agentRole {
				var ss appsv1.StatefulSet
				decodeObject(t, object, &ss)
				for _, v := range ss.Spec.Template.Spec.Volumes {
					if v.Name == saTokenVolumeName {
						t.Fatal("token volume should not exist when no extension requests it")
					}
				}
			}
		}
	})
}

func TestProjectedOwnSecretPlusDownwardAPI(t *testing.T) {
	base := renderChart(t, "opencode", "persistent", nil)
	cm := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1", "kind": "Secret",
		"metadata": map[string]interface{}{"name": "my-secret"},
	}}
	downward := corev1.VolumeProjection{
		DownwardAPI: &corev1.DownwardAPIProjection{
			Items: []corev1.DownwardAPIVolumeFile{
				{Path: "labels", FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.labels"}},
			},
		},
	}
	secret := corev1.VolumeProjection{
		Secret: &corev1.SecretProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "my-secret"}},
	}
	add := Addition{
		Name: "x",
		PodAdditions: PodAdditions{
			Objects: []*unstructured.Unstructured{cm},
			Volumes: []corev1.Volume{{Name: "v", VolumeSource: corev1.VolumeSource{
				Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{secret, downward}},
			}}},
		},
	}
	_, err := NewPostRenderer("ns", "restricted", []Addition{add}).Run(bytes.NewBuffer(base))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestStandalonePVCForStatefulSet verifies that extension VolumeClaims
// produce standalone PVC objects (not volumeClaimTemplates) for StatefulSet.
func TestStandalonePVCForStatefulSet(t *testing.T) {
	input := renderChart(t, "opencode", "persistent", nil)
	// Use a claim name that doesn't conflict with the chart's
	// volumeClaimTemplates (config, data, workspace).
	claim := corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "extension-storage"}, Spec: corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resourceQuantity("5Gi")}}}}
	output, err := NewPostRenderer("hive-test", "restricted", []Addition{{Name: "ext", PodAdditions: PodAdditions{VolumeClaims: []corev1.PersistentVolumeClaim{claim}}}}).Run(bytes.NewBuffer(input))
	if err != nil {
		t.Fatal(err)
	}
	objects := parseObjects(t, output.Bytes())
	// Verify standalone PVC exists.
	foundPVC := false
	for _, object := range objects {
		if object.GetKind() == "PersistentVolumeClaim" && object.GetName() == "extension-storage" {
			foundPVC = true
			if object.GetNamespace() != "hive-test" {
				t.Fatalf("PVC namespace = %q", object.GetNamespace())
			}
		}
	}
	if !foundPVC {
		t.Fatal("standalone PVC not found")
	}
	// Verify no volumeClaimTemplate was added to the StatefulSet.
	for _, object := range objects {
		if object.GetKind() == "StatefulSet" && object.GetLabels()[roleLabel] == agentRole {
			var workload appsv1.StatefulSet
			decodeObject(t, object, &workload)
			for _, tmpl := range workload.Spec.VolumeClaimTemplates {
				if tmpl.Name == "extension-storage" {
					t.Fatal("volumeClaimTemplate 'extension-storage' should not exist (must be standalone PVC)")
				}
			}
		}
	}
}

// TestPVCWithMountNameRemap verifies that the post-renderer creates a
// volume with the remapped name (<id>-<claimName>) and that the sidecar
// mount references the remapped name.
func TestPVCWithMountNameRemap(t *testing.T) {
	input := renderChart(t, "opencode", "persistent", nil)
	// Use a claim name that doesn't conflict with the chart's
	// volumeClaimTemplates (config, data, workspace).
	claim := corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "storage"}, Spec: corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resourceQuantity("1Gi")}}}}
	// The mount name is already remapped to "myext-storage" by the template
	// layer (capabilityrender/template.go). The post-renderer creates the
	// volume with the same remapped name.
	add := Addition{
		Name: "myext",
		PodAdditions: PodAdditions{
			VolumeClaims: []corev1.PersistentVolumeClaim{claim},
			Sidecars: []corev1.Container{
				{Name: "worker", Image: "busybox", SecurityContext: restrictedSecurityContext(),
					VolumeMounts: []corev1.VolumeMount{{Name: "myext-storage", MountPath: "/mnt/data"}}},
			},
		},
	}
	output, err := NewPostRenderer("hive-test", "restricted", []Addition{add}).Run(bytes.NewBuffer(input))
	if err != nil {
		t.Fatal(err)
	}
	objects := parseObjects(t, output.Bytes())
	for _, object := range objects {
		if object.GetKind() == "StatefulSet" && object.GetLabels()[roleLabel] == agentRole {
			var workload appsv1.StatefulSet
			decodeObject(t, object, &workload)
			// The sidecar should have the remapped mount name.
			sidecar := workload.Spec.Template.Spec.Containers[len(workload.Spec.Template.Spec.Containers)-1]
			if sidecar.Name != "worker" {
				t.Fatalf("sidecar name = %q", sidecar.Name)
			}
			if len(sidecar.VolumeMounts) == 0 || sidecar.VolumeMounts[0].Name != "myext-storage" {
				t.Fatalf("sidecar volume mount name = %q, want myext-storage", sidecar.VolumeMounts[0].Name)
			}
			// The volume should also be named "myext-storage".
			foundVol := false
			for _, vol := range workload.Spec.Template.Spec.Volumes {
				if vol.Name == "myext-storage" {
					foundVol = true
				}
			}
			if !foundVol {
				t.Fatal("volume 'myext-storage' not found in pod spec")
			}
		}
	}
}

// TestPostRendererTypedSliceParentRefs verifies that when an extension
// object contains a typed []map[string]interface{} for parentRefs (what
// the old code produced before the fix), the JSON round-trip in
// deepCopyObject handles it correctly instead of panicking.
func TestPostRendererTypedSliceParentRefs(t *testing.T) {
	base := renderChart(t, "opencode", "persistent", nil)

	// Build an HTTPRoute with a typed []map[string]interface{} for parentRefs.
	// This is what the old code produced before the fix, and would cause
	// DeepCopy (runtime.DeepCopyJSONValue) to panic.
	typedRefs := []map[string]interface{}{
		{"name": "gw", "namespace": "gw-ns"},
	}
	obj := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]interface{}{
			"name":      "route-typed-refs",
			"namespace": "other",
		},
		"spec": map[string]interface{}{
			"parentRefs": typedRefs,
			"hostnames":  []interface{}{"test.example.com"},
			"rules": []interface{}{
				map[string]interface{}{
					"backendRefs": []interface{}{
						map[string]interface{}{"name": "svc", "port": int64(80)},
					},
				},
			},
		},
	}}

	// Verify that the old DeepCopy would panic.
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		_ = obj.DeepCopy()
	}()
	if !panicked {
		t.Log("DeepCopy did not panic; the underlying k8s lib may have changed behavior")
	}

	add := Addition{
		Name: "typed-refs",
		PodAdditions: PodAdditions{
			Objects: []*unstructured.Unstructured{obj},
		},
	}

	// The post-renderer should NOT panic regardless, since it uses a JSON
	// round-trip instead of DeepCopy.
	output, err := NewPostRenderer("hive-target", "restricted", []Addition{add}).Run(bytes.NewBuffer(base))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify the HTTPRoute is in the output.
	objects := parseObjects(t, output.Bytes())
	for _, o := range objects {
		if o.GetKind() == "HTTPRoute" && o.GetName() == "route-typed-refs" {
			if o.GetNamespace() != "hive-target" {
				t.Fatalf("HTTPRoute namespace = %q, want hive-target", o.GetNamespace())
			}
			return
		}
	}
	t.Fatal("HTTPRoute 'route-typed-refs' not found in output")
}

// TestPostRendererJSONCompatibleHTTPRoute verifies that an HTTPRoute with
// JSON-compatible parentRefs ([]interface{} with map[string]interface{}
// elements) passes through the post-renderer without error.
func TestPostRendererJSONCompatibleHTTPRoute(t *testing.T) {
	base := renderChart(t, "opencode", "persistent", nil)

	obj := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]interface{}{
			"name":      "good-route",
			"namespace": "other",
		},
		"spec": map[string]interface{}{
			"parentRefs": []interface{}{
				map[string]interface{}{"name": "gw", "namespace": "gw-ns", "sectionName": "https"},
			},
			"hostnames": []interface{}{"test.example.com"},
			"rules": []interface{}{
				map[string]interface{}{
					"backendRefs": []interface{}{
						map[string]interface{}{"name": "svc", "port": int64(80)},
					},
				},
			},
		},
	}}

	add := Addition{
		Name: "good-ext",
		PodAdditions: PodAdditions{
			Objects: []*unstructured.Unstructured{obj},
		},
	}

	output, err := NewPostRenderer("hive-target", "restricted", []Addition{add}).Run(bytes.NewBuffer(base))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify the HTTPRoute is in the output with the correct namespace.
	objects := parseObjects(t, output.Bytes())
	for _, o := range objects {
		if o.GetKind() == "HTTPRoute" && o.GetName() == "good-route" {
			if o.GetNamespace() != "hive-target" {
				t.Fatalf("HTTPRoute namespace = %q, want hive-target", o.GetNamespace())
			}
			return
		}
	}
	t.Fatal("HTTPRoute 'good-route' not found in output")
}

func mountPath(mounts []corev1.VolumeMount, name string) string {
	for _, m := range mounts {
		if m.Name == name {
			return m.MountPath
		}
	}
	return ""
}
func findMount(mounts []corev1.VolumeMount, name, path string) corev1.VolumeMount {
	for _, m := range mounts {
		if m.Name == name && m.MountPath == path {
			return m
		}
	}
	return corev1.VolumeMount{}
}

func TestReplaceCodeServerWorkspaceArgOnlyReplacesDefault(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{name: "default", args: []string{"--bind-addr", "0.0.0.0:8080", "/workspace"}, want: []string{"--bind-addr", "0.0.0.0:8080", "/agent/work"}},
		{name: "custom", args: []string{"--user-data-dir", "/custom/data", "/custom/work"}, want: []string{"--user-data-dir", "/custom/data", "/custom/work"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := replaceCodeServerWorkspaceArg(tc.args, "/agent/work")
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("args = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestInheritedIDEGetsAPIKeyFileNotEnv: with AgentHive access, the inherited
// code-server IDE gets the agent's read-only key file mount and, like the
// agent since #1187, no AGENTHIVE_API_KEY variable.
func TestInheritedIDEGetsAPIKeyFileNotEnv(t *testing.T) {
	input := renderChart(t, "claude", "persistent", map[string]interface{}{"agenthiveAccess": map[string]interface{}{
		"enabled": true, "apiURL": "https://agenthive.example.svc", "secretName": "agenthive-access", "maxChildren": 1,
	}})
	ide := corev1.Container{Name: "code-server", Image: "example/ide", SecurityContext: restrictedSecurityContext()}
	add := Addition{Name: "code-server", PodAdditions: PodAdditions{InheritAgentContainer: true, Sidecars: []corev1.Container{ide}}}
	output, err := NewPostRenderer("hive-test", "restricted", []Addition{add}).Run(bytes.NewBuffer(input))
	if err != nil {
		t.Fatal(err)
	}
	checked := false
	for _, object := range parseObjects(t, output.Bytes()) {
		if object.GetKind() != "StatefulSet" || object.GetLabels()[roleLabel] != agentRole {
			continue
		}
		var workload appsv1.StatefulSet
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, &workload); err != nil {
			t.Fatal(err)
		}
		for _, c := range workload.Spec.Template.Spec.Containers {
			if c.Name != "agent" && c.Name != "code-server" {
				continue
			}
			if hasEnv(c.Env, "AGENTHIVE_API_KEY") {
				t.Errorf("%s has AGENTHIVE_API_KEY", c.Name)
			}
			mounted := false
			for _, m := range c.VolumeMounts {
				mounted = mounted || (m.Name == "agenthive-access-key" && m.MountPath == "/etc/agenthive/access" && m.ReadOnly)
			}
			if !mounted {
				t.Errorf("%s lacks the read-only key file mount", c.Name)
			}
			checked = checked || c.Name == "code-server"
		}
	}
	if !checked {
		t.Fatal("inherited code-server container not found")
	}
}

func TestApplyEgressProxyEnvForcesValuesAcrossAgentPod(t *testing.T) {
	spec := &corev1.PodSpec{
		InitContainers: []corev1.Container{{Name: "init", Env: []corev1.EnvVar{{Name: "HTTPS_PROXY", Value: "wrong"}}}},
		Containers: []corev1.Container{
			{Name: "agent", Env: []corev1.EnvVar{{Name: "HTTP_PROXY", Value: "http://proxy:3128"}, {Name: "HTTPS_PROXY", Value: "http://proxy:3128"}, {Name: "NO_PROXY", Value: ".svc"}, {Name: "http_proxy", Value: "http://proxy:3128"}, {Name: "https_proxy", Value: "http://proxy:3128"}, {Name: "no_proxy", Value: ".svc"}, {Name: "NODE_USE_ENV_PROXY", Value: "1"}}},
			{Name: "extension", Env: []corev1.EnvVar{{Name: "HTTP_PROXY", Value: "wrong"}, {Name: "EXTRA", Value: "kept"}}},
		},
	}
	applyEgressProxyEnv(spec, 0, []corev1.EnvVar{{Name: "HTTP_PROXY", Value: "http://proxy:3128"}, {Name: "HTTPS_PROXY", Value: "http://proxy:3128"}, {Name: "NO_PROXY", Value: ".svc"}, {Name: "http_proxy", Value: "http://proxy:3128"}, {Name: "https_proxy", Value: "http://proxy:3128"}, {Name: "no_proxy", Value: ".svc"}, {Name: "NODE_USE_ENV_PROXY", Value: "1"}})
	for _, container := range append(spec.InitContainers, spec.Containers...) {
		got := map[string]string{}
		for _, item := range container.Env {
			got[item.Name] = item.Value
		}
		for _, name := range egressProxyEnvNames {
			if got[name] == "" || got[name] == "wrong" {
				t.Errorf("%s missing forced %s", container.Name, name)
			}
		}
		if container.Name == "extension" && got["EXTRA"] != "kept" {
			t.Error("unrelated extension env was not preserved")
		}
	}
}
