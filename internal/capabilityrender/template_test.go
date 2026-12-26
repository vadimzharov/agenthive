package capabilityrender

import (
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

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

func TestRenderAgentBlockExposesSurfaceAuth(t *testing.T) {
	capability := &v1alpha1.AgentCapability{Spec: v1alpha1.AgentCapabilitySpec{Agent: &v1alpha1.AgentSpec{
		Env: []v1alpha1.EnvEntry{{Name: "SURFACE_AUTH", Value: "{{ .surfaces.share.auth }}"}},
	}}}
	got, err := RenderAgentBlock(capability, "agent-id", "hive-agent-id", "agent", "opencode", "persistent", "UTC", nil, nil, nil, map[string]SurfaceContext{"share": {Auth: "agenthive"}}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Env) != 1 || got.Env[0].Value != "agenthive" {
		t.Fatalf("rendered env = %+v", got.Env)
	}
}

func TestCapabilityPersistentSizeUsesSettingAndDefault(t *testing.T) {
	const definition = `
apiVersion: agenthive.io/v1alpha1
kind: AgentCapability
metadata:
  name: code-server
spec:
  agent:
    volumes:
      - name: data
        persistent:
          size: '{{ .settings.volumeSize | default "5Gi" }}'
          growExisting: '{{ if .settings.volumeSize }}true{{ end }}'
`
	var capability v1alpha1.AgentCapability
	if err := yaml.Unmarshal([]byte(definition), &capability); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, value, want string
		grow              bool
	}{
		{name: "empty uses default", want: "5Gi"},
		{name: "configured size", value: "8Gi", want: "8Gi", grow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := map[string]interface{}{}
			if tc.value != "" {
				settings["volumeSize"] = tc.value
			}
			got, err := RenderAgentBlock(&capability, "agent-id", "hive-agent-id", "agent", "opencode", "persistent", "UTC", settings, nil, nil, nil, "agenthive", "fast")
			if err != nil {
				t.Fatal(err)
			}
			if len(got.VolumeClaims) != 1 {
				t.Fatalf("claims = %d, want 1", len(got.VolumeClaims))
			}
			quantity := got.VolumeClaims[0].Spec.Resources.Requests[corev1.ResourceStorage]
			if size := quantity.String(); size != tc.want {
				t.Errorf("claim size = %q, want %q", size, tc.want)
			}
			if got := got.VolumeClaims[0].Annotations[GrowExistingAnnotation] == "true"; got != tc.grow {
				t.Errorf("grow-existing annotation = %v, want %v", got, tc.grow)
			}
			if got := got.VolumeClaims[0].Spec.StorageClassName; got == nil || *got != "fast" {
				t.Errorf("claim storage class = %v, want fast", got)
			}
		})
	}
}

func TestCapabilityPersistentVolumeOmitsEmptyStorageClass(t *testing.T) {
	var capability v1alpha1.AgentCapability
	const definition = `apiVersion: agenthive.io/v1alpha1
kind: AgentCapability
metadata:
  name: test
spec:
  agent:
    volumes:
      - name: data
        persistent:
          size: 1Gi
`
	if err := yaml.Unmarshal([]byte(definition), &capability); err != nil {
		t.Fatal(err)
	}
	got, err := RenderAgentBlock(&capability, "id", "hive-id", "agent", "opencode", "persistent", "UTC", nil, nil, nil, nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.VolumeClaims) != 1 {
		t.Fatalf("claims = %d, want 1", len(got.VolumeClaims))
	}
	if got.VolumeClaims[0].Spec.StorageClassName != nil {
		t.Errorf("storageClassName = %q, want omitted", *got.VolumeClaims[0].Spec.StorageClassName)
	}
}
