package instances

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestEnsureQuotaStorageFromInstancePVCs(t *testing.T) {
	for _, tc := range []struct{ name, mode, config, data, workspace, restored, want string }{
		{"persistent", "persistent", "10Gi", "40Gi", "40Gi", "", "110Gi"},
		{"task", "task", "10Gi", "40Gi", "40Gi", "", "100Gi"},
		{"task-large", "task", "10Gi", "40Gi", "90Gi", "", "110Gi"},
		{"task-restored", "task", "10Gi", "40Gi", "90Gi", "saved", "120Gi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			p := &Provisioner{k8s: client, cfg: DefaultConfig()}
			spec := StoredSpec{Namespace: "instance", Mode: tc.mode, StorageConfigSize: tc.config, StorageDataSize: tc.data, StorageWorkspaceSize: tc.workspace, RestoredConfigFrom: tc.restored}
			if err := p.ensureQuota(context.Background(), spec); err != nil {
				t.Fatal(err)
			}
			quota, err := client.CoreV1().ResourceQuotas("instance").Get(context.Background(), "opencode-instance-quota", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			gotQuantity := quota.Spec.Hard[corev1.ResourceRequestsStorage]
			if got := gotQuantity.String(); got != tc.want {
				t.Errorf("requests.storage = %s, want %s", got, tc.want)
			}
		})
	}
}
