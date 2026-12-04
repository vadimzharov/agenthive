package instances

import (
	"context"
	"fmt"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestPersistentVolumeMigrationDetectionAndClaimNames(t *testing.T) {
	spec := StoredSpec{ID: "abc", Namespace: "agent-ns", Name: "agent", WorkloadName: "agent"}
	sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: spec.workloadName(), Namespace: spec.Namespace}, Spec: appsv1.StatefulSetSpec{VolumeClaimTemplates: []corev1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Name: "config"}}, {ObjectMeta: metav1.ObjectMeta{Name: "data"}}, {ObjectMeta: metav1.ObjectMeta{Name: "workspace"}}}}}
	p := &Provisioner{k8s: fake.NewSimpleClientset(sts)}
	needs, err := persistentClaimsNeedMigration(context.Background(), p, spec)
	if err != nil || !needs {
		t.Fatalf("migration detection = %v, %v", needs, err)
	}
	for _, tc := range []struct {
		name string
		spec StoredSpec
		want map[string]string
	}{
		{"plain", spec, map[string]string{"config": "config-agent-0", "data": "data-agent-0", "workspace": "workspace-agent-0"}},
		{"repo", func() StoredSpec { s := spec; s.Repos = []RepoSpec{{URL: "https://example.invalid/repo"}}; return s }(), map[string]string{"config": "config-agent-0", "data": "data-agent-0", "workspace": volumeClaimName(spec, "workspace")}},
		{"restored", func() StoredSpec { s := spec; s.RestoredConfigFrom = "saved"; return s }(), map[string]string{"config": volumeClaimName(spec, "config"), "data": "data-agent-0", "workspace": "workspace-agent-0"}},
		{"repo and restored", func() StoredSpec {
			s := spec
			s.Repos = []RepoSpec{{URL: "https://example.invalid/repo"}}
			s.RestoredConfigFrom = "saved"
			return s
		}(), map[string]string{"config": volumeClaimName(spec, "config"), "data": "data-agent-0", "workspace": volumeClaimName(spec, "workspace")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := migratedClaimNames(tc.spec, sts)
			for role, want := range tc.want {
				if got[role] != want {
					t.Errorf("%s claim = %q, want %q", role, got[role], want)
				}
			}
		})
	}
	sts.Spec.VolumeClaimTemplates = nil
	if _, err := p.k8s.AppsV1().StatefulSets(spec.Namespace).Update(context.Background(), sts, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	needs, err = persistentClaimsNeedMigration(context.Background(), p, spec)
	if err != nil || needs {
		t.Fatalf("migrated detection = %v, %v", needs, err)
	}
}

func TestPersistentVolumeGrowthPending(t *testing.T) {
	spec := StoredSpec{Namespace: "agent-ns", ID: "abc", Name: "agent", StorageDataSize: "6Gi", VolumeClaimNames: map[string]string{"data": "agent-data"}}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "agent-data", Namespace: spec.Namespace}, Spec: corev1.PersistentVolumeClaimSpec{Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: quantity("5Gi")}}}}
	p := &Provisioner{k8s: fake.NewSimpleClientset(pvc)}
	needed, err := persistentVolumeGrowthPending(context.Background(), p, spec)
	if err != nil || !needed {
		t.Fatalf("growth pending = %v, %v", needed, err)
	}
	spec.StorageDataSize = "5Gi"
	needed, err = persistentVolumeGrowthPending(context.Background(), p, spec)
	if err != nil || needed {
		t.Fatalf("unchanged size growth pending = %v, %v", needed, err)
	}
}

