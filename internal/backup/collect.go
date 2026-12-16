package backup

import (
	"context"
	"fmt"
	"sort"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"
)

// CollectOptions controls which optional data is included.
type CollectOptions struct {
	Namespace           string
	IncludeSecretValues bool
	ChartSecretNames    map[string]bool
	LocalUsersSecret    string
}

// Collection is the ordered set of objects and diagnostics for a backup.
type Collection struct {
	Objects  []*unstructured.Unstructured
	Warnings []string
	Counts   map[string]int
}

// SecretMetadataLister lists Secret names and metadata without fetching data.
type SecretMetadataLister interface {
	ListSecretMetadata(context.Context, string) (*metav1.PartialObjectMetadataList, error)
}

// KubernetesSecretMetadataLister uses Kubernetes partial metadata responses,
// so backups without secret values never fetch Secret data.
type KubernetesSecretMetadataLister struct {
	Client metadata.Interface
}

// ListSecretMetadata lists only Secret metadata in namespace.
func (l KubernetesSecretMetadataLister) ListSecretMetadata(ctx context.Context, namespace string) (*metav1.PartialObjectMetadataList, error) {
	return l.Client.Resource(secrets).Namespace(namespace).List(ctx, metav1.ListOptions{})
}

// Collect reads registered objects from the AgentHive namespace. Agent
// records are returned first, before definitions and other referenced data.
func Collect(ctx context.Context, kube kubernetes.Interface, dyn dynamic.Interface, secretMetadata SecretMetadataLister, options CollectOptions) (*Collection, error) {
	if options.Namespace == "" {
		return nil, fmt.Errorf("namespace is required")
	}
	collection := &Collection{Warnings: []string{}, Counts: map[string]int{}}
	webhookNames := map[string]bool{}
	for _, entry := range Registry {
		if entry.Kind != "AgentInstance" && entry.Resource.Group != "agenthive.io" {
			continue
		}
		list, err := dyn.Resource(entry.Resource).Namespace(options.Namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", entry.Kind, err)
		}
		for index := range list.Items {
			obj := &list.Items[index]
			obj.SetKind(entry.Kind)
			obj.SetAPIVersion(entry.Resource.Group + "/" + entry.Resource.Version)
			if entry.Resource.Group == "" {
				obj.SetAPIVersion(entry.Resource.Version)
			}
			if entry.Kind == "AgentWebhook" {
				webhookNames[obj.GetName()] = true
			}
			appendRegistered(collection, entry, obj, options.IncludeSecretValues)
		}
	}

	configMapList, err := kube.CoreV1().ConfigMaps(options.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list ConfigMaps: %w", err)
	}
	for index := range configMapList.Items {
		obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&configMapList.Items[index])
		if err != nil {
			return nil, fmt.Errorf("convert ConfigMap: %w", err)
		}
		unstructuredObject := &unstructured.Unstructured{Object: obj}
		unstructuredObject.SetKind("ConfigMap")
		unstructuredObject.SetAPIVersion("v1")
		entry, ok := Match("ConfigMap", unstructuredObject.GetName())
		if !ok {
			collection.Warnings = append(collection.Warnings, "unlisted ConfigMap: "+unstructuredObject.GetName())
			continue
		}
		appendRegistered(collection, entry, unstructuredObject, options.IncludeSecretValues)
	}

	secretList, err := secretMetadata.ListSecretMetadata(ctx, options.Namespace)
	if err != nil {
		return nil, fmt.Errorf("list Secret metadata: %w", err)
	}
	for index := range secretList.Items {
		name := secretList.Items[index].GetName()
		var entry Entry
		var ok bool
		if webhookNames[name] {
			for _, candidate := range Registry {
				if candidate.Kind == "Secret" && candidate.Name == "@AgentWebhook" {
					entry, ok = candidate, true
					entry.Name = name
					break
				}
			}
		} else {
			entry, ok = Match("Secret", name)
			if !ok && options.LocalUsersSecret != "" && name == options.LocalUsersSecret {
				entry, ok = Entry{Kind: "Secret", Resource: secrets, Name: name, Decision: Secret}, true
			}
		}
		if !ok {
			if knownChartSecret(name, options.ChartSecretNames) || name == "kube-root-ca.crt" || strings.HasPrefix(name, "sh.helm.release.v1.") {
				continue
			}
			collection.Warnings = append(collection.Warnings, "unlisted Secret: "+name)
			continue
		}
		var unstructuredObject *unstructured.Unstructured
		if entry.Decision == Secret && options.IncludeSecretValues {
			secret, err := kube.CoreV1().Secrets(options.Namespace).Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return nil, fmt.Errorf("read registered Secret %q: %w", name, err)
			}
			obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(secret)
			if err != nil {
				return nil, fmt.Errorf("convert Secret %q: %w", name, err)
			}
			unstructuredObject = &unstructured.Unstructured{Object: obj}
			unstructuredObject.SetKind("Secret")
			unstructuredObject.SetAPIVersion("v1")
		} else {
			continue
		}
		appendRegistered(collection, entry, unstructuredObject, options.IncludeSecretValues)
	}
	collection.Warnings = append(collection.Warnings, brokenReferences(collection.Objects)...)
	sort.Strings(collection.Warnings)
	return collection, nil
}

