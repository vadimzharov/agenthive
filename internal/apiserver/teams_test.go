package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/teams"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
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
