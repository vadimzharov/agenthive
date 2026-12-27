package instances

import (
	"context"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

func TestFreshToolboxCatalogReturnsStableIDs(t *testing.T) {
	settings := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	settings.SetDefaultToolsImage("tools/default", "v1")
	first, _, err := settings.GetHarnessToolImages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := settings.GetHarnessToolImages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("catalog lengths = %d / %d", len(first), len(second))
	}
	for i := range first {
		if first[i].ID == "" || first[i].ID != second[i].ID {
			t.Fatalf("entry %q IDs = %q / %q", first[i].Name, first[i].ID, second[i].ID)
		}
	}
}
