package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

// A bare terminal/browser URL that uses the deprecated name form
// (/api/instances/<name>/terminal/, what v0.5.1 bookmarks and open tabs
// hold) must redirect to the ID form: the tokenized handler resolves
// instances by ID only, so a redirect that kept the name 404'd after the
// v0.5.1 -> v0.5.2 upgrade.
func TestProxyRedirectUsesInstanceID(t *testing.T) {
	s := newTestServer(t)
	s.proxyTokenKey = []byte("0123456789abcdef0123456789abcdef")
	s.authMode = AuthModeNone
	spec := instances.StoredSpec{
		Name:         "my-agent",
		ID:           "bcd245fgh678",
		Namespace:    "hive-bcd245fgh678",
		Owner:        "none:",
		Mode:         "persistent",
		WorkloadName: "opencode-01",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	ctx := withIdentity(context.Background(), Identity{Subject: "none:"}, "admin")

	cases := []struct {
		kind    string
		handler func(http.ResponseWriter, *http.Request)
	}{
		{"terminal", s.handleInstanceTerminal},
		{"browser", s.handleInstanceBrowser},
	}
	for _, tc := range cases {
		for _, param := range []string{spec.Name, spec.ID} {
			t.Run(tc.kind+"/"+param, func(t *testing.T) {
				r := httptest.NewRequest("GET", "/api/instances/"+param+"/"+tc.kind+"/", nil).WithContext(ctx)
				r.SetPathValue("id", param)
				w := httptest.NewRecorder()
				tc.handler(w, r)
				if w.Code != http.StatusFound {
					t.Fatalf("status = %d, want 302 (body %q)", w.Code, w.Body.String())
				}
				loc := w.Header().Get("Location")
				want := "/api/instances/" + spec.ID + "/" + tc.kind + "/t/"
				if !strings.HasPrefix(loc, want) || !strings.HasSuffix(loc, "/") {
					t.Fatalf("Location = %q, want %s<token>/", loc, want)
				}
				_, tok, _, ok := extractProxyTokenPath(loc)
				if !ok {
					t.Fatalf("no token in %q", loc)
				}
				claims, err := ValidateProxyToken(s.proxyTokenKey, tok)
				if err != nil {
					t.Fatalf("token: %v", err)
				}
				if claims.InstanceID != spec.ID {
					t.Fatalf("token bound to %q, want %q", claims.InstanceID, spec.ID)
				}
			})
		}
	}
}

// The terminal redirect must carry the tab name over: ttyd takes ?arg=
// from the WebSocket URL its page derives from the page's own query, so
// dropping it here attached every tab to the default "agent" session.
func TestTerminalRedirectKeepsSessionArg(t *testing.T) {
	s := newTestServer(t)
	s.proxyTokenKey = []byte("0123456789abcdef0123456789abcdef")
	s.authMode = AuthModeNone
	spec := instances.StoredSpec{Name: "tabs", ID: "bcd245fgh679", Namespace: "hive-bcd245fgh679", Owner: "none:", Mode: "persistent", WorkloadName: "codex-01"}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	ctx := withIdentity(context.Background(), Identity{Subject: "none:"}, "admin")
	for query, wantSuffix := range map[string]string{"?arg=tab-2": "/?arg=tab-2", "": "/"} {
		r := httptest.NewRequest("GET", "/api/instances/"+spec.ID+"/terminal/"+query, nil).WithContext(ctx)
		r.SetPathValue("id", spec.ID)
		w := httptest.NewRecorder()
		s.handleInstanceTerminal(w, r)
		loc := w.Header().Get("Location")
		if w.Code != http.StatusFound || !strings.HasSuffix(loc, wantSuffix) || strings.Count(loc, "?") > 1 {
			t.Fatalf("query %q: %d Location %q, want suffix %q", query, w.Code, loc, wantSuffix)
		}
	}
}
