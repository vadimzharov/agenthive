package teams

import (
	"context"
	"errors"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestStoreForAgentAndList(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	team := &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-abc", Namespace: "hive"}, Spec: v1alpha1.TeamSpec{
		Name: "engineering", Owner: "owner-a", Agents: []v1alpha1.TeamAgent{{AgentID: "agent-a", Role: "developer"}},
	}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(team).Build()
	s := NewStore(c, "hive")

	got, err := s.ForAgent(context.Background(), "agent-a")
	if err != nil || got.Name != team.Name {
		t.Fatalf("ForAgent() = %v, %v", got, err)
	}
	if _, err := s.ForAgent(context.Background(), "missing"); !errors.Is(err, ErrNotInTeam) {
		t.Fatalf("ForAgent(missing) error = %v", err)
	}
	gotList, err := s.List(context.Background())
	if err != nil || len(gotList) != 1 || gotList[0].Spec.Name != "engineering" {
		t.Fatalf("List() = %#v, %v", gotList, err)
	}
}

func TestObjectName(t *testing.T) {
	if got := ObjectName("abc123"); got != "team-abc123" {
		t.Fatalf("ObjectName() = %q", got)
	}
}
