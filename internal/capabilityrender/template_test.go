package capabilityrender

import "testing"

func TestRenderTemplateMissingMapKeyKeepsDefaultBehavior(t *testing.T) {
	got, err := RenderTemplate("{{ .missing.value }}", map[string]interface{}{})
	if err != nil {
		t.Fatalf("RenderTemplate: %v", err)
	}
	if got != "<no value>" {
		t.Fatalf("output = %q, want %q", got, "<no value>")
	}
}

func TestRenderTemplateStrictRejectsMissingMapKey(t *testing.T) {
	if _, err := RenderTemplateStrict("{{ .missing.value }}", map[string]interface{}{}); err == nil {
		t.Fatal("RenderTemplateStrict accepted a missing key")
	}
}
