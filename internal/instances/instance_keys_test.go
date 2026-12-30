package instances

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/backup"
)

func TestSyncInstanceKeys(t *testing.T) {
	ctx := context.Background()
	p, client := newReconcileTestProvisioner(t)
	keys := apikeys.NewStore(client, storeTestNS)
	p.SetInstanceKeyStore(keys)
	agents := map[string]struct {
		capability       string
		held, registered bool
		wantKey          bool
	}{
		"bcdfghjklmn2": {capability: "agenthive-access", registered: true, wantKey: true},
		"bcdfghjklmn3": {capability: "chat", registered: true, wantKey: true},
		"bcdfghjklmn4": {capability: "chat", wantKey: true}, // registration lost
		"bcdfghjklmn5": {capability: "toolbox", registered: true},
		"bcdfghjklmn6": {capability: "chat", held: true}, // connected later
	}
	ids := map[string]string{}
	for id, agent := range agents {
		spec := StoredSpec{Name: "a-" + id, ID: id, Namespace: "hive-" + id, AgentType: AgentClaude, Owner: "local:alice",
			Capabilities: map[string]json.RawMessage{agent.capability: json.RawMessage(`{}`)}}
		hold := ""
		if agent.held {
			hold = backup.HoldPending
		}
		restoredRecord(t, p, spec, hold, time.Now())
		keyID, err := keys.IssueInstanceKey(ctx, id, spec.Namespace, "k")
		if err != nil {
			t.Fatal(err)
		}
		ids[id] = keyID
		if !agent.registered {
			if err := client.CoreV1().Secrets(storeTestNS).Delete(ctx, apikeys.SecretName(keyID), metav1.DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	gone, err := keys.IssueInstanceKey(ctx, "bcdfghjklmn7", "hive-bcdfghjklmn7", "k")
	if err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 2; round++ { // every start does this
		if err := p.SyncInstanceKeys(ctx); err != nil {
			t.Fatal(err)
		}
		for id, agent := range agents {
			got, err := keys.InstanceKeyID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if want := map[bool]string{true: ids[id]}[agent.wantKey]; got != want {
				t.Errorf("round %d, %s with %s: key %q, want %q", round, id, agent.capability, got, want)
			}
		}
		if _, err := client.CoreV1().Secrets(storeTestNS).Get(ctx, apikeys.SecretName(gone), metav1.GetOptions{}); err == nil {
			t.Error("the key of a deleted agent stays")
		}
	}
}
