package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// Team is a group of agents of one owner that can ask each other through Chat.
// +kubebuilder:object:root=true
// +kubebuilder:resource:categories=agenthive
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
type Team struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              TeamSpec `json:"spec"`
}

// +kubebuilder:object:root=true
type TeamList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Team `json:"items"`
}

type TeamSpec struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Name string `json:"name"`
	// +kubebuilder:validation:MinLength=1
	Owner string `json:"owner"`
	// +listType=map
	// +listMapKey=agentId
	// +kubebuilder:validation:MaxItems=20
	Agents    []TeamAgent  `json:"agents,omitempty"`
	UpdatedBy string       `json:"updatedBy,omitempty"`
	UpdatedAt *metav1.Time `json:"updatedAt,omitempty"`
}

// TeamAgent is an agent in a team. Its role is how the others address it.
type TeamAgent struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	AgentID string `json:"agentId"`
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`
	// +kubebuilder:validation:XValidation:rule="self != 'owner'",message="owner is reserved"
	Role string `json:"role"`
	// Description is what the others read to decide whom to ask.
	// +kubebuilder:validation:MaxLength=300
	Description string `json:"description,omitempty"`
}
