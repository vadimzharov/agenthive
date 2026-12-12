package instances

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/credentials"
	"k8s.io/client-go/kubernetes/fake"
)

// fakeCredKinds is a CredentialReader that only answers CredentialKind.
type fakeCredKinds map[string]string

func (f fakeCredKinds) SSHMaterial(context.Context, string) (map[string]string, error) {
	return nil, nil
}
func (f fakeCredKinds) EnvMaterial(context.Context, []string) (map[string]string, error) {
	return nil, nil
}
func (f fakeCredKinds) MergedDockerConfigJSON(context.Context, []string) (string, error) {
	return "", nil
}
func (f fakeCredKinds) FileMaterials(context.Context, []string) ([]credentials.FileMaterial, error) {
	return nil, nil
}
func (f fakeCredKinds) CredentialKind(_ context.Context, name string) (string, error) {
	return f[name], nil
}
func (f fakeCredKinds) CredentialByID(_ context.Context, id string) (CredentialMetadata, bool, error) {
	kind, ok := f[id]
	return CredentialMetadata{ID: id, Kind: kind}, ok, nil
}
func (f fakeCredKinds) CredentialByName(ctx context.Context, name string) (CredentialMetadata, bool, error) {
	return f.CredentialByID(ctx, name)
}
func (f fakeCredKinds) ResolveCredentialName(ctx context.Context, name string, _ []string) (CredentialMetadata, bool, error) {
	return f.CredentialByID(ctx, name)
}
func (f fakeCredKinds) AccessibleCredentialIDs(context.Context, string) ([]string, error) {
	ids := make([]string, 0, len(f))
	for id := range f {
		ids = append(ids, id)
	}
	return ids, nil
}

func TestValidateReferences(t *testing.T) {
	ctx := context.Background()
	skills := NewCustomSkillManager(fake.NewSimpleClientset(), "agenthive")
	if _, err := skills.Create(ctx, "lint", "lints", "body", SkillHiveDisplay{}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{
		creds:        fakeCredKinds{"key": "ssh", "tok": "env", "ghcr": "registry"},
		customSkills: skills,
	}
	cases := []struct {
		name                string
		ssh                 string
		env, reg, skillRefs []string
		wantErr             string
	}{
		{"nothing attached", "", nil, nil, nil, ""},
		{"all present", "key", []string{"tok"}, []string{"ghcr"}, []string{"lint"}, ""},
		{"missing ssh", "gone", nil, nil, nil, `SSH credential "gone" does not exist`},
		{"missing env", "", []string{"tok", "gone"}, nil, nil, `env credential "gone" does not exist`},
		{"missing registry", "", nil, []string{"gone"}, nil, `registry credential "gone" does not exist`},
		{"missing skill", "", nil, nil, []string{"gone"}, `custom skill "gone" does not exist`},
		{"wrong kind", "tok", nil, nil, nil, `SSH credential "tok" is of kind env, not ssh`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := p.validateReferences(ctx, c.ssh, c.env, c.reg, c.skillRefs)
			if c.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("got %v, want error containing %q", err, c.wantErr)
			}
		})
	}
}

