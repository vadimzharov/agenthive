package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type fixedAgentTeam struct{ team *v1alpha1.Team }

func (f fixedAgentTeam) ForAgent(context.Context, string) (*v1alpha1.Team, error) { return f.team, nil }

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
	to := instances.StoredSpec{Name: "claude-1", ID: "bcdfghjklmnq", Namespace: "hive-bcdfghjklmnq", Owner: owner, AgentType: instances.AgentType("claude"), Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}}
	for _, spec := range []instances.StoredSpec{from, to} {
		if err := store.Reserve(context.Background(), spec, "test"); err != nil {
			t.Fatal(err)
		}
	}
	team := &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{UID: "team-id"}, Spec: v1alpha1.TeamSpec{Name: "platform", Owner: owner, Agents: []v1alpha1.TeamAgent{{AgentID: from.ID, Role: "developer"}, {AgentID: to.ID, Role: "architect", Description: "reviews designs"}}}}
	service := &askAgentTeamService{}
	s := &Server{provisioner: p, chatEnabled: true, chat: &askChatService{}, teams: service, teamLookup: fixedAgentTeam{team}}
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
	if asked.Code != http.StatusCreated || service.got.From.AgentID != from.ID || service.got.To.AgentID != to.ID || service.got.Owner != owner || service.got.Origin.SessionID != "session-7" {
		t.Fatalf("POST peer ask status=%d request=%+v body=%s", asked.Code, service.got, asked.Body.String())
	}
}
