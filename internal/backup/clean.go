package backup

import (
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// CleanObject removes cluster-specific metadata and keeps only the explicitly
// allowed annotations and status fields. The returned object is independent
// of obj.
func CleanObject(obj *unstructured.Unstructured, keepAnnotations, keepStatusFields []string) *unstructured.Unstructured {
	clean := obj.DeepCopy()
	metadata, _, _ := unstructured.NestedMap(clean.Object, "metadata")
	for _, field := range []string{"uid", "resourceVersion", "generation", "creationTimestamp", "deletionTimestamp", "deletionGracePeriodSeconds", "managedFields", "ownerReferences", "finalizers", "selfLink", "generateName"} {
		delete(metadata, field)
	}
	if annotations, ok := metadata["annotations"].(map[string]interface{}); ok {
		allowed := make(map[string]interface{})
		for _, key := range keepAnnotations {
			if value, exists := annotations[key]; exists {
				allowed[key] = value
			}
		}
		if len(allowed) == 0 {
			delete(metadata, "annotations")
		} else {
			metadata["annotations"] = allowed
		}
	}
	clean.Object["metadata"] = metadata
	if status, ok, _ := unstructured.NestedMap(clean.Object, "status"); ok {
		allowed := make(map[string]interface{})
		for _, field := range keepStatusFields {
			if value, exists := status[field]; exists {
				allowed[field] = value
			}
		}
		if len(allowed) == 0 {
			delete(clean.Object, "status")
		} else {
			clean.Object["status"] = allowed
		}
	}
	return clean
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if strings.EqualFold(candidate, value) {
			return true
		}
	}
	return false
}
