package apikeys

import (
	"context"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes/fake"
)

func TestGenerateKeyFormat(t *testing.T) {
	value, id := GenerateKey()

	if !strings.HasPrefix(value, KeyPrefix) {
		t.Errorf("key value does not start with %q: %q", KeyPrefix, value)
	}

	parsedID, secret, ok := ParseKey(value)
	if !ok {
		t.Fatal("ParseKey should accept a generated key")
	}
	if parsedID != id {
		t.Errorf("ID mismatch: %q vs %q", parsedID, id)
	}
	if secret == "" {
		t.Error("parsed secret should not be empty")
	}
}

func TestGenerateKeyUniqueness(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		value, id := GenerateKey()
		if seen[value] {
			t.Errorf("duplicate key value: %q", value)
		}
		if seen[id] {
			t.Errorf("duplicate key ID: %q", id)
		}
		seen[value] = true
		seen[id] = true
	}
}

func TestParseKey(t *testing.T) {
	// Valid key
	value, _ := GenerateKey()
	id, secret, ok := ParseKey(value)
	if !ok {
		t.Fatal("should parse generated key")
	}
	if id == "" || secret == "" {
		t.Fatal("id and secret should be non-empty")
	}

	// Missing prefix
	_, _, ok = ParseKey("invalid")
	if ok {
		t.Error("should reject key without ahk_ prefix")
	}

	// Missing underscore
	_, _, ok = ParseKey("ahk_noparts")
	if ok {
		t.Error("should reject key without underscore separator")
	}

	// Wrong ID length
	_, _, ok = ParseKey("ahk_ab_secret")
	if ok {
		t.Error("should reject key with wrong ID length")
	}
}

func TestHashSecret(t *testing.T) {
	value, _ := GenerateKey()
	digest := HashSecret(value)
	if digest == nil {
		t.Fatal("digest should not be nil")
	}
	if len(digest) != 32 {
		t.Errorf("digest length = %d, want 32", len(digest))
	}

	// Same secret should produce same digest
	digest2 := HashSecret(value)
	for i := range digest {
		if digest[i] != digest2[i] {
			t.Error("same secret should produce same digest")
			break
		}
	}

	// Different key should produce different digest
	value2, _ := GenerateKey()
	digest3 := HashSecret(value2)
	different := false
	for i := range digest {
		if digest[i] != digest3[i] {
			different = true
			break
		}
	}
	if !different {
		t.Error("different keys should produce different digests")
	}
}

func TestOwnerKeyLabel(t *testing.T) {
	label1 := OwnerKeyLabel("local:alice")
	label2 := OwnerKeyLabel("local:alice")
	if label1 != label2 {
		t.Error("same subject should produce same label")
	}
	label3 := OwnerKeyLabel("local:bob")
	if label1 == label3 {
		t.Error("different subjects should produce different labels")
	}
	if !strings.HasPrefix(label1, "ok") {
		t.Errorf("label should start with 'ok': %q", label1)
	}
}

func TestSecretName(t *testing.T) {
	name := SecretName("abc123")
	if name != "agenthive-key-abc123" {
		t.Errorf("SecretName = %q, want %q", name, "agenthive-key-abc123")
	}
}

func TestValidKeyName(t *testing.T) {
	for _, name := range []string{"", "line\nbreak", strings.Repeat("a", 65)} {
		if ValidKeyName(name) {
			t.Errorf("ValidKeyName(%q) = true, want false", name)
		}
	}
	if !ValidKeyName("CI build key") {
		t.Fatal("ValidKeyName rejected a printable name")
	}
}

func TestStoreCreateAndGet(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	now := time.Now().UTC()
	expiresAt := now.Add(30 * 24 * time.Hour)

	key, err := store.Create(ctx, "local:alice", "alice@example.com", "Alice", ScopeFull, expiresAt, "test-key")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if key.ID == "" {
		t.Error("key ID should be set")
	}
	if !strings.HasPrefix(key.Key, KeyPrefix) {
		t.Errorf("key value should start with %q: %q", KeyPrefix, key.Key)
	}
	if key.Scope != ScopeFull {
		t.Errorf("scope = %q, want %q", key.Scope, ScopeFull)
	}
	if key.Status != "active" {
		t.Errorf("status = %q, want %q", key.Status, "active")
	}

	// Get should succeed with correct secret
	_, _, ok := ParseKey(key.Key)
	if !ok {
		t.Fatal("should parse created key")
	}
	id, secret, _ := ParseKey(key.Key)
	got, err := store.Get(ctx, id, secret)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != key.ID {
		t.Errorf("Get ID = %q, want %q", got.ID, key.ID)
	}
}

func TestStoreGetWrongSecret(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	key, err := store.Create(ctx, "local:alice", "", "", ScopeFull, time.Now().UTC().Add(30*24*time.Hour), "test")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	_, err = store.Get(ctx, key.ID, "wrong-secret")
	if err == nil {
		t.Error("Get should fail with wrong secret")
	}
}

