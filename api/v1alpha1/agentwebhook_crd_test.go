package v1alpha1

import (
	"context"
	"os"
	"testing"

	apiextensions "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	celvalidation "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	openapivalidation "k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"
)

func TestAgentWebhookCRDValidationsAndDefaults(t *testing.T) {
	raw, err := os.ReadFile("../../charts/agenthive/templates/crds/agenthive.io_agentwebhooks.yaml")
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
	openAPISchemaValidator, _, err := openapivalidation.NewSchemaValidator(&internal)
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]interface{}{"spec": map[string]interface{}{"name": "issue-agent", "owner": "local:alice", "enabled": true, "auth": map[string]interface{}{"type": "token", "header": "X-Token"}, "prompt": "Investigate", "target": map[string]interface{}{"agent": map[string]interface{}{"id": "agent-id"}}}}
	validate := func(obj map[string]interface{}) bool {
		t.Helper()
		fullObj := map[string]interface{}{"apiVersion": "agenthive.io/v1alpha1", "kind": "AgentWebhook", "metadata": map[string]interface{}{"name": "test"}, "spec": obj["spec"]}
		errs, _ := validator.Validate(context.Background(), field.NewPath(""), structural, fullObj, nil, 100000)
		openAPIErrs := openAPISchemaValidator.Validate(fullObj).Errors
		if len(errs)+len(openAPIErrs) > 0 {
			t.Logf("CRD validation errors: CEL=%v OpenAPI=%v", errs, openAPIErrs)
		}
		return len(errs) == 0 && len(openAPIErrs) == 0
	}
	if !validate(base) {
		t.Fatal("valid AgentWebhook rejected by generated CRD")
	}
	invalid := map[string]interface{}{"spec": map[string]interface{}{"name": "issue-agent", "owner": "local:alice", "enabled": true, "auth": map[string]interface{}{"type": "token", "header": "X-Token"}, "prompt": "Investigate", "target": map[string]interface{}{"agent": map[string]interface{}{"id": "agent-id"}, "template": map[string]interface{}{"id": "template-id"}}}}
	if validate(invalid) {
		t.Fatal("target with both agent and template passed CEL validation")
	}
	filter := map[string]interface{}{"spec": map[string]interface{}{"name": "issue-agent", "owner": "local:alice", "enabled": true, "auth": map[string]interface{}{"type": "token", "header": "X-Token"}, "prompt": "Investigate", "target": map[string]interface{}{"agent": map[string]interface{}{"id": "agent-id"}}, "filters": []interface{}{map[string]interface{}{"header": "X-Event", "path": "event", "in": []interface{}{"issues"}}}}}
	if validate(filter) {
		t.Fatal("filter with both selectors passed CEL validation")
	}
	for _, tc := range []struct {
		name   string
		filter map[string]interface{}
		valid  bool
	}{
		{"in", map[string]interface{}{"header": "X-Event", "in": []interface{}{"issues"}}, true},
		{"notIn", map[string]interface{}{"header": "X-Event", "notIn": []interface{}{"push"}}, true},
		{"neither operator", map[string]interface{}{"header": "X-Event"}, false},
		{"both operators", map[string]interface{}{"header": "X-Event", "in": []interface{}{"issues"}, "notIn": []interface{}{"push"}}, false},
		{"empty in", map[string]interface{}{"header": "X-Event", "in": []interface{}{}}, false},
		{"empty notIn", map[string]interface{}{"header": "X-Event", "notIn": []interface{}{}}, false},
	} {
		t.Run("filter operators/"+tc.name, func(t *testing.T) {
			obj := map[string]interface{}{"spec": map[string]interface{}{"name": "issue-agent", "owner": "local:alice", "enabled": true, "auth": map[string]interface{}{"type": "token", "header": "X-Token"}, "prompt": "Investigate", "target": map[string]interface{}{"agent": map[string]interface{}{"id": "agent-id"}}, "filters": []interface{}{tc.filter}}}
			if got := validate(obj); got != tc.valid {
				t.Fatalf("filter valid=%t, want %t", got, tc.valid)
			}
		})
	}
	props := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties
	if got := props["maxPerHour"].Default; got == nil || string(got.Raw) != "20" {
		t.Fatalf("maxPerHour default=%v want 20", got)
	}
}

