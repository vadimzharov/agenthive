package v1alpha1

import (
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

// crdPath is where `go generate ./api/...` writes the CRD (see
// groupversion_info.go). The chart installs it from there.
const crdPath = "../../charts/agenthive/templates/crds/agenthive.io_agentinstances.yaml"
const capCRDPath = "../../charts/agenthive/templates/crds/agenthive.io_agentcapabilities.yaml"
const definitionCRDPath = "../../charts/agenthive/templates/crds/agenthive.io_agentdefinitions.yaml"
const templateCRDPath = "../../charts/agenthive/templates/crds/agenthive.io_agenttemplates.yaml"

type schemaNode struct {
	Properties map[string]schemaNode `json:"properties"`
	Items      *schemaNode           `json:"items"`
}

type crdDoc struct {
	Spec struct {
		Versions []struct {
			Name   string `json:"name"`
			Schema struct {
				OpenAPIV3Schema schemaNode `json:"openAPIV3Schema"`
			} `json:"schema"`
		} `json:"versions"`
	} `json:"spec"`
}

// jsonFields lists t's JSON field names, skipping inlined embeds.
func jsonFields(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		name := strings.Split(tag, ",")[0]
		if name == "" || name == "-" {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func keys(m map[string]schemaNode) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestCRDMatchesTypes fails when the committed CRD is stale: a field was
// added to or removed from the Go types without re-running
// `go generate ./api/...`.
func TestCRDMatchesTypes(t *testing.T) {
	raw, err := os.ReadFile(crdPath)
	if err != nil {
		t.Fatal(err)
	}
	var typedCRD apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(raw, &typedCRD); err != nil {
		t.Fatal(err)
	}
	var crd crdDoc
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatal(err)
	}
	if len(crd.Spec.Versions) != 1 || crd.Spec.Versions[0].Name != GroupVersion.Version {
		t.Fatalf("CRD versions = %+v, want only %s", crd.Spec.Versions, GroupVersion.Version)
	}
	root := crd.Spec.Versions[0].Schema.OpenAPIV3Schema
	props := typedCRD.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties
	for _, field := range []string{"browserEnabled", "browserHeadlessEnabled", "browserHost", "buildkitEnabled", "codeServerEnabled", "codeServerHost", "dockerConfigCredentialIds", "k8sAwarenessEnabled", "k8sSandboxEnabled", "opencodeTerminalEnabled", "opencodeTerminalHost", "registryEnabled"} {
		if _, ok := props[field]; ok {
			t.Errorf("deprecated spec property %q remains", field)
		}
	}
	if _, ok := props["toolboxDisabled"]; !ok {
		t.Error("toolboxDisabled was removed")
	}
	capabilities := props["capabilities"]
	if capabilities.AdditionalProperties == nil || capabilities.AdditionalProperties.Schema == nil || capabilities.AdditionalProperties.Schema.XPreserveUnknownFields == nil || !*capabilities.AdditionalProperties.Schema.XPreserveUnknownFields {
		t.Error("capabilities values must preserve free-form fields")
	}

	cases := []struct {
		what   string
		goType reflect.Type
		node   schemaNode
	}{
		{"spec", reflect.TypeOf(AgentInstanceSpec{}), root.Properties["spec"]},
		{"status", reflect.TypeOf(AgentInstanceStatus{}), root.Properties["status"]},
	}
	if items := root.Properties["spec"].Properties["repos"].Items; items != nil {
		cases = append(cases, struct {
			what   string
			goType reflect.Type
			node   schemaNode
		}{"spec.repos[]", reflect.TypeOf(RepoSpec{}), *items})
	} else {
		t.Error("CRD has no spec.repos items schema")
	}

	if env := root.Properties["spec"].Properties["env"]; env.Items == nil || !reflect.DeepEqual(keys(env.Items.Properties), []string{"name", "value"}) {
		t.Errorf("CRD spec.env items schema missing name/value properties: %+v", env)
	}

	for _, c := range cases {
		want, got := jsonFields(c.goType), keys(c.node.Properties)
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s: CRD fields %v, Go fields %v -- run `go generate ./api/...`", c.what, got, want)
		}
	}
}

// TestAgentCapabilityCRDMatchesTypes checks the AgentCapability CRD YAML
// matches the Go types.
func TestAgentCapabilityCRDMatchesTypes(t *testing.T) {
	raw, err := os.ReadFile(capCRDPath)
	if err != nil {
		t.Fatal(err)
	}
	var crd crdDoc
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatal(err)
	}
	if len(crd.Spec.Versions) != 1 || crd.Spec.Versions[0].Name != GroupVersion.Version {
		t.Fatalf("CRD versions = %+v, want only %s", crd.Spec.Versions, GroupVersion.Version)
	}
	root := crd.Spec.Versions[0].Schema.OpenAPIV3Schema

	cases := []struct {
		what   string
		goType reflect.Type
		node   schemaNode
	}{
		{"spec", reflect.TypeOf(AgentCapabilitySpec{}), root.Properties["spec"]},
		{"status", reflect.TypeOf(AgentCapabilityStatus{}), root.Properties["status"]},
	}

	for _, c := range cases {
		want, got := jsonFields(c.goType), keys(c.node.Properties)
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s: CRD fields %v, Go fields %v -- run `go generate ./api/...`", c.what, got, want)
		}
	}
}