func TestStoreGetNotFound(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	_, err := store.Get(ctx, "nonexistent", "secret")
	if err == nil {
		t.Error("Get should fail for nonexistent key")
	}
}

func TestStoreListOnlyIncludesLabeledAPIKeys(t *testing.T) {
	id := "1234567890abcdef1234567890ab"
	unlabeled := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      SecretName(id),
			Namespace: "test-ns",
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": LabelManagedBy,
				LabelKeyOwner:                  OwnerKeyLabel("local:alice"),
			},
			Annotations: map[string]string{
				AnnotationKeyID:        id,
				AnnotationKeyName:      "unlabeled-key",
				AnnotationOwnerSubject: "local:alice",
				AnnotationScope:        string(ScopeFull),
				AnnotationExpiresAt:    time.Now().Add(-30 * 24 * time.Hour).UTC().Format(time.RFC3339),
			},
		},
		Data: map[string][]byte{"digest": make([]byte, 32)},
	}
	credential := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "credential-test", Namespace: "test-ns", Labels: map[string]string{"app.kubernetes.io/managed-by": LabelManagedBy}, Annotations: map[string]string{AnnotationExpiresAt: time.Now().Add(-30 * 24 * time.Hour).UTC().Format(time.RFC3339)}}}
	client := fake.NewSimpleClientset(unlabeled, credential)
	store := NewStore(client, "test-ns")
	keys, err := store.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 0 {
		t.Fatalf("List returned %#v, want no labeled API keys", keys)
	}
	for _, name := range []string{SecretName(id), "credential-test"} {
		if _, err := client.CoreV1().Secrets("test-ns").Get(context.Background(), name, metav1.GetOptions{}); err != nil {
			t.Fatalf("non-key Secret %q was deleted: %v", name, err)
		}
	}
}

func TestStoreList(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	now := time.Now().UTC()

	// Create keys for two owners
	_, err := store.Create(ctx, "local:alice", "", "", ScopeFull, now.Add(30*24*time.Hour), "alice-key")
	if err != nil {
		t.Fatalf("Create alice: %v", err)
	}
	_, err = store.Create(ctx, "local:alice", "", "", ScopeReadOnly, now.Add(30*24*time.Hour), "alice-key2")
	if err != nil {
		t.Fatalf("Create alice2: %v", err)
	}
	_, err = store.Create(ctx, "local:bob", "", "", ScopeFull, now.Add(30*24*time.Hour), "bob-key")
	if err != nil {
		t.Fatalf("Create bob: %v", err)
	}

	// List alice's keys
	keys, err := store.List(ctx, "local:alice")
	if err != nil {
		t.Fatalf("List alice: %v", err)
	}
	if len(keys) != 2 {
		t.Errorf("alice should have 2 keys, got %d", len(keys))
	}

	// List bob's keys
	keys, err = store.List(ctx, "local:bob")
	if err != nil {
		t.Fatalf("List bob: %v", err)
	}
	if len(keys) != 1 {
		t.Errorf("bob should have 1 key, got %d", len(keys))
	}

	// Admin list (empty owner) should see all
	keys, err = store.List(ctx, "")
	if err != nil {
		t.Fatalf("List all: %v", err)
	}
	if len(keys) != 3 {
		t.Errorf("admin should see 3 keys, got %d", len(keys))
	}
}

func TestStoreDeleteMissing(t *testing.T) {
	store := NewStore(fake.NewSimpleClientset(), "test-ns")
	if err := store.Delete(context.Background(), "missing"); err != ErrNotFound {
		t.Fatalf("Delete missing error = %v, want ErrNotFound", err)
	}
}

func TestStoreDelete(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	key, err := store.Create(ctx, "local:alice", "", "", ScopeFull, time.Now().UTC().Add(30*24*time.Hour), "test")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	err = store.Delete(ctx, key.ID)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Key should be gone
	keys, err := store.List(ctx, "local:alice")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(keys) != 0 {
		t.Errorf("should have 0 keys after delete, got %d", len(keys))
	}
}

func TestStoreCountActive(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	now := time.Now().UTC()

	// Create active keys
	_, err := store.Create(ctx, "local:alice", "", "", ScopeFull, now.Add(30*24*time.Hour), "k1")
	if err != nil {
		t.Fatalf("Create k1: %v", err)
	}
	_, err = store.Create(ctx, "local:alice", "", "", ScopeFull, now.Add(30*24*time.Hour), "k2")
	if err != nil {
		t.Fatalf("Create k2: %v", err)
	}

	// Create expired key
	_, err = store.Create(ctx, "local:alice", "", "", ScopeFull, now.Add(-1*24*time.Hour), "k3-expired")
	if err != nil {
		t.Fatalf("Create k3: %v", err)
	}

	count, err := store.CountActive(ctx, "local:alice")
	if err != nil {
		t.Fatalf("CountActive: %v", err)
	}
	if count != 2 {
		t.Errorf("active count = %d, want 2", count)
	}
}

