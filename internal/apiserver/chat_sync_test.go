package apiserver

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/teams"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type chatSyncStub struct {
	chatapi.Service
	known   []chatapi.Agent
	updates []chatapi.Agent
	deleted []string
	listErr error
}

type teamSyncStub struct {
	*chatSyncStub
	teams []chatapi.TeamAgents
	asOf  time.Time
	calls int
}

func (s *teamSyncStub) AskAgent(context.Context, chatapi.NewAgentQuestion) (chatapi.AgentQuestion, error) {
	return chatapi.AgentQuestion{}, nil
}
func (s *teamSyncStub) PauseConversation(context.Context, int64) (chatapi.Conversation, error) {
	return chatapi.Conversation{}, nil
}
func (s *teamSyncStub) ContinueConversation(context.Context, int64) (chatapi.Conversation, error) {
	return chatapi.Conversation{}, nil
}
func (s *teamSyncStub) StopConversation(context.Context, int64) ([]chatapi.ActiveRun, error) {
	return nil, nil
}
func (s *teamSyncStub) PutTeams(_ context.Context, got []chatapi.TeamAgents, asOf time.Time) error {
	s.calls++
	s.teams, s.asOf = got, asOf
	return nil
}

func TestSyncTeamsDropsOnlyConfirmedMissingAgents(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	team := &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-t1", Namespace: testNS}, Spec: v1alpha1.TeamSpec{
		Name: "team one", Owner: "local:alice", Agents: []v1alpha1.TeamAgent{{AgentID: "missing-id", Role: "developer"}},
	}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(team).Build()
	s := newTestServer(t).Server
	s.teamStore = teams.NewStore(c, testNS)
	s.chat = &teamSyncStub{chatSyncStub: &chatSyncStub{}}
	if err := s.syncTeams(context.Background(), context.Background()); err != nil {
		t.Fatal(err)
	}
	service := s.chat.(*teamSyncStub)
	if service.calls != 1 || len(service.teams) != 1 || len(service.teams[0].Agents) != 0 || service.asOf.IsZero() {
		t.Fatalf("PutTeams calls=%d teams=%+v asOf=%v", service.calls, service.teams, service.asOf)
	}
	stored, err := s.teamStore.Get(context.Background(), "t1")
	if err != nil || len(stored.Spec.Agents) != 0 {
		t.Fatalf("stored team=%+v err=%v", stored, err)
	}
}

func TestSyncTeamsKeepsUnreadableAgentAndRemovesConfirmedMissing(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	team := &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-t2", Namespace: testNS}, Spec: v1alpha1.TeamSpec{
		Name: "team two", Owner: "local:alice", Agents: []v1alpha1.TeamAgent{{AgentID: "unreadable", Role: "reviewer"}, {AgentID: "missing-id", Role: "developer"}},
	}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(team).Build()
	ts := newTestServer(t)
	s := ts.Server
	s.teamStore = teams.NewStore(c, testNS)
	svc := &teamSyncStub{chatSyncStub: &chatSyncStub{}}
	s.chat = svc
	ts.dyn.PrependReactor("get", "agentinstances", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.(k8stesting.GetAction).GetName() == "unreadable" {
			return true, nil, fmt.Errorf("temporary API failure")
		}
		return false, nil, nil
	})
	if err := s.syncTeams(context.Background(), context.Background()); err != nil {
		t.Fatal(err)
	}
	stored, err := s.teamStore.Get(context.Background(), "t2")
	if err != nil || len(stored.Spec.Agents) != 1 || stored.Spec.Agents[0].AgentID != "unreadable" {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
	if svc.calls != 1 || len(svc.teams) != 1 || len(svc.teams[0].Agents) != 1 || svc.teams[0].Agents[0].AgentID != "unreadable" {
		t.Fatalf("PutTeams calls=%d teams=%+v", svc.calls, svc.teams)
	}
}