func TestResolveCredentialReferencesAndAttachmentAuthorization(t *testing.T) {
	reader := migrationCredentialReader{byName: map[string]CredentialMetadata{
		"ssh-name": {ID: "bcdfghjklmnp", Name: "ssh-name", Kind: "ssh", Owner: "local:alice"},
		"env-name": {ID: "qrstvwxz2456", Name: "env-name", Kind: "env", Owner: "local:alice"},
	}}
	p := &Provisioner{creds: reader}
	sshID, envIDs, envNames, _, err := p.resolveCredentialReferences(context.Background(), "local:alice", "ssh-name", "", []string{"env-name"}, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sshID != "bcdfghjklmnp" || !reflect.DeepEqual(envIDs, []string{"qrstvwxz2456"}) || !reflect.DeepEqual(envNames, []string{"env-name"}) {
		t.Fatalf("resolved ids = %q, %v", sshID, envIDs)
	}
	ctx := WithActor(context.Background(), "local:alice")
	if err := p.authorizeCredentialAttachments(ctx, nil, sshID, envIDs, nil); err != nil {
		t.Fatalf("attach accessible refs: %v", err)
	}
	before := &StoredSpec{SSHCredentialID: sshID}
	reader.byName["ssh-name"] = CredentialMetadata{ID: sshID, Name: "ssh-name", Kind: "ssh", Owner: "local:bob"}
	if err := p.authorizeCredentialAttachments(ctx, before, sshID, nil, nil); err != nil {
		t.Fatalf("keep existing inaccessible ref: %v", err)
	}
	if err := p.authorizeCredentialAttachments(ctx, nil, sshID, nil, nil); err == nil {
		t.Fatal("expected newly attached inaccessible credential to be rejected")
	}
}

func TestResolveCredentialReferenceErrorsDoNotRevealForeignCredentials(t *testing.T) {
	reader := migrationCredentialReader{byName: map[string]CredentialMetadata{
		"alice-key": {ID: "bcdfghjklmnp", Name: "alice-key", Kind: "ssh", Owner: "local:alice"},
		"bob-key":   {ID: "qrstvwxz2456", Name: "bob-key", Kind: "ssh", Owner: "local:bob"},
	}}
	p := &Provisioner{creds: reader}
	_, _, _, _, err := p.resolveCredentialReferences(context.Background(), "local:alice", "", "qrstvwxz2456", nil, nil, nil, nil, nil)
	foreignErr := err
	_, _, _, _, err = p.resolveCredentialReferences(context.Background(), "local:alice", "", "zzzzzzzzzzzz", nil, nil, nil, nil, nil)
	unknownErr := err
	if foreignErr == nil || unknownErr == nil {
		t.Fatalf("foreign=%v unknown=%v, want errors", foreignErr, unknownErr)
	}
	if !strings.Contains(foreignErr.Error(), "qrstvwxz2456") || !strings.Contains(unknownErr.Error(), "zzzzzzzzzzzz") {
		t.Fatalf("errors should contain identifiers: foreign=%v unknown=%v", foreignErr, unknownErr)
	}
	wantTemplate := "ssh credential \"%s\" does not exist -- detach it or recreate it"
	if fmt.Sprintf(wantTemplate, "qrstvwxz2456") != foreignErr.Error() || fmt.Sprintf(wantTemplate, "zzzzzzzzzzzz") != unknownErr.Error() {
		t.Fatalf("errors should follow template: foreign=%v unknown=%v", foreignErr, unknownErr)
	}
	_, _, _, _, err = p.resolveCredentialReferences(context.Background(), "local:alice", "bob-key", "", nil, nil, nil, nil, nil)
	nameErr := err
	if nameErr == nil || fmt.Sprintf(wantTemplate, "bob-key") != nameErr.Error() {
		t.Fatalf("name=%v, want template error for bob-key", nameErr)
	}
	_, _, _, _, err = p.resolveCredentialReferences(context.Background(), "local:bob", "bob-key", "", nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("bob attaching bob-key: %v", err)
	}
}

func TestReferenceUsage(t *testing.T) {
	u := referenceUsage([]StoredSpec{
		{Name: "b", SSHCredentialID: "ssh-id", EnvCredentialIDs: []string{"env-id"}, FileCredentialIDs: []string{"file-id"}, Repos: []RepoSpec{{URL: "git@github.com:o/r.git"}}},
		{Name: "a", SSHCredentialID: "ssh-id", EnvCredentialIDs: []string{"env-id", "env-id"}, FileCredentialNames: []string{"file-name"}, DockerConfigCredentialIDs: []string{"registry-id"}},
		{Name: "c", RepoURL: " git@github.com:o/r/ "},
	})
	want := map[string][]string{"ssh-id": {"a", "b"}, "env-id": {"a", "b"}, "file-id": {"b"}, "file-name": {"a"}, "registry-id": {"a"}}
	if !reflect.DeepEqual(u.Credentials, want) {
		t.Fatalf("credentials usage = %v, want %v", u.Credentials, want)
	}
	if got := u.RepoURLs[RepoURLKey("git@github.com:o/r")]; !reflect.DeepEqual(got, []string{"b", "c"}) {
		t.Fatalf("repo usage = %v, want [b c]", got)
	}
}

func TestAdminKeepsAlreadyAttachedPersonalCredOnUpdate(t *testing.T) {
	reader := migrationCredentialReader{byName: map[string]CredentialMetadata{
		"alice-key": {ID: "bcdfghjklmnp", Name: "alice-key", Kind: "ssh", Owner: "local:alice"},
	}}
	p := &Provisioner{creds: reader}
	before := &StoredSpec{SSHCredentialID: "bcdfghjklmnp"}
	ctx := WithActor(context.Background(), "local:admin")
	if err := p.authorizeCredentialAttachments(ctx, before, "bcdfghjklmnp", nil, nil); err != nil {
		t.Fatalf("admin updating alice's instance, keeping her key: %v", err)
	}
}

func TestAdminAddingAnotherPersonalCredGetsError(t *testing.T) {
	reader := migrationCredentialReader{byName: map[string]CredentialMetadata{
		"alice-key": {ID: "bcdfghjklmnp", Name: "alice-key", Kind: "ssh", Owner: "local:alice"},
		"alice2":    {ID: "qrstvwxz2456", Name: "alice2", Kind: "ssh", Owner: "local:alice"},
	}}
	p := &Provisioner{creds: reader}
	before := &StoredSpec{SSHCredentialID: ""}
	ctx := WithActor(context.Background(), "local:admin")
	err := p.authorizeCredentialAttachments(ctx, before, "qrstvwxz2456", nil, nil)
	if err == nil {
		t.Fatal("admin adding alice's other key: want error")
	}
	if !strings.Contains(err.Error(), "qrstvwxz2456") || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("error should use #214 template: %v", err)
	}
	// Byte-identical to unknown ID
	unknownErr := fmt.Errorf("SSH credential %q does not exist -- detach it or recreate it", "qrstvwxz2456")
	if err.Error() != unknownErr.Error() {
		t.Fatalf("foreign=%q, unknown=%q — not byte-identical", err.Error(), unknownErr.Error())
	}
}