func TestAgentWebhookCRDLimits(t *testing.T) {
	raw, err := os.ReadFile("../../charts/agenthive/templates/crds/agenthive.io_agentwebhooks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatal(err)
	}
	props := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties
	assertDefault := func(schema apiextensionsv1.JSONSchemaProps, want string) {
		t.Helper()
		if schema.Default == nil || string(schema.Default.Raw) != want {
			t.Fatalf("default=%v want %s", schema.Default, want)
		}
	}
	assertDefault(props["maxPerHour"], "20")
	assertDefault(props["duplicates"].Properties["window"], `"24h"`)
	target := props["target"].Properties
	assertDefault(target["agent"].Properties["timeoutSeconds"], "3600")
	assertDefault(target["template"].Properties["maxRunning"], "3")
	assertDefault(target["template"].Properties["timeoutSeconds"], "3600")
	assertDefault(target["template"].Properties["deleteFinishedAfter"], `"24h"`)

	var internal apiextensions.JSONSchemaProps
	if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(crd.Spec.Versions[0].Schema.OpenAPIV3Schema, &internal, nil); err != nil {
		t.Fatal(err)
	}
	structural, err := schema.NewStructural(&internal)
	if err != nil {
		t.Fatal(err)
	}
	validator := celvalidation.NewValidator(structural, true, celconfig.PerCallLimit)
	openAPISchemaValidator, _, err := openapivalidation.NewSchemaValidator(&internal)
	if err != nil {
		t.Fatal(err)
	}
	valid := func(spec map[string]interface{}) bool {
		t.Helper()
		obj := map[string]interface{}{"apiVersion": "agenthive.io/v1alpha1", "kind": "AgentWebhook", "metadata": map[string]interface{}{"name": "test"}, "spec": spec}
		errs, _ := validator.Validate(context.Background(), field.NewPath(""), structural, obj, nil, 100000)
		return len(errs) == 0 && len(openAPISchemaValidator.Validate(obj).Errors) == 0
	}
	base := func() map[string]interface{} {
		return map[string]interface{}{"name": "hook", "owner": "local:alice", "enabled": true, "auth": map[string]interface{}{"type": "token", "header": "X-Token"}, "prompt": "Review", "target": map[string]interface{}{"template": map[string]interface{}{"id": "tpl"}}}
	}
	for _, tc := range []struct {
		name string
		edit func(map[string]interface{})
	}{
		{"maxRunning below", func(s map[string]interface{}) {
			s["target"].(map[string]interface{})["template"].(map[string]interface{})["maxRunning"] = int64(0)
		}},
		{"maxRunning above", func(s map[string]interface{}) {
			s["target"].(map[string]interface{})["template"].(map[string]interface{})["maxRunning"] = int64(11)
		}},
		{"template timeout below", func(s map[string]interface{}) {
			s["target"].(map[string]interface{})["template"].(map[string]interface{})["timeoutSeconds"] = int64(59)
		}},
		{"template timeout above", func(s map[string]interface{}) {
			s["target"].(map[string]interface{})["template"].(map[string]interface{})["timeoutSeconds"] = int64(86401)
		}},
		{"maxPerHour below", func(s map[string]interface{}) { s["maxPerHour"] = int64(0) }},
		{"maxPerHour above", func(s map[string]interface{}) { s["maxPerHour"] = int64(121) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := base()
			tc.edit(spec)
			if valid(spec) {
				t.Fatal("out-of-range spec accepted")
			}
		})
	}
	for _, tc := range []struct {
		name  string
		value int64
	}{
		{"agent timeout below", 59}, {"agent timeout above", 86401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := base()
			spec["target"] = map[string]interface{}{"agent": map[string]interface{}{"id": "agent-id", "timeoutSeconds": tc.value}}
			if valid(spec) {
				t.Fatal("out-of-range spec accepted")
			}
		})
	}
}
