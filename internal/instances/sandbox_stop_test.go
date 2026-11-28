package instances

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

func TestStopPreviewSandboxDisabled(t *testing.T) {
	ctx := context.Background()
	p := &Provisioner{k8s: fake.NewSimpleClientset()}
	spec := StoredSpec{
		Name: "test", ID: "abc123", Namespace: "hive-abc123",
		AgentType: AgentOpenCode,
	}
	preview, err := p.StopPreview(ctx, spec)
	if err != nil {
		t.Fatalf("StopPreview: %v", err)
	}
	if preview.SandboxNamespace != "" {
		t.Errorf("SandboxNamespace = %q, want empty", preview.SandboxNamespace)
	}
	if len(preview.Scaled) != 0 {
		t.Errorf("Scaled = %v, want empty", preview.Scaled)
	}
	if len(preview.LeftRunning) != 0 {
		t.Errorf("LeftRunning = %v, want empty", preview.LeftRunning)
	}
}

func TestStopPreviewListsScaledAndLeftRunning(t *testing.T) {
	ctx := context.Background()
	ns := "hive-abc123-sandbox"

	dep := int32(2)
	rs := int32(3)
	ownerUID := types.UID("dep-uid")

	client := fake.NewSimpleClientset(
		// Deployment (scaled)
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: ns},
			Spec:       appsv1.DeploymentSpec{Replicas: &dep},
		},
		// StatefulSet (scaled)
		&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: ns},
			Spec:       appsv1.StatefulSetSpec{Replicas: &rs},
		},
		// DaemonSet (left running)
		&appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{Name: "log-agent", Namespace: ns},
		},
		// ReplicaSet owned by Deployment (excluded)
		&appsv1.ReplicaSet{
			ObjectMeta: metav1.ObjectMeta{Name: "web-rs", Namespace: ns, OwnerReferences: []metav1.OwnerReference{
				{Kind: "Deployment", UID: ownerUID},
			}},
		},
		// Bare ReplicaSet (left running)
		&appsv1.ReplicaSet{
			ObjectMeta: metav1.ObjectMeta{Name: "bare-rs", Namespace: ns},
			Spec:       appsv1.ReplicaSetSpec{Replicas: &rs},
		},
		// CronJob (left running)
		&batchv1.CronJob{
			ObjectMeta: metav1.ObjectMeta{Name: "cleanup", Namespace: ns},
		},
		// Bare Pod (left running)
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "debug-pod", Namespace: ns},
		},
		// Pod owned by something (excluded)
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "owned-pod", Namespace: ns, OwnerReferences: []metav1.OwnerReference{
				{Kind: "Job", UID: "job-uid"},
			}},
		},
	)

	p := &Provisioner{k8s: client}
	spec := StoredSpec{
		Name: "test", ID: "abc123", Namespace: "hive-abc123",
		AgentType:         AgentOpenCode,
		K8sSandboxEnabled: true,
	}

	preview, err := p.StopPreview(ctx, spec)
	if err != nil {
		t.Fatalf("StopPreview: %v", err)
	}

	if preview.SandboxNamespace != ns {
		t.Errorf("SandboxNamespace = %q, want %q", preview.SandboxNamespace, ns)
	}

	// Scaled: Deployment + StatefulSet
	if len(preview.Scaled) != 2 {
		t.Fatalf("Scaled count = %d, want 2", len(preview.Scaled))
	}
	scaledMap := make(map[string]int32)
	for _, s := range preview.Scaled {
		scaledMap[s.Kind+"/"+s.Name] = s.Replicas
	}
	if r, ok := scaledMap["Deployment/web"]; !ok || r != 2 {
		t.Errorf("Deployment/web replicas = %d, want 2", scaledMap["Deployment/web"])
	}
	if r, ok := scaledMap["StatefulSet/db"]; !ok || r != 3 {
		t.Errorf("StatefulSet/db replicas = %d, want 3", scaledMap["StatefulSet/db"])
	}

	// LeftRunning: DaemonSet, bare RS, CronJob, bare Pod
	if len(preview.LeftRunning) != 4 {
		t.Fatalf("LeftRunning count = %d, want 4", len(preview.LeftRunning))
	}
	leftMap := make(map[string]string)
	for _, l := range preview.LeftRunning {
		leftMap[l.Kind+"/"+l.Name] = l.Source
	}
	if _, ok := leftMap["DaemonSet/log-agent"]; !ok {
		t.Error("DaemonSet/log-agent not in LeftRunning")
	}
	if _, ok := leftMap["ReplicaSet/bare-rs"]; !ok {
		t.Error("ReplicaSet/bare-rs not in LeftRunning")
	}
	if _, ok := leftMap["CronJob/cleanup"]; !ok {
		t.Error("CronJob/cleanup not in LeftRunning")
	}
	if _, ok := leftMap["Pod/debug-pod"]; !ok {
		t.Error("Pod/debug-pod not in LeftRunning")
	}
}

