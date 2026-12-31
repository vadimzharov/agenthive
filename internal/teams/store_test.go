package teams

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestStoreForAgentAndList(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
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
	if got := IDFromObjectName("team-abc123"); got != "abc123" {
		t.Fatalf("IDFromObjectName() = %q", got)
	}
}

func TestWithOwnerLockSerializes(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	s := NewStore(c, "hive")
	entered := make(chan struct{})
	release := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = s.WithOwnerLock(context.Background(), "owner-a", func() error {
			close(entered)
			<-release
			return nil
		})
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first owner update did not acquire the lock")
	}
	second := make(chan error, 1)
	go func() {
		second <- s.WithOwnerLock(context.Background(), "owner-a", func() error { return nil })
	}()
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	select {
	case err := <-second:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("second owner update did not acquire the released lock")
	}
}

func TestWithOwnerLockMakesConcurrentMembershipUnique(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	s := NewStore(fake.NewClientBuilder().WithScheme(scheme).Build(), "hive")
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, id := range []string{"first", "second"} {
		go func(id string) {
			<-start
			ctx := context.Background()
			results <- s.WithOwnerLock(ctx, "owner-a", func() error {
				if _, err := s.ForAgent(ctx, "agent-a"); err == nil {
					return errors.New("agent is already a team member")
				} else if !errors.Is(err, ErrNotInTeam) {
					return err
				}
				return s.Put(ctx, &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: ObjectName(id), Namespace: "hive"}, Spec: v1alpha1.TeamSpec{
					Name: id, Owner: "owner-a", Agents: []v1alpha1.TeamAgent{{AgentID: "agent-a", Role: "developer"}},
				}})
			})
		}(id)
	}
	close(start)
	successes := 0
	for range 2 {
		if err := <-results; err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("successful concurrent membership requests = %d, want 1", successes)
	}
}
