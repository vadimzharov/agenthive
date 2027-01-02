package apiserver

import (
	"context"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestEgressProxyStatusReadsDeployment(t *testing.T) {
	client := fake.NewSimpleClientset(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "agenthive-egress-proxy", Namespace: "agenthive"},
		Spec:       appsv1.DeploymentSpec{Replicas: int32Pointer(2)},
		Status:     appsv1.DeploymentStatus{ReadyReplicas: 1},
	})
	server := &Server{egressProxyClient: client, egressProxyNS: "agenthive"}
	got, err := server.egressProxyStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Installed || got.DesiredPods != 2 || got.ReadyPods != 1 {
		t.Fatalf("unexpected proxy status: %#v", got)
	}
}

func TestProxyAgentCountsExcludesFinishedTasksAndListsPending(t *testing.T) {
	yes := true
	got := proxyAgentCounts([]instances.StoredSpec{
		{ID: "one", Name: "using", EgressProxyApplied: true, EgressProxy: &yes},
		{ID: "two", Name: "pending", EgressProxy: &yes},
		{ID: "three", Name: "done", Mode: "task", TaskStatus: "Succeeded"},
	}, "optional")
	if got.Using != 1 || got.Total != 2 || len(got.Pending) != 1 || got.Pending[0].ID != "two" {
		t.Fatalf("unexpected agent proxy counts: %+v", got)
	}
}

func TestEgressProxyStatusReportsMissingDeployment(t *testing.T) {
	server := &Server{egressProxyClient: fake.NewSimpleClientset(), egressProxyNS: "agenthive"}
	got, err := server.egressProxyStatus(context.Background())
	if err != nil || got.Installed || got.DesiredPods != 0 || got.ReadyPods != 0 {
		t.Fatalf("unexpected missing proxy status: %#v, %v", got, err)
	}
}

func int32Pointer(value int32) *int32 { return &value }