func TestMigratePersistentVolumesResumesAtEachBoundary(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	store := NewStore(k8s, newFakeDynamic(), "agenthive")
	const id = "abcde12345fg"
	if err := store.Reserve(ctx, StoredSpec{
		ID: id, Name: "agent", Namespace: "hive-" + id,
		AgentType: AgentOpenCode, Mode: "persistent", ToolboxDisabled: true,
	}, "req1"); err != nil {
		t.Fatal(err)
	}
	cr, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	spec := crToSpec(cr)
	spec.StorageDataSize = "1Gi"
	sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: spec.workloadName(), Namespace: spec.Namespace}, Spec: appsv1.StatefulSetSpec{VolumeClaimTemplates: []corev1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Name: "config"}}, {ObjectMeta: metav1.ObjectMeta{Name: "data"}}, {ObjectMeta: metav1.ObjectMeta{Name: "workspace"}}}}}
	for _, role := range []string{"config", "data", "workspace"} {
		name := role + "-" + sts.Name + "-0"
		pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: spec.Namespace, Annotations: map[string]string{"helm.sh/hook": "pre-install", "helm.sh/hook-delete-policy": "before-hook-creation"}}}
		if role == "data" {
			pvc.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("5Gi")}
		}
		_, err := k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Create(ctx, pvc, metav1.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := k8s.AppsV1().StatefulSets(spec.Namespace).Create(ctx, sts, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: k8s, store: store}
	// Simulate a crash after persisting names but before PVC adoption.
	spec.VolumeClaimNames = migratedClaimNames(spec, sts)
	if err := store.SaveSpec(ctx, spec, cr.Annotations[requestAnnotation]); err != nil {
		t.Fatal(err)
	}
	failDelete := true
	k8s.PrependReactor("delete", "statefulsets", func(k8stesting.Action) (bool, runtime.Object, error) {
		if failDelete {
			failDelete = false
			return true, nil, fmt.Errorf("simulated interruption after adoption")
		}
		return false, nil, nil
	})
	if err := p.migratePersistentVolumes(ctx, cr, &spec); err == nil {
		t.Fatal("expected simulated interruption before StatefulSet deletion")
	}
	if err := p.migratePersistentVolumes(ctx, cr, &spec); err != nil {
		t.Fatalf("resume after adoption: %v", err)
	}
	if spec.StorageDataSize != "5Gi" {
		t.Fatalf("migration stored data size = %q, want live PVC request 5Gi", spec.StorageDataSize)
	}
	for _, name := range spec.VolumeClaimNames {
		pvc, err := k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if pvc.Labels["app.kubernetes.io/managed-by"] != "Helm" || pvc.Labels[instanceIDLabel] != id || pvc.Annotations["helm.sh/resource-policy"] != "keep" || pvc.Annotations["helm.sh/hook"] != "" {
			t.Errorf("PVC %s not fully adopted: labels=%v annotations=%v", name, pvc.Labels, pvc.Annotations)
		}
	}
	if _, err := k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, sts.Name, metav1.GetOptions{}); err == nil {
		t.Fatal("StatefulSet still exists after migration")
	}
	if err := p.migratePersistentVolumes(ctx, cr, &spec); err != nil {
		t.Fatalf("resume after StatefulSet deletion: %v", err)
	}
}

func TestMigratePersistentVolumesFallsBackToExistingStandaloneClaims(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	store := NewStore(k8s, newFakeDynamic(), "agenthive")
	const id = "abcde12345gh"
	base := StoredSpec{ID: id, Name: "agent", Namespace: "hive-" + id, AgentType: AgentOpenCode, Mode: "persistent", ToolboxDisabled: true}
	if err := store.Reserve(ctx, base, "req1"); err != nil {
		t.Fatal(err)
	}
	cr, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	spec := crToSpec(cr)
	sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: spec.workloadName(), Namespace: spec.Namespace}, Spec: appsv1.StatefulSetSpec{VolumeClaimTemplates: []corev1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Name: "config"}}, {ObjectMeta: metav1.ObjectMeta{Name: "data"}}, {ObjectMeta: metav1.ObjectMeta{Name: "workspace"}}}}}
	for _, role := range []string{"config", "data", "workspace"} {
		pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: spec.releaseName() + "-" + role, Namespace: spec.Namespace}}
		if _, err := k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Create(ctx, pvc, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := k8s.AppsV1().StatefulSets(spec.Namespace).Create(ctx, sts, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: k8s, store: store}
	if err := p.migratePersistentVolumes(ctx, cr, &spec); err != nil {
		t.Fatalf("migrate standalone claims: %v", err)
	}
	for _, role := range []string{"config", "data", "workspace"} {
		want := spec.releaseName() + "-" + role
		if spec.VolumeClaimNames[role] != want {
			t.Errorf("%s claim = %q, want existing standalone %q", role, spec.VolumeClaimNames[role], want)
		}
		pvc, err := k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Get(ctx, want, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if pvc.Annotations["meta.helm.sh/release-name"] != spec.releaseName() || pvc.Labels["app.kubernetes.io/managed-by"] != "Helm" {
			t.Errorf("standalone %s claim was not adopted: labels=%v annotations=%v", role, pvc.Labels, pvc.Annotations)
		}
	}
}
