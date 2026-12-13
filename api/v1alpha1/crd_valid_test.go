package v1alpha1

import (
	"context"
	"os"
	"testing"

	apiextensions "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	celvalidation "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	apiextensionsvalidation "k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"
)

const agentDefinitionCRDPath = "../../charts/agenthive/templates/crds/agenthive.io_agentdefinitions.yaml"

func TestAgentDefinitionCRDValidations(t *testing.T) {
	raw, err := os.ReadFile(agentDefinitionCRDPath)
	if err != nil {
		t.Fatal(err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatal(err)
	}
	var internal apiextensions.JSONSchemaProps
	if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(crd.Spec.Versions[0].Schema.OpenAPIV3Schema, &internal, nil); err != nil {
		t.Fatal(err)
	}
	structural, err := schema.NewStructural(&internal)
	if err != nil {
		t.Fatal(err)
	}
	validator := celvalidation.NewValidator(structural, true, celconfig.PerCallLimit)
	if validator == nil {
		t.Fatal("generated AgentDefinition schema has no CEL validations")
	}

	tests := []struct {
		name string
		obj  map[string]interface{}
		want bool
	}{
		{"image and npm", map[string]interface{}{"spec": map[string]interface{}{"install": map[string]interface{}{"image": "example", "npm": map[string]interface{}{}, "baseImage": "example"}}}, true},
		{"neither image nor npm", map[string]interface{}{"spec": map[string]interface{}{"install": map[string]interface{}{}}}, true},
		{"one session capture method", map[string]interface{}{"spec": map[string]interface{}{"task": map[string]interface{}{"session": map[string]interface{}{"generate": "uuid"}}}}, false},
		{"two session capture methods", map[string]interface{}{"spec": map[string]interface{}{"task": map[string]interface{}{"session": map[string]interface{}{"generate": "uuid", "fromOutput": "output"}}}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs, _ := validator.Validate(context.Background(), field.NewPath(""), structural, tt.obj, nil, 100000)
			if got := len(errs) > 0; got != tt.want {
				t.Errorf("CEL validation errors = %v, want errors %v", errs, tt.want)
			}
		})
	}

	validateField := func(fieldName string, value interface{}) bool {
		t.Helper()
		props := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties
		var property apiextensionsv1.JSONSchemaProps
		switch fieldName {
		case "npm.version":
			property = props["install"].Properties["npm"].Properties["version"]
		case "modes":
			property = props["modes"]
		default:
			t.Fatalf("unknown test field %q", fieldName)
		}
		var internalProperty apiextensions.JSONSchemaProps
		if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(&property, &internalProperty, nil); err != nil {
			t.Fatal(err)
		}
		sv, _, err := apiextensionsvalidation.NewSchemaValidator(&internalProperty)
		if err != nil {
			t.Fatal(err)
		}
		return len(apiextensionsvalidation.ValidateCustomResource(nil, value, sv)) == 0
	}
	if validateField("npm.version", "not-semver") {
		t.Error("bad npm version passed the generated schema")
	}
	if validateField("modes", []interface{}{"unknown"}) {
		t.Error("bad mode passed the generated schema")
	}
}