func TestScaleSandboxToZeroAndRestore(t *testing.T) {
	ctx := context.Background()
	ns := "hive-abc123-sandbox"

	depReplicas := int32(2)
	stsReplicas := int32(1)

	client := fake.NewSimpleClientset(
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: ns},
			Spec:       appsv1.DeploymentSpec{Replicas: &depReplicas},
		},
		&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: ns},
			Spec:       appsv1.StatefulSetSpec{Replicas: &stsReplicas},
		},
	)

	p := &Provisioner{k8s: client}
	spec := StoredSpec{
		Name: "test", ID: "abc123", Namespace: "hive-abc123",
		AgentType:         AgentOpenCode,
		K8sSandboxEnabled: true,
	}

	// Scale to zero
	if err := p.ScaleSandboxToZero(ctx, spec); err != nil {
		t.Fatalf("ScaleSandboxToZero: %v", err)
	}

	// Verify Deployment scaled to 0 with annotation
	dep, err := client.AppsV1().Deployments(ns).Get(ctx, "web", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get Deployment: %v", err)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 0 {
		t.Errorf("Deployment replicas = %v, want 0", dep.Spec.Replicas)
	}
	if dep.Annotations[stoppedReplicasAnnotation] != "2" {
		t.Errorf("Deployment annotation = %q, want %q", dep.Annotations[stoppedReplicasAnnotation], "2")
	}

	// Verify StatefulSet scaled to 0 with annotation
	sts, err := client.AppsV1().StatefulSets(ns).Get(ctx, "db", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get StatefulSet: %v", err)
	}
	if sts.Spec.Replicas == nil || *sts.Spec.Replicas != 0 {
		t.Errorf("StatefulSet replicas = %v, want 0", sts.Spec.Replicas)
	}
	if sts.Annotations[stoppedReplicasAnnotation] != "1" {
		t.Errorf("StatefulSet annotation = %q, want %q", sts.Annotations[stoppedReplicasAnnotation], "1")
	}

	// Restore
	if err := p.ScaleSandboxRestore(ctx, spec); err != nil {
		t.Fatalf("ScaleSandboxRestore: %v", err)
	}

	// Verify Deployment restored
	dep, err = client.AppsV1().Deployments(ns).Get(ctx, "web", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get Deployment after restore: %v", err)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 2 {
		t.Errorf("Deployment replicas after restore = %v, want 2", dep.Spec.Replicas)
	}
	if _, ok := dep.Annotations[stoppedReplicasAnnotation]; ok {
		t.Error("Deployment annotation should be removed after restore")
	}

	// Verify StatefulSet restored
	sts, err = client.AppsV1().StatefulSets(ns).Get(ctx, "db", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get StatefulSet after restore: %v", err)
	}
	if sts.Spec.Replicas == nil || *sts.Spec.Replicas != 1 {
		t.Errorf("StatefulSet replicas after restore = %v, want 1", sts.Spec.Replicas)
	}
	if _, ok := sts.Annotations[stoppedReplicasAnnotation]; ok {
		t.Error("StatefulSet annotation should be removed after restore")
	}
}

