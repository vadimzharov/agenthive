// Package v1alpha1 holds AgentHive's Kubernetes API types (group
// agenthive.io). See docs/design/operator.md: AgentInstance replaces the
// per-instance "instance-<name>" ConfigMap records, and is reconciled by a
// controller from issue #140 on. Until then (#138, #139) nothing reads or
// writes it.
//
// Regenerate the deepcopy code and the CRD after changing these types:
//
//	go generate ./api/...
//
// +kubebuilder:object:generate=true
// +groupName=agenthive.io
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

//go:generate controller-gen object paths=./...
//go:generate controller-gen crd paths=./... output:crd:artifacts:config=../../charts/agenthive/templates/crds

// GroupVersion is the API group and version of every type in this package.
var GroupVersion = schema.GroupVersion{Group: "agenthive.io", Version: "v1alpha1"}

var (
	// SchemeBuilder registers this package's types with a runtime.Scheme.
	SchemeBuilder = runtime.NewSchemeBuilder(addKnownTypes)
	// AddToScheme adds this package's types to a scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)

func addKnownTypes(scheme *runtime.Scheme) error {
	scheme.AddKnownTypes(GroupVersion, &AgentInstance{}, &AgentInstanceList{}, &AgentCapability{}, &AgentCapabilityList{}, &AgentDefinition{}, &AgentDefinitionList{}, &AgentTemplate{}, &AgentTemplateList{})
	metav1.AddToGroupVersion(scheme, GroupVersion)
	return nil
}
