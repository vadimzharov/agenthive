package builtincharts

import (
	"testing"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"

	"github.com/vadimzharov/agenthive/internal/capabilitycharts"
)

func TestParseRef(t *testing.T) {
	tests := []struct {
		ref    string
		expect string
		err    bool
	}{
		{"builtin://registry", "registry", false},
		{"builtin://k8s-sandbox", "k8s-sandbox", false},
		{"oci://example.com/chart", "", true},
		{"https://example.com/chart", "", true},
		{"file:///chart", "", true},
		{"builtin://", "", true},
		{"builtin://foo/bar", "", true},
		{"builtin://foo?q=1", "", true},
		{"builtin://foo#bar", "", true},
		{"", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.ref, func(t *testing.T) {
			name, err := ParseRef(tt.ref)
			if tt.err {
				if err == nil {
					t.Fatalf("expected error for %q, got nil", tt.ref)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tt.ref, err)
			}
			if name != tt.expect {
				t.Errorf("ParseRef(%q) = %q, want %q", tt.ref, name, tt.expect)
			}
		})
	}
}

func TestLoadRegistry(t *testing.T) {
	ch, err := Load("registry")
	if err != nil {
		t.Fatalf("Load(registry) error: %v", err)
	}
	if ch.Name() != "registry" {
		t.Errorf("chart name = %q, want %q", ch.Name(), "registry")
	}
	if ch.Metadata.Version != "1.0.0" {
		t.Errorf("chart version = %q, want %q", ch.Metadata.Version, "1.0.0")
	}
	if len(ch.Templates) == 0 {
		t.Error("registry chart has no templates")
	}
}

func TestRegistryRendersAndValidates(t *testing.T) {
	ch, err := Load("registry")
	if err != nil {
		t.Fatalf("Load(registry) error: %v", err)
	}
	install := action.NewInstall(new(action.Configuration))
	install.DryRun = true
	install.ClientOnly = true
	install.Replace = true
	install.ReleaseName = "hive-test-registry"
	install.Namespace = "hive-test-registry"
	rel, err := install.Run(ch, nil)
	if err != nil {
		t.Fatalf("dry-run render registry chart: %v", err)
	}
	if err := capabilitycharts.ValidateManifests("hive-test-registry", []byte(rel.Manifest), rel.Hooks); err != nil {
		t.Fatalf("validate registry chart: %v", err)
	}
}

func TestRegistryRejectsDisallowedHook(t *testing.T) {
	err := capabilitycharts.ValidateManifests("hive-test-registry", nil, []*release.Hook{{
		Name: "cluster-role",
		Kind: "ClusterRole",
		Manifest: `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: rejected-hook
`,
	}})
	if err == nil {
		t.Fatal("expected disallowed hook manifest to fail validation")
	}
}

func TestLoadUnknown(t *testing.T) {
	_, err := Load("unknown")
	if err == nil {
		t.Fatal("expected error for unknown chart, got nil")
	}
}
