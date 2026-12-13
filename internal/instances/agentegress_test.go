package instances

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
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

func TestEgressApplyFailureSetsConditionAndRetries(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-agent"}})
	store := NewStore(k8s, newFakeDynamic(), "agenthive")
	spec := StoredSpec{ID: "agent", Name: "agent", Namespace: "hive-agent"}
	if err := store.Reserve(ctx, spec, "request"); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: k8s, store: store}
	p.networkPolicySetting.Store(&NetworkPolicySetting{AgentEgress: "restricted"})
	failOnce := true
	k8s.PrependReactor("create", "networkpolicies", func(ktesting.Action) (bool, runtime.Object, error) {
		if failOnce {
			failOnce = false
			return true, nil, errors.New("injected policy write failure")
		}
		return false, nil, nil
	})
	failures := p.ReconcileAllAgentEgress(ctx)
	if len(failures) != 1 {
		t.Fatalf("first reconcile failures = %#v, want one", failures)
	}
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	condition := apiMeta.FindStatusCondition(cr.Status.Conditions, "EgressPoliciesApplied")
	if condition == nil || condition.Status != metav1.ConditionFalse {
		t.Fatalf("failure condition = %#v", condition)
	}
	if err := p.applyEgress(ctx, spec); err != nil {
		t.Fatalf("retry apply: %v", err)
	}
	cr, err = store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	condition = apiMeta.FindStatusCondition(cr.Status.Conditions, "EgressPoliciesApplied")
	if condition == nil || condition.Status != metav1.ConditionTrue {
		t.Fatalf("retry condition = %#v", condition)
	}
}