func TestInstanceKeyLifecycleAndPersonalQuotaIsolation(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-abcdefghjkmn"}})
	store := NewStore(client, "agenthive")
	id, err := store.IssueInstanceKey(ctx, "abcdefghjkmn", "hive-abcdefghjkmn", "agenthive-access: test")
	if err != nil {
		t.Fatal(err)
	}
	podSecret, err := client.CoreV1().Secrets("hive-abcdefghjkmn").Get(ctx, "agenthive-access", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	value := string(podSecret.Data["api-key"])
	parsedID, secret, ok := ParseKey(value)
	if !ok || parsedID != id {
		t.Fatal("issued key did not parse")
	}
	keySecret, err := client.CoreV1().Secrets("agenthive").Get(ctx, SecretName(id), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if keySecret.Annotations[AnnotationScope] != string(ScopeInstance) || keySecret.Annotations[AnnotationExpiresAt] != "" || keySecret.Labels[LabelKeyOwner] != "" || keySecret.Annotations[AnnotationOwnerSubject] != "" {
		t.Fatalf("instance key metadata includes disallowed owner/expiry: %#v", keySecret.ObjectMeta)
	}
	if len(keySecret.Data["digest"]) != 32 || string(keySecret.Data["digest"]) == secret {
		t.Fatal("expected digest-only key storage")
	}
	podSecret, err = client.CoreV1().Secrets("hive-abcdefghjkmn").Get(ctx, "agenthive-access", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(podSecret.Data["api-key"]) != value {
		t.Fatal("issued value missing from pod Secret")
	}
	if _, err := store.Get(ctx, id, secret); err != nil {
		t.Fatalf("non-expiring instance key was rejected: %v", err)
	}
	listed, err := store.List(ctx, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("instance key appeared in personal listing: %#v", listed)
	}
	count, err := store.CountActive(ctx, "local:alice")
	if err != nil || count != 0 {
		t.Fatalf("personal count = %d, %v", count, err)
	}
	newID, err := store.RotateInstanceKey(ctx, "abcdefghjkmn", "hive-abcdefghjkmn", "agenthive-access: test")
	if err != nil {
		t.Fatal(err)
	}
	newPodSecret, err := client.CoreV1().Secrets("hive-abcdefghjkmn").Get(ctx, "agenthive-access", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, newSecret, _ := ParseKey(string(newPodSecret.Data["api-key"]))
	if _, err := store.Get(ctx, id, secret); err == nil {
		t.Fatal("old key remained valid after rotation")
	}
	if _, err := store.Get(ctx, newID, newSecret); err != nil {
		t.Fatalf("rotated key invalid: %v", err)
	}
	if err := store.RevokeInstanceKey(ctx, "abcdefghjkmn", "hive-abcdefghjkmn"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Secrets("hive-abcdefghjkmn").Get(ctx, "agenthive-access", metav1.GetOptions{}); err == nil {
		t.Fatal("pod key Secret was not revoked")
	}
}

func TestSweepInstanceKeysOnlyRemovesMissingInstances(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewStore(client, "agenthive")
	for _, id := range []string{"existing", "missing"} {
		value, keyID := GenerateKey()
		sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: SecretName(keyID), Namespace: "agenthive", Labels: map[string]string{LabelKeyKind: LabelKeyKindValue, LabelKeyInstance: id}, Annotations: map[string]string{AnnotationScope: string(ScopeInstance)}}, Data: map[string][]byte{"digest": HashSecret(value)}}
		if _, err := client.CoreV1().Secrets("agenthive").Create(ctx, sec, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SweepInstanceKeys(ctx, func(_ context.Context, id string) (bool, error) { return id == "existing", nil }); err != nil {
		t.Fatal(err)
	}
	secs, err := client.CoreV1().Secrets("agenthive").List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(secs.Items) != 1 || secs.Items[0].Labels[LabelKeyInstance] != "existing" {
		t.Fatalf("unexpected keys after sweep: %#v", secs.Items)
	}
}

func TestStoreGetExpired(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	key, err := store.Create(ctx, "local:alice", "", "", ScopeFull, time.Now().UTC().Add(-1*24*time.Hour), "expired")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	_, _, ok := ParseKey(key.Key)
	if !ok {
		t.Fatal("should parse key")
	}
	id, secret, _ := ParseKey(key.Key)
	_, err = store.Get(ctx, id, secret)
	if err == nil {
		t.Error("Get should fail for expired key")
	}
}

func TestSecretNameDNS1123(t *testing.T) {
	for i := 0; i < 1000; i++ {
		_, id := GenerateKey()
		name := SecretName(id)
		if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
			t.Fatalf("SecretName(%q) = %q is not a valid DNS-1123 subdomain: %v", id, name, errs)
		}
	}
}

func TestParseKeyRoundTrip(t *testing.T) {
	for i := 0; i < 1000; i++ {
		value, id := GenerateKey()
		parsedID, secret, ok := ParseKey(value)
		if !ok {
			t.Fatalf("ParseKey failed on generated key %q", value)
		}
		if parsedID != id {
			t.Errorf("round-trip ID mismatch: generated %q, parsed %q", id, parsedID)
		}
		if secret == "" {
			t.Error("round-trip secret is empty")
		}
	}
}
