package v1alpha1

import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AgentTemplate stores a reusable agent create request.
// +kubebuilder:object:root=true
// +kubebuilder:resource:shortName=agt,categories=agenthive
type AgentTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              AgentTemplateSpec   `json:"spec"`
	Status            AgentTemplateStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type AgentTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentTemplate `json:"items"`
}

type AgentTemplateStatus struct {
	BuiltInGeneration     int64  `json:"builtInGeneration,omitempty"`
	SeededHash            string `json:"seededHash,omitempty"`
	NewerBuiltInAvailable bool   `json:"newerBuiltInAvailable,omitempty"`
}

type AgentTemplateSpec struct {
	Name        string                   `json:"name"`
	Owner       string                   `json:"owner"`
	Shared      bool                     `json:"shared,omitempty"`
	Description string                   `json:"description,omitempty"`
	Instance    apiextensionsv1.JSON     `json:"instance"`
	Parameters  []AgentTemplateParameter `json:"parameters,omitempty"`
	UpdatedBy   string                   `json:"updatedBy,omitempty"`
	UpdatedAt   *metav1.Time             `json:"updatedAt,omitempty"`
	BuiltIn     bool                     `json:"builtIn,omitempty"`
	Hidden      bool                     `json:"hidden,omitempty"`
}

type AgentTemplateParameter struct {
	Field    string                        `json:"field"`
	Required bool                          `json:"required,omitempty"`
	Allowed  []AgentTemplateAllowedValue   `json:"allowed,omitempty"`
	Needs    []AgentTemplateCredentialNeed `json:"needs,omitempty"`
}

// AgentTemplateCredentialNeed describes a credential a template deployer may provide.
type AgentTemplateCredentialNeed struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Kind     string   `json:"kind"`
	AnyKeys  []string `json:"anyKeys,omitempty"`
	EnvVar   string   `json:"envVar,omitempty"`
	Required bool     `json:"required,omitempty"`
	Help     string   `json:"help,omitempty"`
}

type AgentTemplateAllowedValue struct {
	URL    string `json:"url"`
	Branch string `json:"branch,omitempty"`
}
