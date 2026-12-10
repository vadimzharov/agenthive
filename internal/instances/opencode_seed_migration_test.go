package instances

import (
	"context"
	"encoding/json"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestMigrateOpencodeSeeds(t *testing.T) {
	ctx := context.Background()
	store, client := newCRTestStore()
	specs := []StoredSpec{
		{ID: "bcdfghjklmnp", Name: "persistent", Namespace: "hive-bcdfghjklmnp", AgentType: AgentOpenCode, Mode: "persistent", OpencodeConfigJSON: `{"theme":"dark","provider":{"litellm":{"npm":"old"}}}`, LLMBaseURL: "https://gateway.example", LLMModels: []string{"fast"}},
		{ID: "bcdfghjklmnq", Name: "task", Namespace: "hive-bcdfghjklmnq", AgentType: AgentOpenCode, Mode: "task", OpencodeConfigJSON: `{"model":"litellm/fast"}`, LLMBaseURL: "https://gateway.example", LLMModels: []string{"fast"}},
		{ID: "bcdfghjklmnr", Name: "claude", Namespace: "hive-bcdfghjklmnr", AgentType: AgentClaude, OpencodeConfigJSON: `not-json`, LLMBaseURL: "https://gateway.example"},
		{ID: "bcdfghjklmns", Name: "invalid", Namespace: "hive-bcdfghjklmns", AgentType: AgentOpenCode, OpencodeConfigJSON: `not-json`, LLMBaseURL: "https://gateway.example"},
	}
	for _, spec := range specs {
		if err := store.Reserve(ctx, spec, "request"); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.MigrateOpencodeSeeds(ctx, "test-build"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"bcdfghjklmnp", "bcdfghjklmnq"} {
		got, err := store.GetByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		want, err := legacyEffectiveOpencodeConfig(specs[0])
		if id == "bcdfghjklmnq" {
			want, err = legacyEffectiveOpencodeConfig(specs[1])
		}
		if err != nil {
			t.Fatal(err)
		}
		var gotJSON, wantJSON interface{}
		if err := json.Unmarshal([]byte(got.OpencodeConfigJSON), &gotJSON); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(want), &wantJSON); err != nil {
			t.Fatal(err)
		}
		if !equalJSON(gotJSON, wantJSON) {
			t.Errorf("record %s seed mismatch: got %s want %s", id, got.OpencodeConfigJSON, want)
		}
	}
	untouched, err := store.GetByID(ctx, "bcdfghjklmns")
	if err != nil || untouched.OpencodeConfigJSON != `not-json` {
		t.Fatalf("non-OpenCode record changed: spec=%+v err=%v", untouched, err)
	}
	failed, err := store.GetByID(ctx, "bcdfghjklmns")
	if err != nil || failed.OpencodeConfigJSON != `not-json` {
		t.Fatalf("invalid legacy record was not skipped: spec=%+v err=%v", failed, err)
	}
	marker, err := client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, OpencodeSeedMigrationMarkerName, metav1.GetOptions{})
	if err != nil || marker.Data[OpencodeSeedMigrationMarkerKey] != OpencodeSeedMigrationMarkerV1 {
		t.Fatalf("migration marker missing: marker=%v err=%v", marker, err)
	}
	before := marker.Data["buildVersion"]
	if err := store.MigrateOpencodeSeeds(ctx, "second-build"); err != nil {
		t.Fatal(err)
	}
	marker, err = client.CoreV1().ConfigMaps(storeTestNS).Get(ctx, OpencodeSeedMigrationMarkerName, metav1.GetOptions{})
	if err != nil || marker.Data["buildVersion"] != before {
		t.Fatalf("already-migrated run rewrote marker: marker=%v err=%v", marker, err)
	}
}

func equalJSON(a, b interface{}) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}
