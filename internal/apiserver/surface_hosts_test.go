package apiserver

import (
	"encoding/json"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestNormalizeSurfaceHost(t *testing.T) {
	tests := map[string]string{
		"TTY.Example.COM.:443": "tty.example.com",
		"TTY.Example.COM.":     "tty.example.com",
		"":                     "",
	}
	for input, want := range tests {
		if got := normalizeSurfaceHost(input); got != want {
			t.Errorf("normalizeSurfaceHost(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSurfaceHostCacheCountsPasswordAndOtherSurfaceClaims(t *testing.T) {
	protected := instances.StoredSpec{
		ID: "protected", AgentType: instances.AgentClaude, IngressHost: "shared.example",
		Capabilities: map[string]json.RawMessage{"terminal": json.RawMessage(`{"tty":{"external":true,"host":"shared.example","auth":"agenthive"}}`)},
	}
	password := instances.StoredSpec{ID: "password", AgentType: instances.AgentClaude, IngressHost: "shared.example"}
	cache := buildSurfaceHostCache([]instances.StoredSpec{protected, password})
	entry := cache["shared.example"]
	if entry.Claims != 2 {
		t.Fatalf("shared host claims = %d, want both password and protected agents", entry.Claims)
	}
	if entry.Target.Spec.ID != protected.ID {
		t.Fatalf("protected target = %q, want %q", entry.Target.Spec.ID, protected.ID)
	}
}
