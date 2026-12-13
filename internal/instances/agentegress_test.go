package instances

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestApplyEgressRestrictedThenOpen(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-agent"}}, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-agent-sandbox"}})
	p := &Provisioner{k8s: k8s}
	spec := StoredSpec{ID: "agent", Namespace: "hive-agent"}
	p.networkPolicySetting.Store(&NetworkPolicySetting{AgentEgress: "open"})
	if err := p.applyEgress(ctx, spec); err != nil {
		t.Fatal(err)
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{AgentEgress: "restricted"})
	if err := p.applyEgress(ctx, spec); err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{"hive-agent", "hive-agent-sandbox"} {
		list, err := k8s.NetworkingV1().NetworkPolicies(ns).List(ctx, metav1.ListOptions{LabelSelector: "agenthive.io/egress-policy=true"})
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Items) != 3 {
			t.Fatalf("%s: got %d policies, want deny, same-namespace and DNS", ns, len(list.Items))
		}
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{AgentEgress: "open"})
	if err := p.applyEgress(ctx, spec); err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{"hive-agent", "hive-agent-sandbox"} {
		list, err := k8s.NetworkingV1().NetworkPolicies(ns).List(ctx, metav1.ListOptions{LabelSelector: "agenthive.io/egress-policy=true"})
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Items) != 0 {
			t.Fatalf("%s: Open left %d egress policies", ns, len(list.Items))
		}
	}
}