func TestSyncTeamsSkipsDuringRestore(t *testing.T) {
	s := newTestServer(t).Server
	s.chat = &teamSyncStub{chatSyncStub: &chatSyncStub{}}
	s.restores = &restoreAPIState{uploading: true}
	if err := s.syncTeams(context.Background(), context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.chat.(*teamSyncStub).calls != 0 {
		t.Fatal("PutTeams ran during restore")
	}
}

func (s *chatSyncStub) Agents(context.Context) ([]chatapi.Agent, error) { return s.known, s.listErr }
func (s *chatSyncStub) UpdateAgent(_ context.Context, id, name, owner string) error {
	s.updates = append(s.updates, chatapi.Agent{ID: id, Name: name, Owner: owner})
	return nil
}
func (s *chatSyncStub) DeleteAgent(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)
	return nil
}
func TestReconcileChatAgentsUpdatesOnlyChangedAndDeletesDirectNotFound(t *testing.T) {
	ctx := context.Background()
	svc := &chatSyncStub{known: []chatapi.Agent{{ID: "same", Name: "Same", Owner: "alice"}, {ID: "rename", Name: "Old", Owner: "alice"}, {ID: "transfer", Name: "Moved", Owner: "alice"}, {ID: "gone", Name: "Gone", Owner: "alice"}, {ID: "uncertain", Name: "Unknown", Owner: "alice"}}}
	current := []chatapi.Agent{{ID: "same", Name: "Same", Owner: "alice"}, {ID: "rename", Name: "New", Owner: "alice"}, {ID: "transfer", Name: "Moved", Owner: "bob"}, {ID: "never-asked", Name: "New", Owner: "alice"}}
	reconcileChatAgents(ctx, svc, svc.known, current, nil, func(id string) error {
		if id == "gone" {
			return instances.ErrNotFound
		}
		return errors.New("read failed")
	})
	if len(svc.updates) != 2 || svc.updates[0].ID != "rename" || svc.updates[1].ID != "transfer" {
		t.Fatalf("updates=%+v", svc.updates)
	}
	if len(svc.deleted) != 1 || svc.deleted[0] != "gone" {
		t.Fatalf("deleted=%v", svc.deleted)
	}
}
func TestReconcileChatAgentsDoesNothingWhenListingFails(t *testing.T) {
	svc := &chatSyncStub{known: []chatapi.Agent{{ID: "gone", Name: "Gone", Owner: "alice"}}}
	reconcileChatAgents(context.Background(), svc, svc.known, nil, errors.New("list failed"), func(string) error { return instances.ErrNotFound })
	if len(svc.updates) != 0 || len(svc.deleted) != 0 {
		t.Fatalf("updates=%v deleted=%v", svc.updates, svc.deleted)
	}
}

func TestChatSyncPausesDuringRestore(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		uploading, applying, want bool
	}{{"idle", false, false, false}, {"upload", true, false, true}, {"apply", false, true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			state := &restoreAPIState{uploading: tc.uploading, applying: tc.applying}
			if got := chatSyncPaused(state); got != tc.want {
				t.Fatalf("paused=%v want %v", got, tc.want)
			}
		})
	}
}

func TestSyncTeamsRemovesAgentAfterOwnerChanges(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)
	team := &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-owner", Namespace: testNS}, Spec: v1alpha1.TeamSpec{
		Name: "team", Owner: "local:alice", Agents: []v1alpha1.TeamAgent{{AgentID: "transferred", Role: "developer"}},
	}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(team).Build()
	ts := newTestServer(t)
	if err := ts.store.Reserve(context.Background(), instances.StoredSpec{Name: "Moved", ID: "transferred", Namespace: "hive-transferred", Owner: "local:bob"}, "teams-test"); err != nil {
		t.Fatal(err)
	}
	s := ts.Server
	s.teamStore = teams.NewStore(c, testNS)
	svc := &teamSyncStub{chatSyncStub: &chatSyncStub{}}
	s.chat = svc
	if err := s.syncTeams(context.Background(), context.Background()); err != nil {
		t.Fatal(err)
	}
	stored, err := s.teamStore.Get(context.Background(), "owner")
	if err != nil || len(stored.Spec.Agents) != 0 {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
	if svc.calls != 1 || len(svc.teams) != 1 || len(svc.teams[0].Agents) != 0 {
		t.Fatalf("PutTeams calls=%d teams=%+v", svc.calls, svc.teams)
	}
}
