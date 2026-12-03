package credentials

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/internal/actor"
)

func TestCreateUsesIDAndOwnerMetadata(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	ctx := actor.WithRole(actor.With(context.Background(), "local:alice"), "admin")
	created, err := manager.Create(ctx, CreateRequest{Name: "deploy-key", Kind: KindEnv, EnvValues: map[string]string{"TOKEN": "secret"}, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.ID) != idLength {
		t.Fatalf("ID length = %d, want %d", len(created.ID), idLength)
	}
	for _, char := range created.ID {
		if !containsRune(idAlphabet, char) {
			t.Fatalf("ID %q contains invalid character %q", created.ID, char)
		}
	}
	if created.Owner != "local:alice" || !created.Shared {
		t.Fatalf("metadata = %#v, want owner local:alice and shared", created)
	}
	cm, err := client.CoreV1().ConfigMaps("agenthive").Get(context.Background(), objectName(created.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var parsed Credential
	if err := json.Unmarshal([]byte(cm.Data[metaKey]), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.ID != created.ID || parsed.Owner != created.Owner || !parsed.Shared {
		t.Fatalf("stored metadata = %#v", parsed)
	}
	secret, err := client.CoreV1().Secrets("agenthive").Get(context.Background(), objectName(created.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if secret.Labels[credentialIDLabel] != created.ID || secret.Labels[ownerLabel] != ownerKey(created.Owner) || secret.Labels[sharedLabel] != "true" {
		t.Fatalf("secret labels = %#v", secret.Labels)
	}
}

func TestCredentialMetadataNeverContainsSecretMaterial(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	ctx := actor.With(context.Background(), "local:alice")
	const sentinel = "sentinel-credential-secret-value"
	created, err := manager.Create(ctx, CreateRequest{Name: "sentinel", Kind: KindEnv, EnvValues: map[string]string{"TOKEN": sentinel}})
	if err != nil {
		t.Fatal(err)
	}
	replacement := "replacement-secret"
	updated, err := manager.Update(ctx, created.ID, UpdateRequest{EnvValues: map[string]*string{"TOKEN": &replacement}})
	if err != nil {
		t.Fatal(err)
	}
	list, err := manager.List(ctx, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, response := range []any{created, updated, list} {
		encoded, err := json.Marshal(response)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), sentinel) || strings.Contains(string(encoded), replacement) {
			t.Fatalf("credential response contains secret material: %s", encoded)
		}
	}
}

func TestFileCredentialMetadataOnlyAndMetadataUpdate(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	ctx := actor.With(context.Background(), "local:alice")
	const secret = "private-file-bytes"
	created, err := manager.Create(ctx, CreateRequest{Name: "kubeconfig", Kind: KindFile, FileName: "config.yaml", EnvVar: "KUBECONFIG", ContentBase64: base64.StdEncoding.EncodeToString([]byte(secret))})
	if err != nil {
		t.Fatal(err)
	}
	if created.Size != len(secret) || created.FileName != "config.yaml" || created.EnvVar != "KUBECONFIG" {
		t.Fatalf("metadata = %#v", created)
	}
	updated, err := manager.Update(ctx, created.ID, UpdateRequest{FileName: strPtr("kube.yaml"), EnvVar: strPtr("KUBECONFIG")})
	if err != nil {
		t.Fatal(err)
	}
	sec, err := client.CoreV1().Secrets("agenthive").Get(ctx, objectName(created.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(sec.Data["kube.yaml"]) != secret || len(sec.Data) != 1 {
		t.Fatalf("updated file secret keys/content incorrect")
	}
	list, err := manager.List(ctx, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal([]any{created, updated, list})
	if strings.Contains(string(encoded), secret) {
		t.Fatal("file bytes leaked through metadata response")
	}
	if _, err := manager.Update(ctx, created.ID, UpdateRequest{FileName: strPtr("../escape")}); err == nil {
		t.Fatal("accepted invalid renamed filename")
	}
}

func TestUpdateRegistryKeepsOrReplacesPairedLogin(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	ctx := actor.With(context.Background(), "local:alice")
	cred, err := manager.Create(ctx, CreateRequest{Name: "registry", Kind: KindRegistry, RegistryServer: "registry.example", RegistryUsername: "before", RegistryPassword: "old"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Update(ctx, cred.ID, UpdateRequest{RegistryUsername: strPtr("only-one")}); err == nil {
		t.Fatal("partial registry replacement accepted")
	}
	if _, err := manager.Update(ctx, cred.ID, UpdateRequest{RegistryServer: strPtr("other.example")}); err == nil {
		t.Fatal("registry server change accepted")
	}
	username, password := "after", "new"
	if _, err := manager.Update(ctx, cred.ID, UpdateRequest{RegistryUsername: &username, RegistryPassword: &password}); err != nil {
		t.Fatal(err)
	}
	secret, err := client.CoreV1().Secrets("agenthive").Get(ctx, objectName(cred.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Auths map[string]struct {
			Auth string `json:"auth"`
		} `json:"auths"`
	}
	if err := json.Unmarshal(secret.Data[corev1.DockerConfigJsonKey], &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Auths["registry.example"].Auth != base64.StdEncoding.EncodeToString([]byte("after:new")) {
		t.Fatalf("registry auth not replaced: %#v", cfg.Auths)
	}
}

func TestUpdateEnvKeepsReplacesAndRemovesValues(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	ctx := actor.With(context.Background(), "local:alice")
	created, err := manager.Create(ctx, CreateRequest{Name: "bundle", Kind: KindEnv, EnvValues: map[string]string{"KEEP": "old", "DROP": "gone", "REMOVE": "gone"}})
	if err != nil {
		t.Fatal(err)
	}
	createdSecret, err := client.CoreV1().Secrets("agenthive").Get(ctx, objectName(created.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	createdSecret.Data = map[string][]byte{"KEEP": []byte("old"), "DROP": []byte("gone"), "REMOVE": []byte("gone")}
	createdSecret.StringData = nil
	if _, err := client.CoreV1().Secrets("agenthive").Update(ctx, createdSecret, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	replacement := "new"
	updated, err := manager.Update(ctx, created.ID, UpdateRequest{Name: strPtr("bundle"), Kind: kindPtr(KindEnv), EnvValues: map[string]*string{"KEEP": nil, "DROP": &replacement, "ADD": &replacement}})
	if err != nil {
		t.Fatal(err)
	}
	if updated.UpdatedAt.IsZero() || updated.Name != created.Name {
		t.Fatalf("updated metadata = %#v", updated)
	}
	secret, err := client.CoreV1().Secrets("agenthive").Get(ctx, objectName(created.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(secret.Data["KEEP"]) != "old" || string(secret.Data["DROP"]) != "new" || string(secret.Data["ADD"]) != "new" {
		t.Fatalf("updated secret keys/values unexpected: %#v", secret.Data)
	}
	if _, ok := secret.Data["REMOVE"]; ok {
		t.Fatal("unexpected removed key")
	}
	if _, err := manager.Update(ctx, created.ID, UpdateRequest{Name: strPtr("renamed"), EnvValues: map[string]*string{"KEEP": nil}}); err == nil {
		t.Fatal("name change accepted")
	}

	// envValues map is required for env updates (nil map rejected).
	if _, err := manager.Update(ctx, created.ID, UpdateRequest{EnvValues: nil}); err == nil {
		t.Fatal("nil envValues map accepted")
	}

	// null on a new (nonexistent) key is rejected.
	if _, err := manager.Update(ctx, created.ID, UpdateRequest{EnvValues: map[string]*string{"KEEP": nil, "NEW_KEY": nil}}); err == nil {
		t.Fatal("null on a new key accepted")
	}
}

func TestValidateEnvKeys(t *testing.T) {
	for _, key := range []string{"TOKEN", "_TOKEN", "a1"} {
		if err := ValidateEnvValues(map[string]string{key: "value"}); err != nil {
			t.Errorf("valid key %q: %v", key, err)
		}
	}
	for _, key := range []string{"", "1TOKEN", "bad-key", "BAD.KEY"} {
		if err := ValidateEnvValues(map[string]string{key: "value"}); err == nil {
			t.Errorf("invalid key %q accepted", key)
		}
	}
}

func strPtr(s string) *string { return &s }
func kindPtr(k Kind) *Kind    { return &k }

func TestListFiltersOwnerAndIncludesShared(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	for _, item := range []struct {
		owner  string
		name   string
		shared bool
	}{
		{owner: "local:alice", name: "alice-only"},
		{owner: "local:bob", name: "bob-only"},
		{owner: "local:bob", name: "shared", shared: true},
	} {
		ctx := actor.With(context.Background(), item.owner)
		if item.shared {
			ctx = actor.WithRole(ctx, "admin")
		}
		_, err := manager.Create(ctx, CreateRequest{Name: item.name, Kind: KindEnv, EnvValues: map[string]string{"K": "V"}, Shared: item.shared})
		if err != nil {
			t.Fatal(err)
		}
	}
	list, err := manager.List(context.Background(), "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "alice-only" || list[1].Name != "shared" {
		t.Fatalf("filtered list = %#v", list)
	}
}

func TestCredentialNameClaimsAndRelease(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	ctx := actor.With(context.Background(), "local:alice")
	first, err := manager.Create(ctx, CreateRequest{Name: "same", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Create(ctx, CreateRequest{Name: "same", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("duplicate error = %v, want ErrAlreadyExists", err)
	}
	if _, err := manager.Create(actor.With(context.Background(), "local:bob"), CreateRequest{Name: "same", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}}); err != nil {
		t.Fatalf("other owner create: %v", err)
	}
	if _, err := manager.Create(actor.WithRole(context.Background(), "admin"), CreateRequest{Name: "same", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}, Shared: true}); err != nil {
		t.Fatalf("personal and shared names should coexist: %v", err)
	}
	if _, err := manager.Create(actor.WithRole(actor.With(context.Background(), "local:bob"), "admin"), CreateRequest{Name: "same", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}, Shared: true}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("shared collision error = %v, want ErrAlreadyExists", err)
	}
	if err := manager.Delete(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Create(ctx, CreateRequest{Name: "same", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}}); err != nil {
		t.Fatalf("create after claim release: %v", err)
	}
	shared, err := manager.Create(actor.WithRole(context.Background(), "admin"), CreateRequest{Name: "claim-move", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Create(actor.With(context.Background(), "local:bob"), CreateRequest{Name: "claim-move", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}}); err != nil {
		t.Fatalf("personal claim should coexist with shared claim: %v", err)
	}
	if err := manager.Delete(context.Background(), shared.ID); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationIsIdempotentAndDoesNotWriteSecretData(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "credential-legacy", Namespace: "agenthive", Labels: map[string]string{managedByLabel: managedByValue, kindLabel: string(KindEnv)}}, Data: map[string]string{metaKey: `{"name":"legacy","kind":"env"}`}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "credential-legacy", Namespace: "agenthive", ResourceVersion: "17", Labels: map[string]string{managedByLabel: managedByValue, kindLabel: string(KindEnv)}}, Data: map[string][]byte{"TOKEN": []byte("preserve-me")}},
	)
	manager := NewManager(client, "agenthive")
	if err := manager.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	cm, err := client.CoreV1().ConfigMaps("agenthive").Get(ctx, "credential-legacy", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var parsed Credential
	if err := json.Unmarshal([]byte(cm.Data[metaKey]), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.ID == "" || parsed.Owner != "none:" || parsed.Shared {
		t.Fatalf("migrated metadata = %#v", parsed)
	}
	visible, err := manager.List(actor.With(context.Background(), "local:alice"), "local:alice")
	if err != nil || len(visible) != 0 {
		t.Fatalf("unshared legacy credential should not be visible to users = %#v, err = %v", visible, err)
	}
	if _, found, err := manager.lookup(ctx, parsed.ID); err != nil || found.Name != "legacy" {
		t.Fatalf("lookup by migrated ID = %#v, %v", found, err)
	}
	secret, err := client.CoreV1().Secrets("agenthive").Get(ctx, "credential-legacy", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if secret.ResourceVersion != "17" {
		t.Fatalf("secret resourceVersion = %q, want unchanged 17", secret.ResourceVersion)
	}
	for key, value := range credentialLabels(parsed) {
		if secret.Labels[key] != value {
			t.Fatalf("secret label %q = %q, want %q", key, secret.Labels[key], value)
		}
	}
	if string(secret.Data["TOKEN"]) != "preserve-me" {
		t.Fatalf("secret data changed: %#v", secret.Data)
	}
	firstID := parsed.ID
	if err := manager.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	cmAfter, err := client.CoreV1().ConfigMaps("agenthive").Get(ctx, "credential-legacy", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(cmAfter.Data[metaKey]), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.ID != firstID {
		t.Fatalf("migration changed ID from %q to %q", firstID, parsed.ID)
	}
	secretAfter, err := client.CoreV1().Secrets("agenthive").Get(ctx, "credential-legacy", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if secretAfter.ResourceVersion != "17" {
		t.Fatalf("second migration changed secret resourceVersion to %q", secretAfter.ResourceVersion)
	}
}

func TestIDLookupRequiresMatchingLabelOnCanonicalName(t *testing.T) {
	ctx := context.Background()
	id := "bcdfghjklmnp"
	cred := Credential{ID: "differentid12", Name: "named-like-id", Kind: KindEnv, Owner: "none:"}
	meta, err := json.Marshal(cred)
	if err != nil {
		t.Fatal(err)
	}
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: objectName(id), Namespace: "agenthive", Labels: map[string]string{managedByLabel: managedByValue, credentialIDLabel: cred.ID}},
		Data:       map[string]string{metaKey: string(meta)},
	})
	manager := NewManager(client, "agenthive")
	if _, _, err := manager.lookup(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("lookup with mismatched canonical label error=%v, want ErrNotFound", err)
	}
}

func TestIDLookupFindsLegacyObjectNameAndRejectsMismatchedLabel(t *testing.T) {
	ctx := context.Background()
	cred := Credential{ID: "bcdfghjklmnp", Name: "legacy", Kind: KindEnv, Owner: "none:"}
	meta, err := json.Marshal(cred)
	if err != nil {
		t.Fatal(err)
	}
	client := fake.NewSimpleClientset(
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "credential-legacy", Namespace: "agenthive", Labels: map[string]string{managedByLabel: managedByValue, credentialIDLabel: cred.ID, kindLabel: string(KindEnv)}}, Data: map[string]string{metaKey: string(meta)}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "credential-legacy", Namespace: "agenthive", Labels: map[string]string{credentialIDLabel: cred.ID}}, Data: map[string][]byte{"TOKEN": []byte("value")}},
	)
	manager := NewManager(client, "agenthive")
	material, err := manager.secretData(ctx, cred.ID)
	if err != nil {
		t.Fatal(err)
	}
	if material["TOKEN"] != "value" {
		t.Fatalf("material = %#v", material)
	}
	cm, err := client.CoreV1().ConfigMaps("agenthive").Get(ctx, "credential-legacy", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Labels[credentialIDLabel] = "differentid12"
	if _, err := client.CoreV1().ConfigMaps("agenthive").Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.lookup(ctx, cred.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mismatched label lookup error = %v, want ErrNotFound", err)
	}
	if !apierrors.IsNotFound(apierrors.NewNotFound(corev1.Resource("configmaps"), "missing")) {
		t.Fatal("expected Kubernetes not-found status check to remain available")
	}
}

func TestMetadataResolutionAndAccessibleIDs(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	alice := actor.With(context.Background(), "local:alice")
	bob := actor.With(context.Background(), "local:bob")
	personal, err := manager.Create(alice, CreateRequest{Name: "deploy", Kind: KindEnv, EnvValues: map[string]string{"K": "personal"}})
	if err != nil {
		t.Fatal(err)
	}
	shared, err := manager.Create(actor.WithRole(bob, "admin"), CreateRequest{Name: "deploy", Kind: KindEnv, EnvValues: map[string]string{"K": "shared"}, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := manager.CredentialByID(context.Background(), personal.ID); err != nil || !found {
		t.Fatalf("CredentialByID found=%v err=%v", found, err)
	}
	if _, found, err := manager.CredentialByName(context.Background(), "deploy"); !errors.Is(err, ErrNameAmbiguous) || found {
		t.Fatalf("CredentialByName found=%v err=%v, want ambiguity", found, err)
	}
	if _, found, err := manager.ResolveCredentialName(alice, "deploy", []string{shared.ID, personal.ID}); !errors.Is(err, ErrNameAmbiguous) || found || !strings.Contains(err.Error(), personal.ID) || !strings.Contains(err.Error(), shared.ID) {
		t.Fatalf("ResolveCredentialName found=%v err=%v, want ambiguity naming both IDs", found, err)
	}
	resolved, found, err := manager.ResolveCredentialName(alice, "deploy", []string{shared.ID})
	if err != nil || !found || resolved.ID != shared.ID {
		t.Fatalf("resolved=%#v found=%v err=%v", resolved, found, err)
	}
	accessible, err := manager.AccessibleCredentialIDs(alice, "local:alice")
	if err != nil || len(accessible) != 2 || !containsString(accessible, personal.ID) || !containsString(accessible, shared.ID) {
		t.Fatalf("accessible=%v err=%v", accessible, err)
	}
	admin := actor.WithRole(actor.With(context.Background(), "local:admin"), "admin")
	adminPersonal, err := manager.Create(admin, CreateRequest{Name: "admin-only", Kind: KindEnv, EnvValues: map[string]string{"K": "admin"}})
	if err != nil {
		t.Fatal(err)
	}
	unowned, err := manager.Create(actor.WithRole(context.Background(), "admin"), CreateRequest{Name: "unowned", Kind: KindEnv, EnvValues: map[string]string{"K": "unowned"}})
	if err != nil {
		t.Fatal(err)
	}
	adminIDs, err := manager.AccessibleCredentialIDs(admin, "local:admin")
	if err != nil || !containsString(adminIDs, adminPersonal.ID) || !containsString(adminIDs, shared.ID) || !containsString(adminIDs, unowned.ID) || containsString(adminIDs, personal.ID) {
		t.Fatalf("admin accessible=%v err=%v", adminIDs, err)
	}
	unownedDeploy, err := manager.Create(actor.WithRole(context.Background(), "admin"), CreateRequest{Name: "deploy", Kind: KindEnv, EnvValues: map[string]string{"K": "unowned"}})
	_ = unownedDeploy
	if err != nil {
		t.Fatal(err)
	}
	adminIDs, err = manager.AccessibleCredentialIDs(admin, "local:admin")
	if err != nil {
		t.Fatal(err)
	}
	// Both "deploy" credentials (shared and unownedDeploy) are in the admin's
	// accessible set, so the name is ambiguous -- no silent preference.
	resolved, found, err = manager.ResolveCredentialName(admin, "deploy", adminIDs)
	if !errors.Is(err, ErrNameAmbiguous) || found {
		t.Fatalf("admin name resolution = %#v found=%v err=%v, want ambiguity", resolved, found, err)
	}
	if _, found, err := manager.ResolveCredentialName(alice, "deploy", nil); err != nil || found {
		t.Fatalf("empty allowlist found=%v err=%v", found, err)
	}
}

func TestCredentialMetadataListUsesSingleConfigMapList(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	for i := 0; i < 3; i++ {
		if _, err := manager.Create(context.Background(), CreateRequest{Name: "cred-" + string(rune('a'+i)), Kind: KindEnv, EnvValues: map[string]string{"TOKEN": "sentinel"}}); err != nil {
			t.Fatal(err)
		}
	}
	client.ClearActions()
	items, err := manager.CredentialMetadataList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("metadata count = %d, want 3", len(items))
	}
	var lists, gets int
	for _, action := range client.Actions() {
		if action.GetResource().Resource != "configmaps" {
			continue
		}
		switch action.GetVerb() {
		case "list":
			lists++
		case "get":
			gets++
		}
	}
	if lists != 1 || gets != 0 {
		t.Fatalf("credential metadata actions: %d lists, %d gets; want 1 list and no gets", lists, gets)
	}
}

func TestNameIsNotAcceptedForSecretOperations(t *testing.T) {
	ctx := actor.With(context.Background(), "local:alice")
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	cred, err := manager.Create(ctx, CreateRequest{Name: "deploy", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.secretData(ctx, cred.Name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("secretData by name error=%v, want ErrNotFound", err)
	}
	if kind, err := manager.CredentialKind(ctx, cred.Name); err != nil || kind != "" {
		t.Fatalf("CredentialKind by name kind=%q err=%v", kind, err)
	}
	if err := manager.Delete(ctx, cred.Name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete by name error=%v, want ErrNotFound", err)
	}
	if _, found, err := manager.CredentialByName(ctx, cred.Name); err != nil || !found {
		t.Fatalf("metadata name lookup found=%v err=%v", found, err)
	}
}

func TestSetSharedMovesClaimsAndRequiresOwner(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	alice := actor.With(context.Background(), "local:alice")
	bob := actor.With(context.Background(), "local:bob")
	cred, err := manager.Create(alice, CreateRequest{Name: "deploy", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}})
	if err != nil {
		t.Fatal(err)
	}
	adminAlice := actor.WithRole(alice, "admin")
	if _, err := manager.SetShared(actor.WithRole(bob, "admin"), cred.ID, true); err == nil {
		t.Fatal("admin sharing another user's credential succeeded")
	}
	shared, err := manager.SetShared(adminAlice, cred.ID, true)
	if err != nil || !shared.Shared {
		t.Fatalf("shared=%#v err=%v", shared, err)
	}
	claims := client.CoreV1().ConfigMaps("agenthive")
	if _, err := claims.Get(context.Background(), claimName("local:alice", cred.Name), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("personal claim should be released: %v", err)
	}
	if _, err := claims.Get(context.Background(), claimName("*", cred.Name), metav1.GetOptions{}); err != nil {
		t.Fatalf("shared claim missing: %v", err)
	}
	personal, err := manager.SetShared(adminAlice, cred.ID, false)
	if err != nil || personal.Shared {
		t.Fatalf("personal=%#v err=%v", personal, err)
	}
	if _, err := claims.Get(context.Background(), claimName("*", cred.Name), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("shared claim should be released: %v", err)
	}
	if _, err := claims.Get(context.Background(), claimName("local:alice", cred.Name), metav1.GetOptions{}); err != nil {
		t.Fatalf("personal claim missing: %v", err)
	}
	cm, err := client.CoreV1().ConfigMaps("agenthive").Get(context.Background(), objectName(cred.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cm.Labels[sharedLabel] != "false" {
		t.Fatalf("metadata shared label=%q", cm.Labels[sharedLabel])
	}
	secret, err := client.CoreV1().Secrets("agenthive").Get(context.Background(), objectName(cred.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if secret.Labels[sharedLabel] != "false" {
		t.Fatalf("secret shared label=%q", secret.Labels[sharedLabel])
	}
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func containsRune(s string, r rune) bool {
	for _, candidate := range s {
		if candidate == r {
			return true
		}
	}
	return false
}

// Issue #275: moving a credential to a new owner subject moves its name
// claim and owner labels; a shared one keeps its "*" claim.
func TestRekeyOwnerMovesClaimsAndLabels(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	alice := actor.WithRole(actor.With(context.Background(), "local:alice"), "admin")
	personal, err := manager.Create(alice, CreateRequest{Name: "deploy", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}})
	if err != nil {
		t.Fatal(err)
	}
	shared, err := manager.Create(alice, CreateRequest{Name: "team", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	to := "jwt:https://idp.example.com#alice"
	moved, conflicts, err := manager.RekeyOwner(context.Background(), "local:alice", to, false)
	if err != nil || len(conflicts) != 0 || len(moved) != 2 {
		t.Fatalf("moved=%v conflicts=%v err=%v", moved, conflicts, err)
	}
	claims := client.CoreV1().ConfigMaps("agenthive")
	if _, err := claims.Get(context.Background(), claimName("local:alice", "deploy"), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("old personal claim should be released: %v", err)
	}
	if c, err := claims.Get(context.Background(), claimName(to, "deploy"), metav1.GetOptions{}); err != nil || c.Data[claimIDKey] != personal.ID {
		t.Fatalf("new personal claim: %v %v", c, err)
	}
	if _, err := claims.Get(context.Background(), claimName("*", "team"), metav1.GetOptions{}); err != nil {
		t.Fatalf("shared claim missing: %v", err)
	}
	for _, id := range []string{personal.ID, shared.ID} {
		cm, _ := client.CoreV1().ConfigMaps("agenthive").Get(context.Background(), objectName(id), metav1.GetOptions{})
		secret, _ := client.CoreV1().Secrets("agenthive").Get(context.Background(), objectName(id), metav1.GetOptions{})
		if cm.Labels[ownerLabel] != ownerKey(to) || secret.Labels[ownerLabel] != ownerKey(to) {
			t.Fatalf("%s owner labels: cm=%q secret=%q", id, cm.Labels[ownerLabel], secret.Labels[ownerLabel])
		}
		if string(secret.Data["K"]) != "V" && secret.StringData["K"] != "V" {
			t.Fatalf("%s secret values changed", id)
		}
	}

	// A personal credential with the same name under the target blocks
	// the whole move.
	bob := actor.With(context.Background(), "local:bob")
	if _, err := manager.Create(bob, CreateRequest{Name: "deploy", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}}); err != nil {
		t.Fatal(err)
	}
	_, conflicts, err = manager.RekeyOwner(context.Background(), to, "local:bob", false)
	if err != nil || len(conflicts) != 1 || conflicts[0] != "deploy" {
		t.Fatalf("conflicts=%v err=%v", conflicts, err)
	}
	if c, _, _ := manager.CredentialByID(context.Background(), shared.ID); c.Owner != to {
		t.Fatalf("a conflicting move still moved %q to %q", c.Name, c.Owner)
	}
}

// Issue #275: any admin may unshare a shared credential, even one owned
// by a subject nobody can sign in as any more; sharing someone else's
// personal credential stays refused.
func TestAdminCanUnshareAnyCredential(t *testing.T) {
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	oldAdmin := actor.WithRole(actor.With(context.Background(), "local:admin"), "admin")
	cred, err := manager.Create(oldAdmin, CreateRequest{Name: "team", Kind: KindEnv, EnvValues: map[string]string{"K": "V"}, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	newAdmin := actor.WithRole(actor.With(context.Background(), "jwt:https://idp.example.com#admin"), "admin")
	updated, err := manager.SetShared(newAdmin, cred.ID, false)
	if err != nil || updated.Shared {
		t.Fatalf("unshare: %+v %v", updated, err)
	}
	if _, err := manager.SetShared(newAdmin, cred.ID, true); err == nil || !strings.Contains(err.Error(), "only unowned") {
		t.Fatalf("re-sharing another subject's credential: err=%v, want refusal", err)
	}
	if _, err := manager.SetShared(actor.With(context.Background(), "local:admin"), cred.ID, false); err == nil {
		t.Fatal("non-admin unshare succeeded")
	}
}
