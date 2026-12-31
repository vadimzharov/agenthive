package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/teams"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type fixedAgentTeam struct {
	team *v1alpha1.Team
	err  error
}

func (f fixedAgentTeam) ForAgent(context.Context, string) (*v1alpha1.Team, error) {
	return f.team, f.err
}

type askAgentTeamService struct {
	chatapi.TeamService
	got chatapi.NewAgentQuestion
}

func (f *askAgentTeamService) AskAgent(_ context.Context, q chatapi.NewAgentQuestion) (chatapi.AgentQuestion, error) {
	f.got = q
	return chatapi.AgentQuestion{Question: chatapi.Question{ID: 17}}, nil
}

func TestAgentPeerRoutesUseStoredTeamAndIdentity(t *testing.T) {
	k8s, dyn, _ := newAPIKeyE2EClients(t)
	store := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	p := instances.NewProvisioner(k8s, dyn, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)
	owner := "local:alice"
	from := instances.StoredSpec{Name: "developer-1", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: owner, AgentType: instances.AgentType("codex"), Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}}
	to := instances.StoredSpec{Name: "developer", ID: "bcdfghjklmnq", Namespace: "hive-bcdfghjklmnq", Owner: owner, AgentType: instances.AgentType("claude"), Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}}
	for _, spec := range []instances.StoredSpec{from, to} {
		if err := store.Reserve(context.Background(), spec, "test"); err != nil {
			t.Fatal(err)
		}
	}
	team := &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-team-id", Namespace: apiKeyE2ENamespace, UID: "changing-uid"}, Spec: v1alpha1.TeamSpec{Name: "platform", Owner: owner, Agents: []v1alpha1.TeamAgent{{AgentID: from.ID, Role: "developer"}, {AgentID: to.ID, Role: "architect", Description: "reviews designs"}}}}
	service := &askAgentTeamService{}
	teamScheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(teamScheme); err != nil {
		t.Fatal(err)
	}
	teamClient := fake.NewClientBuilder().WithScheme(teamScheme).WithObjects(team).Build()
	s := &Server{provisioner: p, chatEnabled: true, chat: &askChatService{}}
	teamStore := s.SetTeamsClient(teamClient, teamClient, apiKeyE2ENamespace)
	s.SetAgentTeams(teamStore, service)
	id := Identity{Subject: owner, Via: "api-key", APIKeyScope: "instance", Instance: from.ID}

	get := httptest.NewRequest(http.MethodGet, "/api/agent/peers", nil).WithContext(withIdentity(context.Background(), id, "user"))
	got := httptest.NewRecorder()
	s.handleAgentPeers(got, get)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"teamName":"platform"`) || !strings.Contains(got.Body.String(), `"role":"architect"`) {
		t.Fatalf("GET peers status=%d body=%s", got.Code, got.Body.String())
	}

	post := httptest.NewRequest(http.MethodPost, "/api/agent/peers/ask", strings.NewReader(`{"to":"architect","text":"Review this plan","sessionId":"session-7"}`)).WithContext(withIdentity(context.Background(), id, "user"))
	asked := httptest.NewRecorder()
	s.handleAgentAskPeer(asked, post)
	if asked.Code != http.StatusCreated || service.got.From.AgentID != from.ID || service.got.To.AgentID != to.ID || service.got.Owner != owner || service.got.TeamID != "team-id" || service.got.Origin.SessionID != "session-7" {
		t.Fatalf("POST peer ask status=%d request=%+v body=%s", asked.Code, service.got, asked.Body.String())
	}
	selfByRole := httptest.NewRequest(http.MethodPost, "/api/agent/peers/ask", strings.NewReader(`{"to":"developer","text":"This role wins over the matching agent name."}`)).WithContext(withIdentity(context.Background(), id, "user"))
	refused := httptest.NewRecorder()
	s.handleAgentAskPeer(refused, selfByRole)
	if refused.Code != http.StatusBadRequest {
		t.Fatalf("role did not take precedence over peer name: status=%d body=%s", refused.Code, refused.Body.String())
	}
}

func TestAgentPeersDistinguishesMissingTeamFromReadFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code int
		text string
	}{
		{name: "not in a team", err: teams.ErrNotInTeam, code: http.StatusNotFound, text: "You aren't in a team. Your owner adds you on the Teams page."},
		{name: "read failed", err: errors.New("temporary error"), code: http.StatusServiceUnavailable, text: "couldn't read your team"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k8s, dyn, _ := newAPIKeyE2EClients(t)
			store := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
			p := instances.NewProvisioner(k8s, dyn, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)
			spec := instances.StoredSpec{Name: "worker", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice"}
			if err := store.Reserve(context.Background(), spec, "test"); err != nil {
				t.Fatal(err)
			}
			s := &Server{provisioner: p, chatEnabled: true, chat: &askChatService{}, teamLookup: fixedAgentTeam{err: tc.err}}
			r := httptest.NewRequest(http.MethodGet, "/api/agent/peers", nil).WithContext(withIdentity(context.Background(), Identity{Subject: spec.Owner, Via: "api-key", APIKeyScope: "instance", Instance: spec.ID}, "user"))
			w := httptest.NewRecorder()
			s.handleAgentPeers(w, r)
			if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.text) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}
