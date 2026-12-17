package credentials

import (
	"context"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/backup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// A credential restored from a backup without secret values (#994) has its
// ConfigMap, marked as needing a value, and no Secret. Giving it a value
// again creates the Secret and clears the mark.
func TestCredentialNeedsValueAfterRestore(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	manager := NewManager(client, "agenthive")
	created, err := manager.Create(ctx, CreateRequest{Name: "gh", Kind: KindEnv, EnvValues: map[string]string{"GH_TOKEN": "old-value"}})
	if err != nil {
		t.Fatal(err)
	}
	// As a restore without secret values leaves it.
	if err := client.CoreV1().Secrets("agenthive").Delete(ctx, objectName(created.ID), metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	cm, _ := client.CoreV1().ConfigMaps("agenthive").Get(ctx, objectName(created.ID), metav1.GetOptions{})
	cm.Annotations = map[string]string{backup.NeedsValueAnnotation: "true"}
	_, _ = client.CoreV1().ConfigMaps("agenthive").Update(ctx, cm, metav1.UpdateOptions{})

	meta, ok, err := manager.CredentialByID(ctx, created.ID)
	if err != nil || !ok || !meta.NeedsValue {
		t.Fatalf("metadata = %+v %v %v", meta, ok, err)
	}
	list, _ := manager.CredentialMetadataList(ctx)
	if len(list) != 1 || !list[0].NeedsValue {
		t.Fatalf("list = %+v", list)
	}

	// Keeping the old value isn't possible: there is none.
	if _, err := manager.Update(ctx, created.ID, UpdateRequest{EnvValues: map[string]*string{"GH_TOKEN": nil}}); err == nil || !strings.Contains(err.Error(), "must have a value") {
		t.Fatalf("update without a value: %v", err)
	}
	if _, err := client.CoreV1().Secrets("agenthive").Get(ctx, objectName(created.ID), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("a refused update wrote the Secret: %v", err)
	}

	value := "new-value"
	if _, err := manager.Update(ctx, created.ID, UpdateRequest{EnvValues: map[string]*string{"GH_TOKEN": &value}}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	secret, err := client.CoreV1().Secrets("agenthive").Get(ctx, objectName(created.ID), metav1.GetOptions{})
	if err != nil || string(secret.Data["GH_TOKEN"]) != value {
		t.Fatalf("Secret = %v, %v", secret, err)
	}
	meta, _, _ = manager.CredentialByID(ctx, created.ID)
	if meta.NeedsValue {
		t.Error("still needs a value")
	}
	cm, _ = client.CoreV1().ConfigMaps("agenthive").Get(ctx, objectName(created.ID), metav1.GetOptions{})
	if _, marked := cm.Annotations[backup.NeedsValueAnnotation]; marked || strings.Contains(cm.Data[metaKey], "needsValue") {
		t.Errorf("ConfigMap = %+v", cm)
	}
}
