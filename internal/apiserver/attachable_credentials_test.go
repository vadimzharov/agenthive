package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
)

func TestAttachableCredentialListMatchesAttachAuthorization(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.authMode = AuthModeLocal
	s.configuredAdminUsers = []string{"admin"}
	admin := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), Identity{Subject: "local:admin"}, "admin")
	alice := withIdentity(actor.WithRole(actor.With(context.Background(), "local:alice"), "user"), Identity{Subject: "local:alice"}, "user")
	create := func(ctx context.Context, name string) string {
		t.Helper()
		cred, err := s.creds.Create(ctx, credentials.CreateRequest{Name: name, Kind: credentials.KindEnv, EnvValues: map[string]string{"KEY": "value"}})
		if err != nil {
			t.Fatal(err)
		}
		return cred.ID
	}
	own := create(admin, "admin-own")
	shared := create(admin, "shared")
	if _, err := s.creds.SetShared(admin, shared, true); err != nil {
		t.Fatal(err)
	}
	unowned := create(context.Background(), "unowned")
	foreign := create(alice, "alice-private")
	call := func(ctx context.Context, query string) (*httptest.ResponseRecorder, []credentialResponse) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/credentials"+query, nil).WithContext(ctx)
		w := httptest.NewRecorder()
		s.handleListCredentials(w, req)
		var rows []credentialResponse
		if w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
				t.Fatal(err)
			}
		}
		return w, rows
	}
	ids := func(rows []credentialResponse) map[string]bool {
		got := make(map[string]bool, len(rows))
		for _, row := range rows {
			got[row.ID] = true
		}
		return got
	}
	if w, rows := call(admin, "?attachable=true"); w.Code != http.StatusOK || len(rows) != 3 || !ids(rows)[own] || !ids(rows)[shared] || !ids(rows)[unowned] {
		t.Fatalf("admin attachable list = %d %v (%s)", w.Code, ids(rows), w.Body.String())
	} else {
		// Every option the picker returns must pass the same check used by agent creation.
		for _, row := range rows {
			envIDs := []string{row.ID}
			err := resolveCredentialRequestNames(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/instances", nil).WithContext(admin), s.creds, nil, new(string), new(string), &envIDs, new([]string), new([]string), new([]string), nil, nil)
			if err != nil {
				t.Errorf("attachable credential %q rejected by attach validation: %v", row.ID, err)
			}
		}
	}
	if w, rows := call(admin, ""); w.Code != http.StatusOK || len(rows) != 4 {
		t.Fatalf("plain admin list = %d, %d credentials (%s)", w.Code, len(rows), w.Body.String())
	}
	if w, rows := call(alice, "?attachable=true"); w.Code != http.StatusOK || len(rows) != 2 || !ids(rows)[shared] || !ids(rows)[foreign] {
		t.Fatalf("user attachable list = %d %v (%s)", w.Code, ids(rows), w.Body.String())
	}
	if w, rows := call(alice, ""); w.Code != http.StatusOK || len(rows) != 2 || !ids(rows)[shared] || !ids(rows)[foreign] {
		t.Fatalf("plain user list changed = %d %v (%s)", w.Code, ids(rows), w.Body.String())
	}
	instanceKey := withIdentity(actor.With(context.Background(), "local:alice"), Identity{Subject: "local:alice", Via: "api-key", APIKeyScope: "instance"}, "admin")
	if w, rows := call(instanceKey, "?attachable=true"); w.Code != http.StatusOK || len(rows) != 2 || !ids(rows)[shared] || !ids(rows)[foreign] {
		t.Fatalf("instance API key attachable list = %d %v (%s)", w.Code, ids(rows), w.Body.String())
	}
	adminInstanceKey := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), Identity{Subject: "local:admin", Via: "api-key", APIKeyScope: "instance"}, "admin")
	if w, rows := call(adminInstanceKey, ""); w.Code != http.StatusOK || len(rows) != 2 || !ids(rows)[own] || !ids(rows)[shared] || ids(rows)[foreign] {
		t.Fatalf("admin instance API key plain list = %d %v (%s)", w.Code, ids(rows), w.Body.String())
	}
	if w, rows := call(adminInstanceKey, "?attachable=true"); w.Code != http.StatusOK || len(rows) != 3 || !ids(rows)[unowned] || ids(rows)[foreign] {
		t.Fatalf("admin instance API key attachable list = %d %v (%s)", w.Code, ids(rows), w.Body.String())
	} else {
		// resolveCredentialRequestNames uses this same request context for
		// AccessibleCredentialIDs; preserve its admin attach authorization.
		for _, row := range rows {
			envIDs := []string{row.ID}
			if err := resolveCredentialRequestNames(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/instances", nil).WithContext(adminInstanceKey), s.creds, nil, new(string), new(string), &envIDs, new([]string), new([]string), new([]string), nil, nil); err != nil {
				t.Errorf("admin attachable credential %q rejected by attach validation: %v", row.ID, err)
			}
		}
	}
	if w, _ := call(admin, "?attachable=true&pullCandidates=true"); w.Code != http.StatusBadRequest {
		t.Fatalf("combined query status = %d, want 400: %s", w.Code, w.Body.String())
	}
}