func TestUserEditsAfterUnshare(t *testing.T) {
	reader := migrationCredentialReader{byName: map[string]CredentialMetadata{
		"shared-cred": {ID: "bcdfghjklmnp", Name: "shared-cred", Kind: "ssh", Owner: "none:", Shared: false},
	}}
	p := &Provisioner{creds: reader}
	before := &StoredSpec{SSHCredentialID: "bcdfghjklmnp"}
	ctx := WithActor(context.Background(), "local:alice")
	// Credential is no longer shared, but already attached — should be accepted
	if err := p.authorizeCredentialAttachments(ctx, before, "bcdfghjklmnp", nil, nil); err != nil {
		t.Fatalf("alice editing after unshare: %v", err)
	}
}

func TestIDOnlyUpdateStoresNames(t *testing.T) {
	reader := migrationCredentialReader{byName: map[string]CredentialMetadata{
		"env1": {ID: "bcdfghjklmnp", Name: "env1", Kind: "env", Owner: "local:alice"},
		"env2": {ID: "qrstvwxz2456", Name: "env2", Kind: "env", Owner: "local:alice"},
		"reg1": {ID: "vwxz24567890", Name: "reg1", Kind: "registry", Owner: "local:alice"},
	}}
	p := &Provisioner{creds: reader}
	_, envIDs, envNames, registryIDs, err := p.resolveCredentialReferences(context.Background(), "local:alice", "", "", []string{"stale-name"}, []string{"bcdfghjklmnp", "qrstvwxz2456"}, nil, []string{"vwxz24567890"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(envIDs, []string{"bcdfghjklmnp", "qrstvwxz2456"}) {
		t.Fatalf("envIDs = %v", envIDs)
	}
	if !reflect.DeepEqual(envNames, []string{"env1", "env2"}) {
		t.Fatalf("envNames = %v", envNames)
	}
	if !reflect.DeepEqual(registryIDs, []string{"vwxz24567890"}) {
		t.Fatalf("registryIDs = %v", registryIDs)
	}
}

func TestSkillsOutdatedIgnoresMissingSkills(t *testing.T) {
	spec := StoredSpec{
		CustomSkills:        []string{"kept", "changed", "gone"},
		AppliedCustomSkills: map[string]string{"kept": "h1", "changed": "old", "gone": "h3"},
	}
	library := map[string]string{"kept": "h1", "changed": "new"}
	if got := computeSkillsOutdated(spec, library); !reflect.DeepEqual(got, []string{"changed"}) {
		t.Fatalf("outdated = %v, want [changed]", got)
	}
}

func TestProvisionerWithRealManager(t *testing.T) {
	ctx := context.Background()
	clientset := fake.NewSimpleClientset()
	ns := "agenthive"
	manager := credentials.NewManager(clientset, ns)

	// Create an env credential via the real manager
	cred, err := manager.Create(WithActor(ctx, "local:alice"), credentials.CreateRequest{
		Name:      "test-env",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"TOKEN": "dummy"},
	})
	if err != nil {
		t.Fatalf("create credential: %v", err)
	}

	// Verify the real manager implements the provisioner interfaces
	var reader CredentialMetadataReader = manager
	meta, found, err := reader.CredentialByID(ctx, cred.ID)
	if err != nil {
		t.Fatalf("CredentialByID: %v", err)
	}
	if !found || meta.ID != cred.ID {
		t.Fatalf("CredentialByID: found=%v, meta=%+v", found, meta)
	}

	// Test resolveCredentialReferences with real manager
	p := &Provisioner{creds: manager}
	accessibleIDs, err := reader.AccessibleCredentialIDs(WithActor(ctx, "local:alice"), "local:alice")
	if err != nil {
		t.Fatalf("AccessibleCredentialIDs: %v", err)
	}
	if len(accessibleIDs) == 0 {
		t.Fatal("expected accessible IDs for alice")
	}

	// Resolve env by ID
	_, envIDs, _, _, err := p.resolveCredentialReferences(ctx, "local:alice", "", "", nil, []string{cred.ID}, nil, nil, nil)
	if err != nil {
		t.Fatalf("resolveCredentialReferences: %v", err)
	}
	if len(envIDs) != 1 || envIDs[0] != cred.ID {
		t.Fatalf("resolved envIDs = %v, want [%s]", envIDs, cred.ID)
	}

	// Test authorizeCredentialAttachments with real manager
	if err := p.authorizeCredentialAttachments(WithActor(ctx, "local:alice"), nil, "", envIDs, nil); err != nil {
		t.Fatalf("authorizeCredentialAttachments: %v", err)
	}
}

func TestMigrationWithRealManager(t *testing.T) {
	ctx := context.Background()
	clientset := fake.NewSimpleClientset()
	ns := "agenthive"
	manager := credentials.NewManager(clientset, ns)

	// Create a none: credential
	cred, err := manager.Create(WithActor(ctx, ""), credentials.CreateRequest{
		Name:      "mig-env",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"TOKEN": "dummy"},
	})
	if err != nil {
		t.Fatalf("create credential: %v", err)
	}

	// Verify CredentialByNameForOwner works (used by migration)
	meta, found, err := manager.CredentialByNameForOwner(ctx, "mig-env", "none:")
	if err != nil {
		t.Fatalf("CredentialByNameForOwner: %v", err)
	}
	if !found || meta.ID != cred.ID {
		t.Fatalf("CredentialByNameForOwner: found=%v, meta=%+v", found, meta)
	}
}
