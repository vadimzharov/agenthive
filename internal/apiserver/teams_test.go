package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/teams"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestTeamsRequireChatAndSignIn(t *testing.T) {
	for _, tc := range []struct {
		name        string
		chatEnabled bool
		authMode    AuthMode
	}{
		{name: "chat off", chatEnabled: false, authMode: AuthModeLocal},
		{name: "sign-in off", chatEnabled: true, authMode: AuthModeNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t).Server
			s.chatEnabled, s.authMode = tc.chatEnabled, tc.authMode
			w := httptest.NewRecorder()
			s.handleListTeams(w, httptest.NewRequest(http.MethodGet, "/api/teams", nil))
			if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "chat.enabled") {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func TestTeamsListAndReadAreOwnerScoped(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-alice", Namespace: testNS}, Spec: v1alpha1.TeamSpec{Name: "alice team", Owner: "local:alice"}},
		&v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-bob", Namespace: testNS}, Spec: v1alpha1.TeamSpec{Name: "bob team", Owner: "local:bob"}},
	).Build()
	s := newTestServer(t).Server
	s.teamStore = teams.NewStore(client, testNS)
	s.chatEnabled, s.authMode = true, AuthModeLocal

	userReq := httptest.NewRequest(http.MethodGet, "/api/teams", nil)
	userReq = userReq.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
	w := httptest.NewRecorder()
	s.handleListTeams(w, userReq)
	var userTeams []teamResponse
	if err := json.Unmarshal(w.Body.Bytes(), &userTeams); err != nil || w.Code != http.StatusOK || len(userTeams) != 1 || userTeams[0].Owner != "local:alice" {
		t.Fatalf("user teams=%+v status=%d err=%v body=%s", userTeams, w.Code, err, w.Body.String())
	}

	foreignReq := httptest.NewRequest(http.MethodGet, "/api/teams/bob", nil)
	foreignReq.SetPathValue("id", "bob")
	foreignReq = foreignReq.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
	w = httptest.NewRecorder()
	s.handleGetTeam(w, foreignReq)
	if w.Code != http.StatusNotFound {
		t.Fatalf("foreign team status=%d body=%s", w.Code, w.Body.String())
	}

	adminReq := httptest.NewRequest(http.MethodGet, "/api/teams?owner=local%3Abob", nil)
	adminReq = adminReq.WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin"}, "admin"))
	w = httptest.NewRecorder()
	s.handleListTeams(w, adminReq)
	var adminTeams []teamResponse
	if err := json.Unmarshal(w.Body.Bytes(), &adminTeams); err != nil || w.Code != http.StatusOK || len(adminTeams) != 1 || adminTeams[0].Owner != "local:bob" {
		t.Fatalf("admin teams=%+v status=%d err=%v body=%s", adminTeams, w.Code, err, w.Body.String())
	}
}

func TestTeamsDenyAgentAPIKey(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t).Server
	s.chatEnabled, s.authMode = true, AuthModeLocal
	s.teamStore = teams.NewStore(fake.NewClientBuilder().WithScheme(scheme).Build(), testNS)
	r := httptest.NewRequest(http.MethodGet, "/api/teams", nil)
	r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "agent:abc", Via: "api-key", APIKeyScope: "instance"}, "user"))
	w := httptest.NewRecorder()
	s.handleListTeams(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "agent API keys") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func teamTestServer(t *testing.T, objects ...*v1alpha1.Team) *testServer {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	clientObjects := make([]client.Object, len(objects))
	for i := range objects {
		clientObjects[i] = objects[i]
	}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(clientObjects...).Build()
	ts := newTestServer(t)
	ts.teamStore = teams.NewStore(client, testNS)
	ts.chatEnabled, ts.authMode = true, AuthModeLocal
	return ts
}

func teamRequestFor(owner, role string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/teams", strings.NewReader(`{"name":"Alpha","agents":`+role+`}`))
	return r.WithContext(withIdentity(context.Background(), Identity{Subject: owner}, "user"))
}