func TestScaleSandboxToZeroAlreadyZero(t *testing.T) {
	ctx := context.Background()
	ns := "hive-abc123-sandbox"
	zero := int32(0)

	client := fake.NewSimpleClientset(
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: ns},
			Spec:       appsv1.DeploymentSpec{Replicas: &zero},
		},
	)

	p := &Provisioner{k8s: client}
	spec := StoredSpec{
		Name: "test", ID: "abc123", Namespace: "hive-abc123",
		AgentType:         AgentOpenCode,
		K8sSandboxEnabled: true,
	}

	if err := p.ScaleSandboxToZero(ctx, spec); err != nil {
		t.Fatalf("ScaleSandboxToZero: %v", err)
	}

	dep, err := client.AppsV1().Deployments(ns).Get(ctx, "web", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get Deployment: %v", err)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 0 {
		t.Errorf("Deployment replicas = %v, want 0", dep.Spec.Replicas)
	}
	// Annotation should be "0" even when already at 0 (A3)
	if dep.Annotations[stoppedReplicasAnnotation] != "0" {
		t.Errorf("Deployment annotation = %q, want %q", dep.Annotations[stoppedReplicasAnnotation], "0")
	}
}

func TestScaleSandboxRestoreMissingAnnotation(t *testing.T) {
	ctx := context.Background()
	ns := "hive-abc123-sandbox"
	replicas := int32(3)

	client := fake.NewSimpleClientset(
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: ns},
			Spec:       appsv1.DeploymentSpec{Replicas: &replicas},
			// No annotation — workload created while stopped (A3)
		},
	)

	p := &Provisioner{k8s: client}
	spec := StoredSpec{
		Name: "test", ID: "abc123", Namespace: "hive-abc123",
		AgentType:         AgentOpenCode,
		K8sSandboxEnabled: true,
	}

	// Should succeed, leaving the workload as-is
	if err := p.ScaleSandboxRestore(ctx, spec); err != nil {
		t.Fatalf("ScaleSandboxRestore: %v", err)
	}

	dep, err := client.AppsV1().Deployments(ns).Get(ctx, "web", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get Deployment: %v", err)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 3 {
		t.Errorf("Deployment replicas = %v, want 3 (left untouched)", dep.Spec.Replicas)
	}
}

func TestScaleSandboxRestoreReplicasEditedWhileStopped(t *testing.T) {
	ctx := context.Background()
	ns := "hive-abc123-sandbox"
	current := int32(5)

	client := fake.NewSimpleClientset(
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "web",
				Namespace:   ns,
				Annotations: map[string]string{stoppedReplicasAnnotation: "2"},
			},
			Spec: appsv1.DeploymentSpec{Replicas: &current},
		},
	)

	p := &Provisioner{k8s: client}
	spec := StoredSpec{
		Name: "test", ID: "abc123", Namespace: "hive-abc123",
		AgentType:         AgentOpenCode,
		K8sSandboxEnabled: true,
	}

	if err := p.ScaleSandboxRestore(ctx, spec); err != nil {
		t.Fatalf("ScaleSandboxRestore: %v", err)
	}

	dep, err := client.AppsV1().Deployments(ns).Get(ctx, "web", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get Deployment: %v", err)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 2 {
		t.Errorf("Deployment replicas = %v, want 2 (restored from annotation)", dep.Spec.Replicas)
	}
}

func TestHasDeploymentOwner(t *testing.T) {
	refs := []metav1.OwnerReference{{Kind: "Deployment", UID: "uid"}}
	if !hasDeploymentOwner(refs) {
		t.Error("hasDeploymentOwner should return true for Deployment owner")
	}

	refs = []metav1.OwnerReference{{Kind: "StatefulSet", UID: "uid"}}
	if hasDeploymentOwner(refs) {
		t.Error("hasDeploymentOwner should return false for non-Deployment owner")
	}

	if hasDeploymentOwner(nil) {
		t.Error("hasDeploymentOwner should return false for nil refs")
	}

	if hasDeploymentOwner([]metav1.OwnerReference{}) {
		t.Error("hasDeploymentOwner should return false for empty refs")
	}
}
