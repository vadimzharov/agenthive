package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"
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

func TestListCredentialRefsUsesOneMetadataList(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	ctx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), Identity{Subject: "local:admin"}, "admin")
	cred, err := s.creds.Create(ctx, credentials.CreateRequest{Name: "list-env", Kind: credentials.KindEnv, EnvValues: map[string]string{"TOKEN": "secret"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		spec := instances.StoredSpec{ID: []string{"bcdfghjklmnp", "bcdfghjklmnq", "bcdfghjklmnr"}[i], Name: []string{"list-credential-refs-a", "list-credential-refs-b", "list-credential-refs-c"}[i], Namespace: []string{"hive-bcdfghjklmnp", "hive-bcdfghjklmnq", "hive-bcdfghjklmnr"}[i], Owner: "local:admin", EnvCredentialIDs: []string{cred.ID}}
		if err := s.store.Reserve(context.Background(), spec, "refs-list"); err != nil {
			t.Fatal(err)
		}
	}
	s.k8s.ClearActions()
	r := httptest.NewRequest("GET", "/api/instances", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	s.handleList(w, r)
	if w.Code != 200 {
		t.Fatalf("list status %d: %s", w.Code, w.Body.String())
	}
	var configMapLists, configMapGets int
	for _, action := range s.k8s.Actions() {
		if action.GetResource().Resource != "configmaps" || !strings.Contains(action.(ktesting.ListAction).GetListRestrictions().Labels.String(), "app.kubernetes.io/managed-by=agenthive") {
			continue
		}
		switch action.GetVerb() {
		case "list":
			configMapLists++
		case "get":
			configMapGets++
		}
	}
	if configMapLists != 1 || configMapGets != 0 {
		t.Fatalf("credential metadata actions: ConfigMap lists=%d gets=%d", configMapLists, configMapGets)
	}
}

func TestListSucceedsWhenCredentialMetadataFails(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	ctx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), Identity{Subject: "local:admin"}, "admin")
	spec := instances.StoredSpec{ID: "bcdfghjklmnp", Name: "list-credential-error", Namespace: "hive-bcdfghjklmnp", Owner: "local:admin"}
	if err := s.store.Reserve(context.Background(), spec, "refs-error"); err != nil {
		t.Fatal(err)
	}
	s.k8s.PrependReactor("list", "configmaps", func(action ktesting.Action) (bool, runtime.Object, error) {
		listAction, ok := action.(ktesting.ListAction)
		if !ok || !strings.Contains(listAction.GetListRestrictions().Labels.String(), "app.kubernetes.io/managed-by=agenthive") {
			return false, nil, nil
		}
		return true, nil, errors.New("credential store unavailable")
	})
	r := httptest.NewRequest("GET", "/api/instances", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	s.handleList(w, r)
	if w.Code != 200 {
		t.Fatalf("list status %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "credentialRefs") {
		t.Fatalf("credentialRefs present after metadata failure: %s", w.Body.String())
	}
}
