package v1alpha1

import (
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// EgressPreset is a reusable set of additional outbound network allowances.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=egp,categories=agenthive
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
// +kubebuilder:printcolumn:name="Attach",type=string,JSONPath=`.spec.attach`
// +kubebuilder:printcolumn:name="Valid",type=string,JSONPath=`.status.conditions[?(@.type==\"Valid\")].status`
type EgressPreset struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              EgressPresetSpec   `json:"spec"`
	Status            EgressPresetStatus `json:"status,omitempty"`
}

// EgressPresetList contains EgressPreset objects.
// +kubebuilder:object:root=true
type EgressPresetList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []EgressPreset `json:"items"`
}

// EgressPresetSpec describes the rules contributed by a preset.
type EgressPresetSpec struct {
	// DisplayName is shown to administrators and agent owners.
	// +kubebuilder:validation:MaxLength=80
	DisplayName string `json:"displayName"`
	// Description explains the destinations this preset allows.
	// +kubebuilder:validation:MaxLength=500
	Description string `json:"description,omitempty"`
	// Attach controls whether owners may select this preset.
	// +kubebuilder:validation:Enum=required;default;optional
	Attach string `json:"attach"`
	// Egress contains standard Kubernetes egress rules.
	// +kubebuilder:validation:MaxItems=64
	Egress []networkingv1.NetworkPolicyEgressRule `json:"egress,omitempty"`
	// Hosts contains Cilium FQDN egress allowances.
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:XValidation:rule="self.map(h, size(h.names)).sum() <= 128",message="hosts supports at most 128 names total"
	Hosts []EgressPresetHost `json:"hosts,omitempty"`
	// NoProxy contains hosts and single IPs that proxied agents bypass.
	// +optional
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:Pattern=`^\.?([a-z0-9]([-a-z0-9]*[a-z0-9])?\.)*[a-z0-9]([-a-z0-9]*[a-z0-9])?\.?$|^[0-9a-fA-F:.]+$`
	NoProxy []string `json:"noProxy,omitempty"`
}

// EgressPresetHost describes a set of FQDNs and optional ports.
type EgressPresetHost struct {
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:Pattern=`^(\*\.)?([a-z0-9]([-a-z0-9]*[a-z0-9])?\.)*[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Names []string `json:"names"`
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:XValidation:rule="self.all(p, !has(p.endPort) && (!has(p.port) || (type(p.port) == int && p.port >= 1 && p.port <= 65535)))",message="host ports must be single numeric ports from 1 to 65535"
	Ports []networkingv1.NetworkPolicyPort `json:"ports,omitempty"`
}

// EgressPresetStatus reports validation and whether a newer built-in exists.
type EgressPresetStatus struct {
	Conditions            []metav1.Condition `json:"conditions,omitempty"`
	NewerBuiltInAvailable bool               `json:"newerBuiltInAvailable,omitempty"`
	SeededHash            string             `json:"seededHash,omitempty"`
}
