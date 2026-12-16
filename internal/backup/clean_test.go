package backup

import (
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestCleanObjectKeepsOnlyAllowlistedFields(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "agenthive.io/v1alpha1",
		"kind":       "AgentInstance",
		"metadata": map[string]interface{}{
			"name":              "agent-id",
			"namespace":         "agenthive",
			"uid":               "old-uid",
			"resourceVersion":   "17",
			"creationTimestamp": "2026-01-01T00:00:00Z",
			"ownerReferences":   []interface{}{map[string]interface{}{"name": "old"}},
			"annotations":       map[string]interface{}{"keep": "yes", "drop": "no"},
		},
		"spec":   map[string]interface{}{"name": "Agent"},
		"status": map[string]interface{}{"tasks": []interface{}{}, "taskHandoff": map[string]interface{}{"summary": "done"}, "activeTask": map[string]interface{}{"id": "derived"}},
	}}

	clean := CleanObject(obj, []string{"keep"}, []string{"tasks", "taskHandoff"})
	metadata, _, _ := unstructured.NestedMap(clean.Object, "metadata")
	if _, exists := metadata["uid"]; exists {
		t.Fatal("uid was retained")
	}
	if metadata["annotations"].(map[string]interface{})["keep"] != "yes" {
		t.Fatal("allowlisted annotation was dropped")
	}
	if _, exists := metadata["annotations"].(map[string]interface{})["drop"]; exists {
		t.Fatal("unlisted annotation was retained")
	}
	status, _, _ := unstructured.NestedMap(clean.Object, "status")
	if !reflect.DeepEqual(status, map[string]interface{}{"tasks": []interface{}{}, "taskHandoff": map[string]interface{}{"summary": "done"}}) {
		t.Fatalf("status = %#v", status)
	}
	if _, exists := obj.Object["metadata"].(map[string]interface{})["uid"]; !exists {
		t.Fatal("CleanObject mutated the input")
	}
}