func TestAgentDefinitionCRDMatchesTypes(t *testing.T) {
	raw, err := os.ReadFile(definitionCRDPath)
	if err != nil {
		t.Fatal(err)
	}
	var crd crdDoc
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatal(err)
	}
	if len(crd.Spec.Versions) != 1 || crd.Spec.Versions[0].Name != GroupVersion.Version {
		t.Fatalf("CRD versions = %+v, want only %s", crd.Spec.Versions, GroupVersion.Version)
	}
	root := crd.Spec.Versions[0].Schema.OpenAPIV3Schema
	for _, c := range []struct {
		name string
		typ  reflect.Type
		node schemaNode
	}{
		{"spec", reflect.TypeOf(AgentDefinitionSpec{}), root.Properties["spec"]},
		{"status", reflect.TypeOf(AgentDefinitionStatus{}), root.Properties["status"]},
		{"spec.install", reflect.TypeOf(AgentInstallSpec{}), root.Properties["spec"].Properties["install"]},
		{"spec.task", reflect.TypeOf(AgentTaskSpec{}), root.Properties["spec"].Properties["task"]},
	} {
		if got, want := keys(c.node.Properties), jsonFields(c.typ); !reflect.DeepEqual(got, want) {
			t.Errorf("%s CRD fields %v, Go fields %v", c.name, got, want)
		}
	}
}

func TestAgentTemplateCRDIsTypedAndPreservesInstance(t *testing.T) {
	raw, err := os.ReadFile(templateCRDPath)
	if err != nil {
		t.Fatal(err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatal(err)
	}
	if crd.Name != "agenttemplates.agenthive.io" || crd.Spec.Scope != apiextensionsv1.NamespaceScoped || len(crd.Spec.Versions) != 1 || crd.Spec.Versions[0].Name != GroupVersion.Version {
		t.Fatalf("unexpected AgentTemplate CRD: %#v", crd)
	}
	spec := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	instance := spec.Properties["instance"]
	if instance.XPreserveUnknownFields == nil || !*instance.XPreserveUnknownFields {
		t.Fatal("spec.instance must preserve arbitrary create-request fields")
	}
	if crd.Spec.Versions[0].Subresources == nil {
		t.Fatal("expected explicit subresources object")
	}
}

func TestAgentInstanceDeepCopyCopiesTaskHandoffEnabled(t *testing.T) {
	enabled := true
	original := &AgentInstance{Spec: AgentInstanceSpec{TaskHandoff: &TaskModeHandoffRequest{Enabled: &enabled}}}
	copy := original.DeepCopy()
	*copy.Spec.TaskHandoff.Enabled = false
	if !*original.Spec.TaskHandoff.Enabled {
		t.Fatal("mutating deep copy's TaskHandoff.Enabled changed the original")
	}
}