func TestTeamsHTTPCreateChangeDeleteAndCaseInsensitiveName(t *testing.T) {
	ts := teamTestServer(t)
	w := httptest.NewRecorder()
	ts.handleCreateTeam(w, teamRequestFor("local:alice", "[]"))
	if w.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var created teamResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.Name != "Alpha" || created.ID == "" {
		t.Fatalf("created=%+v err=%v body=%s", created, err, w.Body.String())
	}

	duplicate := httptest.NewRequest(http.MethodPost, "/api/teams", strings.NewReader(`{"name":"aLPHa","agents":[]}`))
	duplicate = duplicate.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
	w = httptest.NewRecorder()
	ts.handleCreateTeam(w, duplicate)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"name-used"`) {
		t.Fatalf("case-insensitive duplicate status=%d body=%s", w.Code, w.Body.String())
	}

	update := httptest.NewRequest(http.MethodPut, "/api/teams/"+created.ID, strings.NewReader(`{"name":"Renamed","agents":[]}`))
	update.SetPathValue("id", created.ID)
	update = update.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
	w = httptest.NewRecorder()
	ts.handleUpdateTeam(w, update)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"Renamed"`) {
		t.Fatalf("update status=%d body=%s", w.Code, w.Body.String())
	}

	remove := httptest.NewRequest(http.MethodDelete, "/api/teams/"+created.ID, nil)
	remove.SetPathValue("id", created.ID)
	remove = remove.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
	w = httptest.NewRecorder()
	ts.handleDeleteTeam(w, remove)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestTeamsHTTPForeignOwnerAndAdminAccess(t *testing.T) {
	team := &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-bob", Namespace: testNS}, Spec: v1alpha1.TeamSpec{Name: "Bob Team", Owner: "local:bob"}}
	ts := teamTestServer(t, team)
	request := func(method, owner, role string) *http.Request {
		r := httptest.NewRequest(method, "/api/teams/bob", strings.NewReader(`{"name":"changed","agents":[]}`))
		r.SetPathValue("id", "bob")
		return r.WithContext(withIdentity(context.Background(), Identity{Subject: owner}, role))
	}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		w := httptest.NewRecorder()
		switch method {
		case http.MethodGet:
			ts.handleGetTeam(w, request(method, "local:alice", "user"))
		case http.MethodPut:
			ts.handleUpdateTeam(w, request(method, "local:alice", "user"))
		case http.MethodDelete:
			ts.handleDeleteTeam(w, request(method, "local:alice", "user"))
		}
		if w.Code != http.StatusNotFound {
			t.Errorf("foreign %s status=%d body=%s", method, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	ts.handleGetTeam(w, request(http.MethodGet, "local:admin", "admin"))
	if w.Code != http.StatusOK {
		t.Fatalf("admin read status=%d body=%s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	ts.handleUpdateTeam(w, request(http.MethodPut, "local:admin", "admin"))
	if w.Code != http.StatusNotFound {
		t.Fatalf("admin update status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestTeamsHTTPValidationErrorsIncludeCodes(t *testing.T) {
	tests := []struct {
		name, body, code string
		status           int
	}{
		{"name required", `{"name":" ","agents":[]}`, "name-used", http.StatusBadRequest},
		{"invalid role", `{"name":"Alpha","agents":[{"agentId":"missing","role":"Bad Role"}]}`, "role-invalid", http.StatusBadRequest},
		{"role used", `{"name":"Alpha","agents":[{"agentId":"agent-one","role":"dev"},{"agentId":"agent-two","role":"dev"}]}`, "role-used", http.StatusBadRequest},
		{"not found", `{"name":"Alpha","agents":[{"agentId":"missing","role":"dev"}]}`, "not-found", http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ts := teamTestServer(t)
			if tc.code == "role-used" {
				addTeamsTestAgent(t, ts, "agent-one", "One", "local:alice", "", "", true)
				addTeamsTestAgent(t, ts, "agent-two", "Two", "local:alice", "", "", true)
			}
			r := httptest.NewRequest(http.MethodPost, "/api/teams", strings.NewReader(tc.body))
			r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
			w := httptest.NewRecorder()
			ts.handleCreateTeam(w, r)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), `"code":"`+tc.code+`"`) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func addTeamsTestAgent(t *testing.T, ts *testServer, id, name, owner, mode, parent string, chat bool) {
	t.Helper()
	caps := map[string]json.RawMessage{}
	if chat {
		caps["chat"] = json.RawMessage(`{}`)
	}
	spec := instances.StoredSpec{Name: name, ID: id, Namespace: "hive-" + id, Owner: owner, Mode: mode, ParentID: parent, Capabilities: caps}
	if err := ts.store.Reserve(context.Background(), spec, "teams-test"); err != nil {
		t.Fatalf("reserve agent %s: %v", id, err)
	}
}

func TestTeamsHTTPAgentValidationCodes(t *testing.T) {
	cases := []struct {
		name, code, mode, parent string
		chat                     bool
		member                   bool
		status                   int
	}{
		{name: "chat required", code: "chat-required", chat: false, status: http.StatusBadRequest},
		{name: "in other team", code: "in-other-team", chat: true, member: true, status: http.StatusBadRequest},
		{name: "not persistent", code: "not-persistent", mode: "task", chat: true, status: http.StatusBadRequest},
		{name: "child agent", code: "child-agent", parent: "parent-id", chat: true, status: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var objects []*v1alpha1.Team
			if tc.member {
				objects = append(objects, &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-other", Namespace: testNS}, Spec: v1alpha1.TeamSpec{Name: "Other", Owner: "local:alice", Agents: []v1alpha1.TeamAgent{{AgentID: "agent-one", Role: "reviewer"}}}})
			}
			ts := teamTestServer(t, objects...)
			addTeamsTestAgent(t, ts, "agent-one", "One", "local:alice", tc.mode, tc.parent, tc.chat)
			r := httptest.NewRequest(http.MethodPost, "/api/teams", strings.NewReader(`{"name":"Alpha","agents":[{"agentId":"agent-one","role":"dev"}]}`))
			r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
			w := httptest.NewRecorder()
			ts.handleCreateTeam(w, r)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), `"code":"`+tc.code+`"`) || !strings.Contains(w.Body.String(), `"agentId":"agent-one"`) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func TestTeamsHTTPTooManyAgentsCode(t *testing.T) {
	var agents strings.Builder
	agents.WriteByte('[')
	for i := 0; i < 21; i++ {
		if i > 0 {
			agents.WriteByte(',')
		}
		agents.WriteString(`{"agentId":"x","role":"dev"}`)
	}
	agents.WriteByte(']')
	ts := teamTestServer(t)
	r := httptest.NewRequest(http.MethodPost, "/api/teams", strings.NewReader(`{"name":"Alpha","agents":`+agents.String()+`}`))
	r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
	w := httptest.NewRecorder()
	ts.handleCreateTeam(w, r)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"too-many"`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestTeamsCandidatesFilterAndAnnotateAgents(t *testing.T) {
	team := &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-owned", Namespace: testNS}, Spec: v1alpha1.TeamSpec{Name: "Owned", Owner: "local:alice", Agents: []v1alpha1.TeamAgent{{AgentID: "member", Role: "dev"}}}}
	ts := teamTestServer(t, team)
	addTeamsTestAgent(t, ts, "task", "Task", "local:alice", "task", "", true)
	addTeamsTestAgent(t, ts, "child", "Child", "local:alice", "", "parent", true)
	addTeamsTestAgent(t, ts, "foreign", "Foreign", "local:bob", "", "", true)
	addTeamsTestAgent(t, ts, "member", "Member", "local:alice", "", "", true)
	addTeamsTestAgent(t, ts, "legacy", "Legacy", "local:alice", "", "", true)
	r := httptest.NewRequest(http.MethodGet, "/api/teams/candidates", nil)
	r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
	w := httptest.NewRecorder()
	ts.handleTeamCandidates(w, r)
	var candidates []teamCandidateResponse
	if err := json.Unmarshal(w.Body.Bytes(), &candidates); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status=%d candidates=%+v err=%v body=%s", w.Code, candidates, err, w.Body.String())
	}
	byID := map[string]teamCandidateResponse{}
	for _, candidate := range candidates {
		byID[candidate.AgentID] = candidate
	}
	if _, ok := byID["task"]; ok {
		t.Fatal("task agent offered as candidate")
	}
	if _, ok := byID["foreign"]; ok {
		t.Fatal("other owner's agent offered as candidate")
	}
	if byID["child"].Reason == "" || byID["member"].TeamID != "owned" || byID["legacy"].AgentID != "legacy" {
		t.Fatalf("candidate metadata=%+v", byID)
	}
}

func TestTeamsHTTPKubernetesAgentListErrorIs500(t *testing.T) {
	ts := teamTestServer(t)
	ts.dyn.PrependReactor("list", "agentinstances", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("temporary Kubernetes list failure")
	})
	r := httptest.NewRequest(http.MethodPost, "/api/teams", strings.NewReader(`{"name":"Alpha","agents":[{"agentId":"agent-one","role":"dev"}]}`))
	r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
	w := httptest.NewRecorder()
	ts.handleCreateTeam(w, r)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

// After Update the agent keeps its old ah until it restarts.
func TestTeamAgentShowsWhatIsLeftToDo(t *testing.T) {
	for _, test := range []struct {
		name            string
		instance        instances.Instance
		update, restart bool
	}{
		{name: "current"},
		{name: "older ah", instance: instances.Instance{UpdateAvailable: &instances.UpdateAvailable{Reasons: []string{"AgentHive CLI 1.2.0 → 1.3.0"}}}, update: true},
		{name: "other update", instance: instances.Instance{UpdateAvailable: &instances.UpdateAvailable{Reasons: []string{"Agent image changed"}}}},
		{name: "updated, not restarted", instance: instances.Instance{RestartState: instances.RestartState{RestartPending: true}}, restart: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.instance.Spec.ID = "a1"
			team := v1alpha1.Team{Spec: v1alpha1.TeamSpec{Agents: []v1alpha1.TeamAgent{{AgentID: "a1", Role: "developer"}}}}
			got := (&Server{}).teamResponse(team, []*instances.Instance{&test.instance})
			if len(got.Agents) != 1 || got.Agents[0].NeedsUpdate != test.update || got.Agents[0].NeedsRestart != test.restart {
				t.Fatalf("agents = %+v", got.Agents)
			}
		})
	}
}
