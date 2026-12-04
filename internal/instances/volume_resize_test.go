package instances

import (
	"context"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCheckPersistentVolumeUpdate(t *testing.T) {
	allow := true
	scName := "expandable"
	base := func(t *testing.T, templates bool) (*Provisioner, StoredSpec) {
		t.Helper()
		ns := "hive-abc"
		sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "opencode", Namespace: ns}}
		if templates {
			sts.Spec.VolumeClaimTemplates = []corev1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Name: "data"}}}
		}
		pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: ns + "-data", Namespace: ns}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &scName, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("5Gi")}}}}
		p := &Provisioner{k8s: fake.NewSimpleClientset(sts, pvc, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: scName}, AllowVolumeExpansion: &allow})}
		return p, StoredSpec{Namespace: ns, WorkloadName: "opencode", StorageDataSize: "5Gi"}
	}
	t.Run("shrink", func(t *testing.T) {
		p, spec := base(t, false)
		err := p.checkPersistentVolumeUpdate(context.Background(), spec, UpdateRequest{StorageDataSize: "4Gi"})
		if err == nil || !strings.Contains(err.Error(), "cannot be shrunk") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("unmigrated", func(t *testing.T) {
		p, spec := base(t, true)
		err := p.checkPersistentVolumeUpdate(context.Background(), spec, UpdateRequest{StorageDataSize: "6Gi"})
		if err == nil || !strings.Contains(err.Error(), "haven't been migrated") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("growth with expansion", func(t *testing.T) {
		p, spec := base(t, false)
		if err := p.checkPersistentVolumeUpdate(context.Background(), spec, UpdateRequest{StorageDataSize: "6Gi"}); err != nil {
			t.Fatal(err)
		}
	})
}
