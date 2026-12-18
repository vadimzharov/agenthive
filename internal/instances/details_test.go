package instances

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func newDetailsTestProvisioner(t *testing.T) (*Provisioner, *fake.Clientset) {
	t.Helper()
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), storeTestNS)
	settings := NewAgentSettingsStore(client, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	return &Provisioner{k8s: client, store: store, agentSettings: settings, cfg: DefaultConfig()}, client
}

func TestDetailsIncludesBuildNamespacePods(t *testing.T) {
	p, client := newDetailsTestProvisioner(t)
	ctx := context.Background()
	ns := "hive-bcdfghjklmnp"
	buildNS := ns + "-build"
	spec := StoredSpec{Name: "test", ID: "bcdfghjklmnp", Namespace: ns, AgentType: AgentOpenCode, BuildkitEnabled: true}
	createTestCR(t, p, spec, 1, "req-1")

	// Create namespaces so the helper can discover them.
	for _, n := range []string{ns, buildNS} {
		if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	// Agent pod in main namespace.
	agentPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: spec.podName(), Namespace: ns},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	if _, err := client.CoreV1().Pods(ns).Create(ctx, agentPod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Buildkitd pod in build namespace, CrashLoopBackOff.
	exitCode := int32(1)
	buildPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "buildkitd-0", Namespace: buildNS},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{
				{
					Name:         "buildkitd",
					RestartCount: 3,
					State: corev1.ContainerState{
						Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"},
					},
					LastTerminationState: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{
							ExitCode: exitCode,
							Reason:   "OOMKilled",
						},
					},
				},
			},
		},
	}
	if _, err := client.CoreV1().Pods(buildNS).Create(ctx, buildPod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	details, err := p.Details(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Should have 2 pods.
	if len(details.Pods) != 2 {
		t.Fatalf("got %d pods, want 2", len(details.Pods))
	}

	// Agent pod first (workload=true).
	if !details.Pods[0].Workload {
		t.Error("first pod should be workload")
	}
	if details.Pods[0].Namespace != ns {
		t.Errorf("agent pod namespace = %q, want %q", details.Pods[0].Namespace, ns)
	}

	// Buildkitd pod second.
	if details.Pods[1].Workload {
		t.Error("buildkitd pod should not be workload")
	}
	if details.Pods[1].Namespace != buildNS {
		t.Errorf("buildkitd pod namespace = %q, want %q", details.Pods[1].Namespace, buildNS)
	}
	if details.Pods[1].Containers[0].State != "waiting" {
		t.Errorf("buildkitd container state = %q, want waiting", details.Pods[1].Containers[0].State)
	}
	if details.Pods[1].Containers[0].LastExitCode == nil || *details.Pods[1].Containers[0].LastExitCode != exitCode {
		t.Errorf("buildkitd last exit code = %v, want %d", details.Pods[1].Containers[0].LastExitCode, exitCode)
	}
}

func TestDetailsExcludesSandboxPods(t *testing.T) {
	p, client := newDetailsTestProvisioner(t)
	ctx := context.Background()
	ns := "hive-bcdfghjklmnp"
	sandboxNS := ns + "-sandbox"
	spec := StoredSpec{Name: "test", ID: "bcdfghjklmnp", Namespace: ns, AgentType: AgentOpenCode, K8sSandboxEnabled: true, K8sSandboxNamespace: sandboxNS}
	createTestCR(t, p, spec, 1, "req-1")

	// Create namespaces.
	for _, n := range []string{ns, sandboxNS} {
		if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	// Agent pod.
	agentPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: spec.podName(), Namespace: ns},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	if _, err := client.CoreV1().Pods(ns).Create(ctx, agentPod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Pod in sandbox namespace (should NOT appear in pods).
	sandboxPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox-pod", Namespace: sandboxNS},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	if _, err := client.CoreV1().Pods(sandboxNS).Create(ctx, sandboxPod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	details, err := p.Details(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Should only have 1 pod (agent's own).
	if len(details.Pods) != 1 {
		t.Fatalf("got %d pods, want 1 (sandbox pod excluded)", len(details.Pods))
	}
	if details.Pods[0].Name != spec.podName() {
		t.Errorf("pod name = %q, want %q", details.Pods[0].Name, spec.podName())
	}

	// But events from sandbox should be included.
	sandboxEvent := &corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Name: "event-1", Namespace: sandboxNS},
		InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "sandbox-pod"},
		Type:           corev1.EventTypeWarning,
		Reason:         "FailedMount",
		Message:        "mount failed",
	}
	if _, err := client.CoreV1().Events(sandboxNS).Create(ctx, sandboxEvent, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	details, err = p.Details(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range details.Events {
		if e.Namespace == sandboxNS && e.Reason == "FailedMount" {
			found = true
			break
		}
	}
	if !found {
		t.Error("sandbox event not found in details.Events")
	}
}

func TestDetailsMissingBuildNamespaceNoError(t *testing.T) {
	p, client := newDetailsTestProvisioner(t)
	ctx := context.Background()
	ns := "hive-bcdfghjklmnp"
	spec := StoredSpec{Name: "test", ID: "bcdfghjklmnp", Namespace: ns, AgentType: AgentOpenCode, BuildkitEnabled: true}
	createTestCR(t, p, spec, 1, "req-1")

	// Only create the agent namespace, not the build namespace.
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	details, err := p.Details(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Should have no errors (missing namespace is skipped quietly).
	if len(details.Errors) > 0 {
		t.Errorf("got errors: %v", details.Errors)
	}
}

func TestDetailsVolumesIncludeNamespace(t *testing.T) {
	p, client := newDetailsTestProvisioner(t)
	ctx := context.Background()
	ns := "hive-bcdfghjklmnp"
	buildNS := ns + "-build"
	spec := StoredSpec{Name: "test", ID: "bcdfghjklmnp", Namespace: ns, AgentType: AgentOpenCode, BuildkitEnabled: true}
	createTestCR(t, p, spec, 1, "req-1")

	for _, n := range []string{ns, buildNS} {
		if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	// PVC in agent namespace.
	agentPVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: ns},
		Status: corev1.PersistentVolumeClaimStatus{
			Phase: corev1.ClaimBound,
			Capacity: corev1.ResourceList{
				corev1.ResourceStorage: resource.MustParse("1Gi"),
			},
		},
	}
	if _, err := client.CoreV1().PersistentVolumeClaims(ns).Create(ctx, agentPVC, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// PVC in build namespace (buildkitd cache).
	buildPVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "buildkitd-cache", Namespace: buildNS},
		Status: corev1.PersistentVolumeClaimStatus{
			Phase: corev1.ClaimBound,
			Capacity: corev1.ResourceList{
				corev1.ResourceStorage: resource.MustParse("10Gi"),
			},
		},
	}
	if _, err := client.CoreV1().PersistentVolumeClaims(buildNS).Create(ctx, buildPVC, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	details, err := p.Details(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}

	if len(details.Volumes) != 2 {
		t.Fatalf("got %d volumes, want 2", len(details.Volumes))
	}

	// Agent namespace volumes first (sorted by namespace then name).
	if details.Volumes[0].Namespace != ns || details.Volumes[0].Name != "data" {
		t.Errorf("first volume = %s/%s, want %s/data", details.Volumes[0].Namespace, details.Volumes[0].Name, ns)
	}
	if details.Volumes[1].Namespace != buildNS || details.Volumes[1].Name != "buildkitd-cache" {
		t.Errorf("second volume = %s/%s, want %s/buildkitd-cache", details.Volumes[1].Namespace, details.Volumes[1].Name, buildNS)
	}
}

func TestDetailsPodOrder(t *testing.T) {
	p, client := newDetailsTestProvisioner(t)
	ctx := context.Background()
	ns := "hive-bcdfghjklmnp"
	buildNS := ns + "-build"
	spec := StoredSpec{Name: "test", ID: "bcdfghjklmnp", Namespace: ns, AgentType: AgentOpenCode, BuildkitEnabled: true}
	createTestCR(t, p, spec, 1, "req-1")

	for _, n := range []string{ns, buildNS} {
		if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	// Agent pod.
	agentPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: spec.podName(), Namespace: ns},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	if _, err := client.CoreV1().Pods(ns).Create(ctx, agentPod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Another pod in agent namespace (e.g. clone job).
	clonePod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "clone-job-abc", Namespace: ns},
		Status:     corev1.PodStatus{Phase: corev1.PodSucceeded},
	}
	if _, err := client.CoreV1().Pods(ns).Create(ctx, clonePod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Buildkitd pod.
	buildPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "buildkitd-0", Namespace: buildNS},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	if _, err := client.CoreV1().Pods(buildNS).Create(ctx, buildPod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	details, err := p.Details(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Order: agent pod (workload) first, then clone pod (same ns, sorted by name),
	// then buildkitd pod (different ns).
	if len(details.Pods) != 3 {
		t.Fatalf("got %d pods, want 3", len(details.Pods))
	}
	if details.Pods[0].Name != spec.podName() || !details.Pods[0].Workload {
		t.Errorf("first pod = %s (workload=%v), want %s (workload=true)", details.Pods[0].Name, details.Pods[0].Workload, spec.podName())
	}
	if details.Pods[1].Name != "clone-job-abc" || details.Pods[1].Namespace != ns {
		t.Errorf("second pod = %s/%s, want clone-job-abc/%s", details.Pods[1].Name, details.Pods[1].Namespace, ns)
	}
	if details.Pods[2].Name != "buildkitd-0" || details.Pods[2].Namespace != buildNS {
		t.Errorf("third pod = %s/%s, want buildkitd-0/%s", details.Pods[2].Name, details.Pods[2].Namespace, buildNS)
	}
}
