package v1alpha1

import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AgentWebhook stores an owner's checked, fixed definition for starting work.
// Secret material is stored in a separately owned Secret.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=ahw,categories=agenthive
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
type AgentWebhook struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              AgentWebhookSpec   `json:"spec"`
	Status            AgentWebhookStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type AgentWebhookList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentWebhook `json:"items"`
}

// +kubebuilder:validation:XValidation:rule="has(self.agent) != has(self.template)",message="exactly one target is required"
type AgentWebhookTarget struct {
	Agent    *AgentWebhookAgentTarget    `json:"agent,omitempty"`
	Template *AgentWebhookTemplateTarget `json:"template,omitempty"`
}
type AgentWebhookAgentTarget struct {
	ID string `json:"id"`
	// +kubebuilder:default=3600
	// +kubebuilder:validation:Minimum=60
	// +kubebuilder:validation:Maximum=86400
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}
type AgentWebhookTemplateTarget struct {
	ID string `json:"id"`
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Type=object
	Parameters apiextensionsv1.JSON `json:"parameters,omitempty"`
	// +kubebuilder:default=3
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=10
	MaxRunning int32 `json:"maxRunning,omitempty"`
	// +kubebuilder:default=3600
	// +kubebuilder:validation:Minimum=60
	// +kubebuilder:validation:Maximum=86400
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
	// +kubebuilder:default="24h"
	DeleteFinishedAfter string `json:"deleteFinishedAfter,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="has(self.header) != has(self.path)",message="exactly one of header or path is required"
// +kubebuilder:validation:XValidation:rule="has(self.__in__) != has(self.notIn)",message="exactly one of in or notIn is required"
type AgentWebhookFilter struct {
	Header string `json:"header,omitempty"`
	Path   string `json:"path,omitempty"`
	// +kubebuilder:validation:MinItems=1
	In []string `json:"in,omitempty"`
	// +kubebuilder:validation:MinItems=1
	NotIn []string `json:"notIn,omitempty"`
}
type AgentWebhookVariable struct {
	Path    string   `json:"path"`
	Type    string   `json:"type"`
	Values  []string `json:"values,omitempty"`
	Pattern string   `json:"pattern,omitempty"`
	Default string   `json:"default,omitempty"`
}
type AgentWebhookRepository struct {
	URL    string `json:"url"`
	Branch string `json:"branch,omitempty"`
}
type AgentWebhookAuth struct {
	Type     string `json:"type"`
	Header   string `json:"header"`
	Prefix   string `json:"prefix,omitempty"`
	Encoding string `json:"encoding,omitempty"`
}

// +kubebuilder:validation:XValidation:rule="has(self.header) != has(self.path)",message="exactly one of header or path is required"
type AgentWebhookDuplicates struct {
	Header string `json:"header,omitempty"`
	Path   string `json:"path,omitempty"`
	// +kubebuilder:default="24h"
	Window string `json:"window,omitempty"`
}

type AgentWebhookSpec struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=54
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`
	Name         string                          `json:"name"`
	Description  string                          `json:"description,omitempty"`
	Owner        string                          `json:"owner"`
	Enabled      bool                            `json:"enabled"`
	Auth         AgentWebhookAuth                `json:"auth"`
	Filters      []AgentWebhookFilter            `json:"filters,omitempty"`
	Variables    map[string]AgentWebhookVariable `json:"variables,omitempty"`
	Prompt       string                          `json:"prompt"`
	Repositories []AgentWebhookRepository        `json:"repositories,omitempty"`
	Target       AgentWebhookTarget              `json:"target"`
	Duplicates   *AgentWebhookDuplicates         `json:"duplicates,omitempty"`
	// +kubebuilder:default=20
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=120
	MaxPerHour int32 `json:"maxPerHour,omitempty"`
}
type AgentWebhookStatus struct {
	History         []AgentWebhookDelivery        `json:"history,omitempty"`
	Ignored         []AgentWebhookIgnoredDelivery `json:"ignored,omitempty"`
	Started         int64                         `json:"started,omitempty"`
	AuthFailures    int64                         `json:"authFailures,omitempty"`
	LastAuthFailure *metav1.Time                  `json:"lastAuthFailure,omitempty"`
	DuplicateKeys   []AgentWebhookDuplicateKey    `json:"duplicateKeys,omitempty"`
	StartedTimes    []metav1.Time                 `json:"startedTimes,omitempty"`
}
type AgentWebhookDuplicateKey struct {
	Hash    string      `json:"hash"`
	Time    metav1.Time `json:"time"`
	TaskID  string      `json:"taskId,omitempty"`
	AgentID string      `json:"agentId,omitempty"`
}
type AgentWebhookDelivery struct {
	Time      metav1.Time       `json:"time"`
	Result    string            `json:"result"`
	Reason    string            `json:"reason,omitempty"`
	Variables map[string]string `json:"variables,omitempty"`
	AgentID   string            `json:"agentId,omitempty"`
	TaskID    string            `json:"taskId,omitempty"`
}
type AgentWebhookIgnoredDelivery struct {
	Time   metav1.Time `json:"time"`
	Filter int32       `json:"filter"`
	Value  string      `json:"value,omitempty"`
}
