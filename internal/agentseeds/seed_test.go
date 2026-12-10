package agentseeds

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSeedsLoadsEveryFileInStableOrder(t *testing.T) {
	entries, err := os.ReadDir("seeds")
	if err != nil {
		t.Fatal(err)
	}
	var expected []string
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".yaml" {
			expected = append(expected, entry.Name()[:len(entry.Name())-5])
		}
	}
	priority := map[string]int{"opencode": 0, "claude": 1, "codex": 2}
	// ReadDir is alphabetical; reproduce the stable priority + alphabetical order.
	for i := 0; i < len(expected); i++ {
		for j := i + 1; j < len(expected); j++ {
			pi, iok := priority[expected[i]]
			pj, jok := priority[expected[j]]
			if (jok && !iok) || (jok == iok && ((jok && pj < pi) || (!jok && expected[j] < expected[i]))) {
				expected[i], expected[j] = expected[j], expected[i]
			}
		}
	}
	seeds := Seeds()
	got := make([]string, len(seeds))
	for i, seed := range seeds {
		got[i] = seed.ID
		if seed.YAML == "" {
			t.Errorf("seed %q was not loaded", seed.ID)
		}
	}
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("seed order = %v, want %v", got, expected)
	}
}
