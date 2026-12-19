package instances

import (
	"context"
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"
)

func TestEphemeralWorkspaceNoPVCRendered(t *testing.T) {
	values := baseValues()
	values["mode"] = "task"
	values["workspaceVolume"] = "ephemeral"
	values["task"] = map[string]interface{}{"run": 1}
	values["persistence"] = map[string]interface{}{
		"workspace": map[string]interface{}{"size": "10Gi"},
	}
	rendered := renderInstanceChart(t, values)

	// workspace-pvc.yaml must NOT render a PVC for ephemeral workspace.
	for name, body := range rendered {
		if strings.Contains(name, "workspace-pvc.yaml") && strings.Contains(body, "kind: PersistentVolumeClaim") {
			t.Fatalf("ephemeral workspace rendered PVC: %s", body)
		}
	}

	// The task Job must render and have an emptyDir workspace.
	var job batchv1.Job
	for _, body := range rendered {
		if strings.Contains(body, "kind: Job") {
			if err := yaml.Unmarshal([]byte(body), &job); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if job.Name == "" {
		t.Fatal("no Job rendered")
	}

	// Check workspace volume is emptyDir with sizeLimit.
	found := false
	for _, v := range job.Spec.Template.Spec.Volumes {
		if v.Name == "workspace" {
			found = true
			if v.EmptyDir == nil {
				t.Fatalf("workspace volume is not an emptyDir: %#v", v)
			}
			if v.EmptyDir.SizeLimit == nil {
				t.Fatal("workspace emptyDir has no sizeLimit")
			}
			if got := v.EmptyDir.SizeLimit.String(); got != "10Gi" {
				t.Errorf("workspace sizeLimit = %s, want 10Gi", got)
			}
			break
		}
	}
	if !found {
		t.Fatal("no workspace volume in task Job")
	}

	// Check ephemeral-storage request/limit on agent container.
	agent := containerByName(job.Spec.Template.Spec, "agent")
	if agent == nil {
		t.Fatal("no agent container")
	}
	if agent.Resources.Requests == nil {
		t.Fatal("agent container has no resource requests")
	}
	ephReq := agent.Resources.Requests[corev1.ResourceEphemeralStorage]
	if ephReq.IsZero() {
		t.Fatal("agent container has no ephemeral-storage request")
	}
	if got := ephReq.String(); got != "10Gi" {
		t.Errorf("ephemeral-storage request = %s, want 10Gi", got)
	}
	if agent.Resources.Limits == nil {
		t.Fatal("agent container has no resource limits")
	}
	ephLim := agent.Resources.Limits[corev1.ResourceEphemeralStorage]
	if ephLim.IsZero() {
		t.Fatal("agent container has no ephemeral-storage limit")
	}
	if got := ephLim.String(); got != "10Gi" {
		t.Errorf("ephemeral-storage limit = %s, want 10Gi", got)
	}
}

func TestEphemeralWorkspaceCloneInitContainer(t *testing.T) {
	values := baseValues()
	values["mode"] = "task"
	values["workspaceVolume"] = "ephemeral"
	values["task"] = map[string]interface{}{"run": 1}
	values["cloneRepo"] = map[string]interface{}{
		"enabled":        true,
		"timeoutSeconds": 600,
		"repos": []interface{}{
			map[string]interface{}{"url": "git@github.com:test/repo.git", "dir": "repo"},
		},
	}
	values["persistence"] = map[string]interface{}{
		"workspace": map[string]interface{}{"size": "10Gi"},
	}
	rendered := renderInstanceChart(t, values)

	// clone-job.yaml must NOT render for ephemeral workspace.
	for name, body := range rendered {
		if strings.Contains(name, "clone-job.yaml") && strings.Contains(body, "kind: Job") {
			t.Fatalf("ephemeral workspace rendered clone-job: %s", body)
		}
	}

	// The task Job must have a clone-repo init container.
	var job batchv1.Job
	for _, body := range rendered {
		if strings.Contains(body, "kind: Job") {
			if err := yaml.Unmarshal([]byte(body), &job); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if job.Name == "" {
		t.Fatal("no Job rendered")
	}

	clone := containerByName(job.Spec.Template.Spec, "clone-repo")
	if clone == nil {
		t.Fatal("no clone-repo init container")
	}
	if !strings.Contains(strings.Join(clone.Args, "\n"), "git clone") {
		t.Fatal("clone-repo init container args do not contain git clone")
	}
	// Check it mounts workspace.
	found := false
	for _, m := range clone.VolumeMounts {
		if m.Name == "workspace" && m.MountPath == "/workspace" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("clone-repo init container does not mount /workspace")
	}
	// The task pod sets no pod-level runAsUser, so the container must: with
	// runAsNonRoot and a root-default agent image the kubelet refuses to
	// start it (found live on k8s-03).
	if sc := clone.SecurityContext; sc == nil || sc.RunAsUser == nil || *sc.RunAsUser != 1000 || sc.RunAsGroup == nil || *sc.RunAsGroup != 1000 {
		t.Fatalf("clone-repo init container must run as UID/GID 1000, got %+v", clone.SecurityContext)
	}
}

func TestPersistentWorkspacePVCRendered(t *testing.T) {
	values := baseValues()
	values["mode"] = "task"
	values["persistence"] = map[string]interface{}{
		"workspace": map[string]interface{}{"size": "40Gi", "claimName": "test-workspace"},
	}
	rendered := renderInstanceChart(t, values)

	// workspace-pvc.yaml must render a PVC for persistent workspace.
	var pvcFound bool
	for name, body := range rendered {
		if strings.Contains(name, "workspace-pvc.yaml") && strings.Contains(body, "kind: PersistentVolumeClaim") {
			pvcFound = true
			break
		}
	}
	if !pvcFound {
		t.Fatal("persistent workspace did not render PVC")
	}

	// The task Job must have a PVC workspace.
	var job batchv1.Job
	for _, body := range rendered {
		if strings.Contains(body, "kind: Job") {
			if err := yaml.Unmarshal([]byte(body), &job); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if job.Name == "" {
		t.Fatal("no Job rendered")
	}

	for _, v := range job.Spec.Template.Spec.Volumes {
		if v.Name == "workspace" {
			if v.PersistentVolumeClaim == nil {
				t.Fatal("persistent workspace volume is not a PVC")
			}
			return
		}
	}
	t.Fatal("no workspace volume in task Job")
}

func TestPersistentWorkspaceNoEphemeralStorage(t *testing.T) {
	values := baseValues()
	values["mode"] = "task"
	rendered := renderInstanceChart(t, values)

	var job batchv1.Job
	for _, body := range rendered {
		if strings.Contains(body, "kind: Job") {
			if err := yaml.Unmarshal([]byte(body), &job); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	agent := containerByName(job.Spec.Template.Spec, "agent")
	if agent == nil {
		t.Fatal("no agent container")
	}
	if agent.Resources.Requests != nil {
		if _, ok := agent.Resources.Requests[corev1.ResourceEphemeralStorage]; ok {
			t.Fatal("persistent workspace should not have ephemeral-storage request")
		}
	}
	if agent.Resources.Limits != nil {
		if _, ok := agent.Resources.Limits[corev1.ResourceEphemeralStorage]; ok {
			t.Fatal("persistent workspace should not have ephemeral-storage limit")
		}
	}
}

func TestQuotaEphemeralWorkspace(t *testing.T) {
	client := fake.NewSimpleClientset()
	p := &Provisioner{k8s: client, cfg: DefaultConfig()}
	spec := StoredSpec{
		Namespace:            "test-ns",
		Mode:                 "task",
		WorkspaceVolume:      "ephemeral",
		StorageWorkspaceSize: "90Gi",
	}
	if err := p.ensureQuota(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	quota, err := client.CoreV1().ResourceQuotas("test-ns").Get(context.Background(), "opencode-instance-quota", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	gotQty := quota.Spec.Hard[corev1.ResourceRequestsStorage]
	got := gotQty.String()
	// 0Gi (no workspace PVC) + 20Gi overhead = 20Gi, but minimum is 100Gi.
	if got != "100Gi" {
		t.Errorf("ephemeral quota = %s, want 100Gi", got)
	}
}

func TestQuotaPersistentWorkspace(t *testing.T) {
	client := fake.NewSimpleClientset()
	p := &Provisioner{k8s: client, cfg: DefaultConfig()}
	spec := StoredSpec{
		Namespace:            "test-ns",
		Mode:                 "task",
		WorkspaceVolume:      "", // persistent (default)
		StorageWorkspaceSize: "90Gi",
	}
	if err := p.ensureQuota(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	quota, err := client.CoreV1().ResourceQuotas("test-ns").Get(context.Background(), "opencode-instance-quota", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	gotQty := quota.Spec.Hard[corev1.ResourceRequestsStorage]
	got := gotQty.String()
	// 90Gi (workspace) + 20Gi overhead = 110Gi, exceeds minimum.
	if got != "110Gi" {
		t.Errorf("persistent task quota = %s, want 110Gi", got)
	}
}