func brokenReferences(objects []*unstructured.Unstructured) []string {
	known := map[string]map[string]bool{}
	for _, object := range objects {
		kind := object.GetKind()
		if known[kind] == nil {
			known[kind] = map[string]bool{}
		}
		known[kind][object.GetName()] = true
	}
	warnings := []string{}
	check := func(source, kind, name string) {
		if name != "" && !known[kind][name] {
			warnings = append(warnings, "broken reference: "+source+" refers to missing "+kind+"/"+name)
		}
	}
	for _, object := range objects {
		source := object.GetKind() + "/" + object.GetName()
		switch object.GetKind() {
		case "AgentInstance":
			spec, _, _ := unstructured.NestedMap(object.Object, "spec")
			check(source, "AgentDefinition", stringValue(spec["agentType"]))
			check(source, "AgentInstance", stringValue(spec["parentId"]))
			check(source, "AgentWebhook", stringValue(spec["webhookId"]))
			for _, preset := range stringSlice(spec["egressPresets"]) {
				check(source, "EgressPreset", preset)
			}
			for _, id := range credentialIDs(spec) {
				check(source, "ConfigMap", "credential-"+id)
			}
		case "AgentDefinition":
			credential, _, _ := unstructured.NestedString(object.Object, "spec", "install", "pullCredential")
			if credential != "" {
				check(source, "ConfigMap", "credential-"+credential)
			}
		case "AgentWebhook":
			target, _, _ := unstructured.NestedMap(object.Object, "spec", "target")
			if agent, ok := target["agent"].(map[string]interface{}); ok {
				check(source, "AgentInstance", stringValue(agent["id"]))
			}
			if template, ok := target["template"].(map[string]interface{}); ok {
				check(source, "AgentTemplate", stringValue(template["id"]))
			}
		}
	}
	return warnings
}

func credentialIDs(spec map[string]interface{}) []string {
	ids := []string{}
	for _, field := range []string{"sshCredentialId", "envCredentialIds", "fileCredentialIds", "dockerConfigCredentialIds"} {
		if value, ok := spec[field].(string); ok && value != "" {
			ids = append(ids, value)
		}
		ids = append(ids, stringSlice(spec[field])...)
	}
	return ids
}

func stringValue(value interface{}) string {
	text, _ := value.(string)
	return text
}

func stringSlice(value interface{}) []string {
	items, _ := value.([]interface{})
	result := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			result = append(result, text)
		}
	}
	return result
}

func appendRegistered(collection *Collection, entry Entry, obj *unstructured.Unstructured, includeSecrets bool) {
	if entry.Decision == LeftOut || entry.Decision == Secret && !includeSecrets {
		return
	}
	if entry.Kind == "Secret" && obj.GetAnnotations()["agenthive.io/scope"] == "instance" {
		return
	}
	clean := CleanObject(obj, entry.Annotations, entry.StatusFields)
	collection.Objects = append(collection.Objects, clean)
	collection.Counts[entry.Kind]++
}

func knownChartSecret(name string, names map[string]bool) bool {
	return names[name]
}

// ChartSecretNames returns names referenced by the running AgentHive
// Deployment, including Secret-backed environment variables and volumes.
func ChartSecretNames(ctx context.Context, kube kubernetes.Interface, namespace, deployment string) (map[string]bool, error) {
	result := map[string]bool{}
	obj, err := kube.AppsV1().Deployments(namespace).Get(ctx, deployment, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read AgentHive Deployment: %w", err)
	}
	for _, pull := range obj.Spec.Template.Spec.ImagePullSecrets {
		result[pull.Name] = true
	}
	for _, container := range obj.Spec.Template.Spec.Containers {
		for _, env := range container.Env {
			if env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil {
				result[env.ValueFrom.SecretKeyRef.Name] = true
			}
			if env.Name != "AGENTHIVE_LOCAL_USERS_SECRET" && env.Value != "" && (strings.Contains(strings.ToUpper(env.Name), "SECRET") || strings.HasPrefix(env.Value, "secret:")) {
				result[strings.TrimPrefix(env.Value, "secret:")] = true
			}
		}
	}
	for _, volume := range obj.Spec.Template.Spec.Volumes {
		if volume.Secret != nil {
			result[volume.Secret.SecretName] = true
		}
	}
	return result, nil
}

// ChartLocalUsersSecret returns the configured local-users Secret name.
func ChartLocalUsersSecret(ctx context.Context, kube kubernetes.Interface, namespace, deployment string) (string, error) {
	obj, err := kube.AppsV1().Deployments(namespace).Get(ctx, deployment, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("read AgentHive Deployment: %w", err)
	}
	for _, container := range obj.Spec.Template.Spec.Containers {
		for _, env := range container.Env {
			if env.Name == "AGENTHIVE_LOCAL_USERS_SECRET" {
				return env.Value, nil
			}
		}
	}
	return "agenthive-local-users", nil
}

// ChartAuthMode reads the auth mode that AgentHive started with.
func ChartAuthMode(ctx context.Context, kube kubernetes.Interface, namespace, deployment string) (string, error) {
	obj, err := kube.AppsV1().Deployments(namespace).Get(ctx, deployment, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("read AgentHive Deployment: %w", err)
	}
	for _, container := range obj.Spec.Template.Spec.Containers {
		for _, env := range container.Env {
			if env.Name == "AGENTHIVE_AUTH_MODE" {
				return env.Value, nil
			}
		}
	}
	return "", nil
}
