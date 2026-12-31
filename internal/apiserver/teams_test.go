package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/teams"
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
