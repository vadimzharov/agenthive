package apikeys

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRegisterInstanceKey(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewStore(client, "agenthive")
	if _, err := store.RegisterInstanceKey(ctx, "agent1", "hive-agent1", "k"); !errors.Is(err, ErrNoInstanceKey) {
		t.Fatalf("no pod Secret: %v", err)
	}
	value, id := GenerateKey()
	pod := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-access", Namespace: "hive-agent1"}, Data: map[string][]byte{"api-key": []byte(value)}}
	if _, err := client.CoreV1().Secrets("hive-agent1").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	// A stale key of the same agent, as an older backup might hold.
	oldID, err := store.IssueInstanceKey(ctx, "agent1", "hive-other", "k")
	if err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 2; round++ { // registering twice changes nothing
		got, err := store.RegisterInstanceKey(ctx, "agent1", "hive-agent1", "k")
		if err != nil || got != id {
			t.Fatalf("round %d: %s, %v", round, got, err)
		}
	}
	key, err := store.Get(ctx, id, strings.TrimPrefix(value, KeyPrefix+id+"_"))
	if err != nil || key.Scope != ScopeInstance || key.Instance != "agent1" {
		t.Errorf("the agent's key doesn't authenticate: %+v, %v", key, err)
	}
	if _, err := client.CoreV1().Secrets("agenthive").Get(ctx, SecretName(oldID), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("the stale key stays: %v", err)
	}
	if current, _ := client.CoreV1().Secrets("hive-agent1").Get(ctx, "agenthive-access", metav1.GetOptions{}); string(current.Data["api-key"]) != value {
		t.Error("the agent's key was changed")
	}
	// The same key ID registered for another agent is never taken over.
	pod2 := pod.DeepCopy()
	pod2.Namespace = "hive-agent2"
	_, _ = client.CoreV1().Secrets("hive-agent2").Create(ctx, pod2, metav1.CreateOptions{})
	if _, err := store.RegisterInstanceKey(ctx, "agent2", "hive-agent2", "k"); err == nil || strings.Contains(err.Error(), value) {
		t.Errorf("another agent's key ID: %v", err)
	}
	// A value that isn't a key.
	bad := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-access", Namespace: "hive-agent3"}, Data: map[string][]byte{"api-key": []byte("not-a-key")}}
	_, _ = client.CoreV1().Secrets("hive-agent3").Create(ctx, bad, metav1.CreateOptions{})
	if _, err := store.RegisterInstanceKey(ctx, "agent3", "hive-agent3", "k"); err == nil || strings.Contains(err.Error(), "not-a-key") {
		t.Errorf("invalid key: %v", err)
	}
}
