package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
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

func TestCredentialRefsRepairNamesForEveryKind(t *testing.T) {
	metadata := map[string]credentials.CredentialMetadata{
		"ssh-id":      {ID: "ssh-id", Name: "ssh-display", Kind: "ssh", Owner: "local:alice"},
		"env-id":      {ID: "env-id", Name: "env-display", Kind: "env", Owner: "local:alice"},
		"file-id":     {ID: "file-id", Name: "file-display", Kind: "file", Owner: "local:alice"},
		"registry-id": {ID: "registry-id", Name: "registry-display", Kind: "registry", Owner: "local:alice"},
	}
	spec := instances.StoredSpec{
		SSHCredentialID:           "ssh-id",
		EnvCredentialIDs:          []string{"env-id"},
		FileCredentialIDs:         []string{"file-id"},
		DockerConfigCredentialIDs: []string{"registry-id"},
	}
	refs := credentialRefsForSpec(spec, metadata, "local:alice", false)
	want := map[string]string{"ssh": "ssh-display", "env": "env-display", "file": "file-display", "registry": "registry-display"}
	if len(refs) != len(want) {
		t.Fatalf("got %d refs, want %d: %#v", len(refs), len(want), refs)
	}
	for _, ref := range refs {
		if name := want[ref.Kind]; ref.Name != name || name == "" {
			t.Errorf("%s name = %q, want %q", ref.Kind, ref.Name, name)
		}
	}
}

func TestCredentialRefsDoNotRepairInvisibleName(t *testing.T) {
	meta := credentials.CredentialMetadata{ID: "private-id", Name: "private-display", Kind: "env", Owner: "local:bob"}
	refs := credentialRefsForSpec(instances.StoredSpec{EnvCredentialIDs: []string{meta.ID}, EnvCredentialNames: []string{meta.ID}}, map[string]credentials.CredentialMetadata{meta.ID: meta}, "local:alice", false)
	if len(refs) != 1 || refs[0].State != "notShared" || refs[0].Name != meta.ID {
		t.Fatalf("invisible credential ref = %#v", refs)
	}
}

func TestAdminCredentialRefsIncludeAgentOwnerCredentialsOnly(t *testing.T) {
	metadata := map[string]credentials.CredentialMetadata{
		"ssh-id":      {ID: "ssh-id", Name: "alice-ssh", Kind: "ssh", Owner: "local:alice"},
		"env-id":      {ID: "env-id", Name: "alice-env", Kind: "env", Owner: "local:alice", EnvKeys: []string{"ALICE_TOKEN"}},
		"file-id":     {ID: "file-id", Name: "alice-file", Kind: "file", Owner: "local:alice"},
		"registry-id": {ID: "registry-id", Name: "alice-registry", Kind: "registry", Owner: "local:alice"},
		"other-id":    {ID: "other-id", Name: "other-private", Kind: "env", Owner: "local:bob"},
		"shared-id":   {ID: "shared-id", Name: "shared", Kind: "env", Owner: "local:bob", Shared: true},
	}
	spec := instances.StoredSpec{
		Owner: "local:alice", SSHCredentialID: "ssh-id",
		EnvCredentialIDs:   []string{"env-id", "other-id", "shared-id"},
		EnvCredentialNames: []string{"env-id", "other-id", "shared-id"},
		FileCredentialIDs:  []string{"file-id"}, FileCredentialNames: []string{"file-id"},
		DockerConfigCredentialIDs: []string{"registry-id"}, DockerConfigCredentialNames: []string{"registry-id"},
	}
	refs := credentialRefsForSpec(spec, metadata, "local:admin", true)
	want := map[string]instances.CredentialReference{
		"ssh":       {ID: "ssh-id", Name: "alice-ssh", Kind: "ssh", State: "available"},
		"env-id":    {ID: "env-id", Name: "alice-env", Kind: "env", State: "available"},
		"file":      {ID: "file-id", Name: "alice-file", Kind: "file", State: "available"},
		"registry":  {ID: "registry-id", Name: "alice-registry", Kind: "registry", State: "available"},
		"other-id":  {ID: "other-id", Name: "other-id", Kind: "env", State: "notShared"},
		"shared-id": {ID: "shared-id", Name: "shared", Kind: "env", State: "available"},
	}
	if len(refs) != len(want) {
		t.Fatalf("got %d refs, want %d: %#v", len(refs), len(want), refs)
	}
	for _, ref := range refs {
		key := ref.ID
		if ref.Kind == "ssh" || ref.Kind == "file" || ref.Kind == "registry" {
			key = ref.Kind
		}
		expected := want[key]
		if ref.ID != expected.ID || ref.Name != expected.Name || ref.Kind != expected.Kind || ref.State != expected.State {
			t.Errorf("ref %#v, want %#v", ref, expected)
		}
		if key == "env-id" && !reflect.DeepEqual(ref.EnvKeys, []string{"ALICE_TOKEN"}) {
			t.Errorf("admin viewing owner's env keys = %#v", ref.EnvKeys)
		}
		if key == "other-id" && len(ref.EnvKeys) != 0 {
			t.Errorf("third-party unshared env keys = %#v, want none", ref.EnvKeys)
		}
	}
	userRefs := credentialRefsForSpec(spec, metadata, "local:alice", false)
	for _, ref := range userRefs {
		if ref.ID == "env-id" && (ref.State != "available" || ref.Name != "alice-env") {
			t.Errorf("owner's personal credential ref = %#v", ref)
		} else if ref.ID == "env-id" && !reflect.DeepEqual(ref.EnvKeys, []string{"ALICE_TOKEN"}) {
			t.Errorf("owner's personal env keys = %#v", ref.EnvKeys)
		}
	}
}

