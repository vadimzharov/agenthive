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
	Spec              AgentTemplateSpec `json:"spec"`
}

// +kubebuilder:object:root=true
type AgentTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentTemplate `json:"items"`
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
}

type AgentTemplateParameter struct {
	Field    string                      `json:"field"`
	Required bool                        `json:"required,omitempty"`
	Allowed  []AgentTemplateAllowedValue `json:"allowed,omitempty"`
}

type AgentTemplateAllowedValue struct {
	URL    string `json:"url"`
	Branch string `json:"branch,omitempty"`
}
