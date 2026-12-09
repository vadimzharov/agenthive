package crdseed

import "testing"

func TestSubset(t *testing.T) {
	full := map[string]any{"nested": map[string]any{"kept": "x", "pruned": true}, "items": []any{"a", "b"}}
	if !subset(map[string]any{"nested": map[string]any{"kept": "x"}, "items": []any{"a", "b"}}, full) {
		t.Fatal("expected pure subset")
	}
	if subset(map[string]any{"nested": map[string]any{"kept": "changed"}}, full) {
		t.Fatal("accepted changed value")
	}
	if subset(map[string]any{"items": []any{"a"}}, full) {
		t.Fatal("accepted shortened list")
	}
}
