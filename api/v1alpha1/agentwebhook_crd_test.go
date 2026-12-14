package v1alpha1

import (
	"context"
	"os"
	"testing"

	apiextensions "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	celvalidation "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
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
	base := map[string]interface{}{"spec": map[string]interface{}{"name": "issue-agent", "owner": "local:alice", "enabled": true, "auth": map[string]interface{}{"type": "token", "header": "X-Token"}, "prompt": "Investigate", "target": map[string]interface{}{"agent": map[string]interface{}{"id": "agent-id"}}}}
	validate := func(obj map[string]interface{}) bool {
		t.Helper()
		errs, _ := validator.Validate(context.Background(), field.NewPath(""), structural, obj, nil, 100000)
		return len(errs) == 0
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
	props := crd.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties
	if got := props["maxPerHour"].Default; got == nil || string(got.Raw) != "20" {
		t.Fatalf("maxPerHour default=%v want 20", got)
	}
}
