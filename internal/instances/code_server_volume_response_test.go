package instances

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestInstanceReportsCodeServerVolume(t *testing.T) {
	ns := "hive-ide-volume"
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: ns + "-code-server-data", Namespace: ns},
		Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: codeServerTestPtr("expandable"), Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("6Gi")}}},
		Status:     corev1.PersistentVolumeClaimStatus{Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("5Gi")}, Conditions: []corev1.PersistentVolumeClaimCondition{{Type: corev1.PersistentVolumeClaimFileSystemResizePending}}},
	}
	p := &Provisioner{k8s: fake.NewSimpleClientset(pvc)}
	got := p.toInstanceWithLibraryAndFingerprint(context.Background(), StoredSpec{Namespace: ns, Name: "ide", ID: "ide", AgentType: AgentOpenCode, Mode: "persistent"}, nil, renderInputs{}, nil, "chart")
	volume, ok := got.Volumes["code-server-data"]
	if !ok {
		t.Fatal("code-server volume not reported")
	}
	if volume.ClaimName != ns+"-code-server-data" || volume.RequestedSize != "6Gi" || volume.Capacity != "5Gi" || volume.StorageClassName != "expandable" || !volume.ResizePending {
		t.Errorf("reported volume = %+v", volume)
	}
}

func codeServerTestPtr(s string) *string { return &s }
