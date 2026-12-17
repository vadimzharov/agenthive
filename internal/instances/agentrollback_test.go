package instances

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRollbackSettingsDiffAndChecksum(t *testing.T) {
	current := StoredSpec{AgentType: AgentType("opencode"), LLMBaseURL: "https://now", StorageDataSize: "2Gi"}
	backup := StoredSpec{AgentType: AgentType("opencode"), LLMBaseURL: "https://then", StorageDataSize: "1Gi"}
	diff := rollbackSettingsDiff(current, backup)
	if len(diff) != 2 || diff[0].Field != "llmBaseUrl" || diff[1].Field != "storageDataSize" {
		t.Fatalf("settings diff = %#v", diff)
	}
	plan := &AgentRollbackPlan{RestorePlan: &AgentRestorePlan{Name: "agent"}, SettingsChanges: diff, Generation: 1}
	first := rollbackChecksum(plan)
	plan.Generation++
	if got := rollbackChecksum(plan); got == first {
		t.Fatal("generation did not change checksum")
	}
}

func TestRollbackQuotaRefusal(t *testing.T) {
	ctx := context.Background()
	quota := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "quota", Namespace: "agent"}, Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{corev1.ResourceRequestsStorage: resource.MustParse("10Gi")}}, Status: corev1.ResourceQuotaStatus{Used: corev1.ResourceList{corev1.ResourceRequestsStorage: resource.MustParse("8Gi")}}}
	p := &Provisioner{k8s: fake.NewSimpleClientset(quota)}
	plan := &AgentRestorePlan{Volumes: []AgentRestoreVolume{{Role: "data", Restored: true, RestoreSize: "3Gi"}}}
	if err := p.checkRollbackQuota(ctx, StoredSpec{Namespace: "agent"}, plan); err == nil {
		t.Fatal("quota check allowed replacement claim over hard limit")
	}
	if err := p.checkRollbackQuota(ctx, StoredSpec{Namespace: "agent"}, &AgentRestorePlan{Volumes: []AgentRestoreVolume{{Role: "data", Restored: true, RestoreSize: "2Gi"}}}); err != nil {
		t.Fatalf("quota check at limit: %v", err)
	}
}
