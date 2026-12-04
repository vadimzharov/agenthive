package apiserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestGetCredentialRefsAreCallerSpecific(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	adminCtx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), Identity{Subject: "local:admin"}, "admin")
	aliceCtx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:alice"), "user"), Identity{Subject: "local:alice"}, "user")
	shared, err := s.creds.Create(adminCtx, credentials.CreateRequest{Name: "team-env", Kind: credentials.KindEnv, EnvValues: map[string]string{"TOKEN": "do-not-return"}, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := s.creds.Create(adminCtx, credentials.CreateRequest{Name: "gone-env", Kind: credentials.KindEnv, EnvValues: map[string]string{"TOKEN": "do-not-return"}, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.creds.SetShared(adminCtx, shared.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := s.creds.Delete(adminCtx, deleted.ID); err != nil {
		t.Fatal(err)
	}
	spec := instances.StoredSpec{
		ID: "bcdfghjklmnp", Name: "credential-refs-test", Namespace: "hive-bcdfghjklmnp",
		Owner: "local:alice", EnvCredentialIDs: []string{shared.ID, deleted.ID},
		EnvCredentialNames: []string{"team-env", "gone-env"},
	}
	if err := s.store.Reserve(context.Background(), spec, "refs-request"); err != nil {
		t.Fatal(err)
	}
	get := func(ctx context.Context) []instances.CredentialReference {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/instances/"+spec.ID, nil).WithContext(ctx)
		r.SetPathValue("id", spec.ID)
		w := httptest.NewRecorder()
		s.handleGet(w, r)
		if w.Code != 200 {
			t.Fatalf("GET status %d: %s", w.Code, w.Body.String())
		}
		var got instances.Instance
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(w.Body.String(), "do-not-return") {
			t.Fatal("credential value leaked in instance response")
		}
		return got.CredentialRefs
	}
	refs := get(aliceCtx)
	if len(refs) != 2 || refs[0].State != "notShared" || refs[0].Name != "team-env" || refs[1].State != "deleted" || refs[1].Name != "gone-env" {
		t.Fatalf("user credential refs = %#v", refs)
	}
	refs = get(adminCtx)
	if len(refs) != 2 || refs[0].State != "available" || refs[1].State != "deleted" {
		t.Fatalf("admin credential refs = %#v", refs)
	}
}
