package v1alpha1

import (
	"os"
	"sort"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

// TestCRDSchemasAreStructural applies the API server's rule that a schema
// node can't set both `properties` and `additionalProperties` (unless the
// latter is a bare `true`) to every committed CRD. The CRDs are edited by
// hand, and the API server rejects such a schema only when `helm upgrade`
// applies it on a live cluster (#730). The full validator in
// k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation pulls in a
// large dependency tree, so the rule is checked here directly.
func TestCRDSchemasAreStructural(t *testing.T) {
	for _, path := range []string{crdPath, capCRDPath, definitionCRDPath} {
		t.Run(path, func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var crd apiextensionsv1.CustomResourceDefinition
			if err := yaml.Unmarshal(raw, &crd); err != nil {
				t.Fatal(err)
			}
			for _, v := range crd.Spec.Versions {
				if v.Schema == nil || v.Schema.OpenAPIV3Schema == nil {
					t.Fatalf("version %s has no schema", v.Name)
				}
				checkStructural(t, v.Name, v.Schema.OpenAPIV3Schema)
			}
		})
	}
}

func checkStructural(t *testing.T, at string, s *apiextensionsv1.JSONSchemaProps) {
	t.Helper()
	if s == nil {
		return
	}
	if ap := s.AdditionalProperties; ap != nil && len(s.Properties) > 0 && (!ap.Allows || ap.Schema != nil) {
		t.Errorf("%s: additionalProperties and properties are mutually exclusive", at)
	}
	names := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := s.Properties[name]
		checkStructural(t, at+".properties."+name, &p)
	}
	if s.Items != nil {
		checkStructural(t, at+".items", s.Items.Schema)
		for i := range s.Items.JSONSchemas {
			checkStructural(t, at+".items", &s.Items.JSONSchemas[i])
		}
	}
	if s.AdditionalProperties != nil {
		checkStructural(t, at+".additionalProperties", s.AdditionalProperties.Schema)
	}
}
