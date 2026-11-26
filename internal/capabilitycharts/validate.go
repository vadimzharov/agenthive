package capabilitycharts

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"

	"helm.sh/helm/v3/pkg/release"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
)

// allowedKinds lists every namespaced Kubernetes group-kind a capability chart
// is permitted to create. Cluster-scoped kinds, DaemonSets, Ingress, and
// Gateway API routes are deliberately excluded.
var allowedKinds = map[schema.GroupKind]struct{}{
	{Group: "apps", Kind: "Deployment"}:                     {},
	{Group: "apps", Kind: "StatefulSet"}:                    {},
	{Group: "batch", Kind: "Job"}:                           {},
	{Group: "batch", Kind: "CronJob"}:                       {},
	{Group: "", Kind: "Pod"}:                                {},
	{Group: "", Kind: "Service"}:                            {},
	{Group: "", Kind: "ConfigMap"}:                          {},
	{Group: "", Kind: "Secret"}:                             {},
	{Group: "", Kind: "PersistentVolumeClaim"}:              {},
	{Group: "", Kind: "ServiceAccount"}:                     {},
	{Group: "policy", Kind: "PodDisruptionBudget"}:          {},
	{Group: "autoscaling", Kind: "HorizontalPodAutoscaler"}: {},
}

// ValidateManifests validates rendered capability chart manifests and hooks.
// It rejects disallowed group-kinds, objects in the wrong namespace, Services
// exposed outside the cluster, and malformed objects.
func ValidateManifests(namespace string, manifests []byte, hooks []*release.Hook) error {
	var docs []*unstructured.Unstructured
	reader := yaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(manifests)))
	for {
		doc, err := reader.Read()
		if err != nil {
			if err == io.EOF {
				break
			}
			return err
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
			return fmt.Errorf("manifest is empty or invalid")
		}
		docs = append(docs, obj)
	}

	for _, hook := range hooks {
		obj, err := parseDocument([]byte(hook.Manifest))
		if err != nil {
			return err
		}
		if obj == nil {
			return fmt.Errorf("manifest is empty or invalid")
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
	apiVersion := obj.GetAPIVersion()
	kind := obj.GetKind()
	name := obj.GetName()
	generateName := obj.GetGenerateName()
	if apiVersion == "" || kind == "" {
		return fmt.Errorf("manifest must specify apiVersion and kind")
	}
	if name == "" && generateName == "" {
		return fmt.Errorf("%s/%s: name or generateName is required", kind, name)
	}

	groupVersion, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return fmt.Errorf("%s/%s: invalid apiVersion %q: %w", kind, name, apiVersion, err)
	}
	groupKind := schema.GroupKind{Group: groupVersion.Group, Kind: kind}
	if _, ok := allowedKinds[groupKind]; !ok {
		return fmt.Errorf("%s/%s: group-kind %q is not allowed in capability charts", kind, name, groupKind.String())
	}

	if ns := obj.GetNamespace(); ns != "" && ns != namespace {
		return fmt.Errorf("%s/%s: namespace %q does not match target namespace %q", kind, name, ns, namespace)
	}

	if groupKind == (schema.GroupKind{Group: "", Kind: "Service"}) {
		serviceType, found, err := unstructured.NestedString(obj.Object, "spec", "type")
		if err != nil {
			return fmt.Errorf("Service/%s: invalid type: %w", name, err)
		}
		if found && serviceType != "ClusterIP" {
			return fmt.Errorf("Service/%s: type %q is not allowed; only ClusterIP is permitted", name, serviceType)
		}
		if _, found, err := unstructured.NestedStringSlice(obj.Object, "spec", "externalIPs"); err != nil {
			return fmt.Errorf("Service/%s: invalid externalIPs: %w", name, err)
		} else if found {
			return fmt.Errorf("Service/%s: externalIPs are not allowed", name)
		}
	}

	return nil
}
