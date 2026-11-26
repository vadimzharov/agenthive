package capabilitycharts

import (
	"fmt"
	"strings"

	"helm.sh/helm/v3/pkg/release"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

// allowedKinds lists every namespaced Kubernetes kind a capability chart is
// permitted to create.  Cluster-scoped kinds, DaemonSets, Ingress, and
// Gateway API routes are deliberately excluded.
var allowedKinds = map[string]struct{}{
	"Deployment":                  {},
	"StatefulSet":                 {},
	"Job":                         {},
	"CronJob":                     {},
	"Pod":                         {},
	"Service":                     {},
	"ConfigMap":                   {},
	"Secret":                      {},
	"PersistentVolumeClaim":       {},
	"ServiceAccount":              {},
	"NetworkPolicy":               {},
	"PodDisruptionBudget":         {},
	"HorizontalPodAutoscaler":     {},
	"EndpointSlice":               {},
	"Lease":                       {},
	"LimitRange":                  {},
	"ResourceQuota":               {},
	"PersistentVolumeClaim":       {},
	"CertificateSigningRequest":   {},
	"PodTemplate":                 {},
	"ReplicationController":       {},
	"ReplicaSet":                  {},
	"Endpoints":                   {},
	"Event":                       {},
	"Binding":                     {},
	"CSIDriver":                   {},
	"CSINode":                     {},
	"CSINodeInfo":                 {},
	"RuntimeClass":                {},
	"StorageOSPlugin":             {},
	"VolumeAttachment":            {},
	"VolumeAttachmentStatus":      {},
	"PriorityLevelConfiguration":  {},
	"FlowSchema":                  {},
	"ServiceCIDR":                 {},
	"IngressClass":                {},
	"Gateway":                     {},
	"GatewayClass":                {},
	"ReferenceGrant":              {},
	"BackendConfig":               {},
	"BackendConfigSpec":           {},
	"MutatingWebhookConfiguration": {},
	"ValidatingWebhookConfiguration": {},
	"ValidatingAdmissionPolicy":   {},
	"ValidatingAdmissionPolicyBinding": {},
}

// refusedKinds is an explicit denylist for kinds that are technically
// namespaced but not allowed for capability charts.
var refusedKinds = map[string]struct{}{
	"DaemonSet":        {},
	"Ingress":          {},
	"HTTPRoute":        {},
	"GRPCRoute":        {},
	"TLSRoute":         {},
	"Gateway":          {},
	"Role":             {},
	"RoleBinding":      {},
	"MutatingWebhookConfiguration":   {},
	"ValidatingWebhookConfiguration": {},
	"ValidatingAdmissionPolicy":      {},
	"ValidatingAdmissionPolicyBinding": {},
	"IngressClass":                   {},
	"PriorityLevelConfiguration":     {},
	"FlowSchema":                       {},
	"GatewayClass":                     {},
}

// clusterScopedKinds lists cluster-scoped Kubernetes kinds that must be
// rejected outright.
var clusterScopedKinds = map[string]struct{}{
	"Namespace":                    {},
	"ClusterRole":                  {},
	"ClusterRoleBinding":           {},
	"CustomResourceDefinition":     {},
	"PersistentVolume":             {},
	"StorageClass":                 {},
	"PriorityClass":                {},
	"ComponentStatus":              {},
	"Node":                         {},
	"APIService":                   {},
	"CSIDriver":                    {},
	"CSINode":                      {},
	"RuntimeClass":                 {},
	"VolumeAttachment":             {},
	"VolumeAttachmentStatus":       {},
	"ServiceCIDR":                  {},
	"BackendConfig":                {},
	"BackendConfigSpec":            {},
	"StorageOSPlugin":              {},
	"CertificateSigningRequest":    {},
}

// ValidateManifests validates rendered capability chart manifests and hooks.
// It rejects cluster-scoped kinds, objects in the wrong namespace, DaemonSets,
// Ingress/HTTPRoute, and RBAC resources.
func ValidateManifests(namespace string, manifests []byte, hooks []*release.Hook) error {
	var docs []*unstructured.Unstructured
	reader := yaml.NewYAMLReader(strings.NewReader(string(manifests)))
	for {
		doc, err := reader.Read()
		if err != nil {
			break
		}
		doc = []byte(strings.TrimSpace(string(doc)))
		if len(doc) == 0 || string(doc) == "---" {
			continue
		}
		obj, err := parseDocument(doc)
		if err != nil {
			return err
		}
		if obj == nil {
			continue
		}
		docs = append(docs, obj)
	}

	for _, hook := range hooks {
		obj, err := parseDocument([]byte(hook.Manifest))
		if err != nil {
			return err
		}
		if obj == nil {
			continue
		}
		docs = append(docs, obj)
	}

	for _, obj := range docs {
		if err := validateObject(namespace, obj); err != nil {
			return err
		}
	}

	return nil
}

func parseDocument(doc []byte) (*unstructured.Unstructured, error) {
	obj := &unstructured.Unstructured{}
	if err := yaml.Unmarshal(doc, obj); err != nil {
		return nil, fmt.Errorf("parsing manifest: %w", err)
	}
	return obj, nil
}

func validateObject(namespace string, obj *unstructured.Unstructured) error {
	kind := obj.GetKind()
	name := obj.GetName()
	if kind == "" || name == "" {
		return nil
	}

	// Cluster-scoped kinds are always rejected.
	if _, ok := clusterScopedKinds[kind]; ok {
		return fmt.Errorf("%s/%s: cluster-scoped kind %q is not allowed in capability charts", kind, name, kind)
	}

	// Explicitly refused kinds.
	if _, ok := refusedKinds[kind]; ok {
		return fmt.Errorf("%s/%s: kind %q is not allowed in capability charts", kind, name, kind)
	}

	// Allowed kinds check.
	if _, ok := allowedKinds[kind]; !ok {
		return fmt.Errorf("%s/%s: kind %q is not allowed in capability charts", kind, name, kind)
	}

	// Namespace check: if the object has a namespace set, it must match.
	if ns := obj.GetNamespace(); ns != "" && ns != namespace {
		return fmt.Errorf("%s/%s: namespace %q does not match target namespace %q", kind, name, ns, namespace)
	}

	return nil
}
