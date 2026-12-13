package v1alpha1

import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AgentTemplate stores a reusable agent create request.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=agt,categories=agenthive
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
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
	BuiltInGeneration int64 `json:"builtInGeneration,omitempty"`
	// +kubebuilder:validation:MaxLength=64
	SeededHash            string `json:"seededHash,omitempty"`
	NewerBuiltInAvailable bool   `json:"newerBuiltInAvailable,omitempty"`
}

type AgentTemplateSpec struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// +kubebuilder:validation:MinLength=1
	Owner       string `json:"owner"`
	Shared      bool   `json:"shared,omitempty"`
	Description string `json:"description,omitempty"`
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Type=object
	Instance apiextensionsv1.JSON `json:"instance"`
	// +kubebuilder:validation:MaxItems=5
	Parameters []AgentTemplateParameter `json:"parameters,omitempty"`
	UpdatedBy  string                   `json:"updatedBy,omitempty"`
	UpdatedAt  *metav1.Time             `json:"updatedAt,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="!has(self.needs) || self.field == 'credentials'",message="needs is only valid for credentials"
type AgentTemplateParameter struct {
	// +kubebuilder:validation:Enum=taskInstructions;repos;tags;credentials;llmGateway
	Field    string                      `json:"field"`
	Required bool                        `json:"required,omitempty"`
	Allowed  []AgentTemplateAllowedValue `json:"allowed,omitempty"`
	// +listType=map
	// +listMapKey=id
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=10
	Needs []AgentTemplateCredentialNeed `json:"needs,omitempty"`
}

// AgentTemplateCredentialNeed describes a credential a template deployer may provide.
// +kubebuilder:validation:XValidation:rule="self.kind == 'env' ? has(self.anyKeys) && size(self.anyKeys) > 0 && !has(self.envVar) : self.kind == 'file' ? has(self.envVar) && size(self.envVar) > 0 && !has(self.anyKeys) : !has(self.anyKeys) && !has(self.envVar)",message="anyKeys is only valid for env needs and envVar is only valid for file needs"
type AgentTemplateCredentialNeed struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z0-9][a-z0-9-]*$`
	ID string `json:"id"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=80
	Label string `json:"label"`
	// +kubebuilder:validation:Enum=env;file;ssh;registry
	Kind string `json:"kind"`
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=253
	// +kubebuilder:validation:MaxItems=20
	// +listType=atomic
	AnyKeys []string `json:"anyKeys,omitempty"`
	// +kubebuilder:validation:MaxLength=253
	EnvVar   string `json:"envVar,omitempty"`
	Required bool   `json:"required,omitempty"`
	// +kubebuilder:validation:MaxLength=300
	Help string `json:"help,omitempty"`
}

type AgentTemplateAllowedValue struct {
	URL    string `json:"url"`
	Branch string `json:"branch,omitempty"`
}