func TestCredentialRefsExposeEnvKeysOnlyWhenAvailable(t *testing.T) {
	metadata := map[string]credentials.CredentialMetadata{
		"owned":   {ID: "owned", Name: "owned", Kind: "env", Owner: "local:alice", EnvKeys: []string{"OWNER_KEY"}},
		"foreign": {ID: "foreign", Name: "foreign", Kind: "env", Owner: "local:bob", EnvKeys: []string{"PRIVATE_KEY"}},
	}
	spec := instances.StoredSpec{Owner: "local:alice", EnvCredentialIDs: []string{"owned", "foreign", "deleted"}}
	refs := credentialRefsForSpec(spec, metadata, "local:alice", false)
	want := []instances.CredentialReference{
		{ID: "owned", Name: "owned", Kind: "env", State: "available", EnvKeys: []string{"OWNER_KEY"}},
		{ID: "foreign", Name: "foreign", Kind: "env", State: "notShared"},
		{ID: "deleted", Name: "deleted", Kind: "env", State: "deleted"},
	}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("credential refs = %#v, want %#v", refs, want)
	}
}

func TestCreateWithEnvCredentialIDsReturnsNameOnGet(t *testing.T) {
	s := newTestServer(t)
	ctx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:alice"), "user"), Identity{Subject: "local:alice"}, "user")
	s.creds = credentials.NewManager(s.k8s, testNS)
	settings := instances.NewAgentSettingsStore(s.k8s, testNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	cfg := instances.DefaultConfig()
	s.provisioner = instances.NewProvisioner(s.k8s, s.dyn, nil, nil, s.store, s.creds, settings, nil, cfg, nil)
	s.provisioner.SetInstanceChangeNotifier(s.instanceWaitHub.notify)
	cred, err := s.creds.Create(ctx, credentials.CreateRequest{Name: "created-env", Kind: credentials.KindEnv, EnvValues: map[string]string{"TOKEN": "write-only"}})
	if err != nil {
		t.Fatal(err)
	}
	s.mux.HandleFunc("POST /api/instances", s.handleCreate)
	r := httptest.NewRequest("POST", "/api/instances", strings.NewReader(`{"name":"env-id-create","agentType":"claude","envCredentialIds":["`+cred.ID+`"]}`)).WithContext(ctx)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	if w.Code != 201 && w.Code != 202 {
		t.Fatalf("create status %d: %s", w.Code, w.Body.String())
	}
	var created instances.Instance
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.Spec.EnvCredentialNames) != 1 || created.Spec.EnvCredentialNames[0] != "created-env" {
		t.Fatalf("stored env credential names = %#v", created.Spec.EnvCredentialNames)
	}
	getCtx := ctx
	get := httptest.NewRequest("GET", "/api/instances/"+created.Spec.ID, nil).WithContext(getCtx)
	get.SetPathValue("id", created.Spec.ID)
	w = httptest.NewRecorder()
	s.handleGet(w, get)
	if w.Code != 200 {
		t.Fatalf("GET status %d: %s", w.Code, w.Body.String())
	}
	var got instances.Instance
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.CredentialRefs) != 1 || got.CredentialRefs[0].Name != "created-env" {
		t.Fatalf("GET credential refs = %#v", got.CredentialRefs)
	}
	if strings.Contains(w.Body.String(), "write-only") {
		t.Fatal("credential value leaked in GET response")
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
