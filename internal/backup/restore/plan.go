package restore

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// Cluster describes the read-only view needed to preview a restore.
type Cluster struct {
	Kubernetes                   kubernetes.Interface
	Dynamic                      dynamic.Interface
	Namespace, Service, AuthMode string
}

// Options contains administrator choices applied to preview calculations.
type Options struct {
	LeaveOutAPIKeys          bool
	StorageClassReplacements map[string]string
}

type Agent struct{ Name, Owner, Type, Outcome string }
type Difference struct{ Field, Backup, Current string }
type Plan struct {
	Empty                      bool           `json:"empty"`
	Found                      []string       `json:"found"`
	Counts                     map[string]int `json:"counts"`
	CreatedAt                  time.Time      `json:"createdAt"`
	AgentHiveVersion           string         `json:"agentHiveVersion"`
	FormatVersion, DataVersion int
	Agents                     []Agent      `json:"agents"`
	UnknownNamespaces          []string     `json:"unknownNamespaces"`
	StorageClasses             []string     `json:"storageClasses"`
	UnresolvedStorageClasses   []string     `json:"unresolvedStorageClasses"`
	Differences                []Difference `json:"differences"`
	APIKeys                    int          `json:"apiKeys"`
	LeaveOutAPIKeys            bool         `json:"leaveOutAPIKeys"`
	SecretValues               bool         `json:"secretValues"`
}

// Plan inspects the target cluster and backup without changing either.
func (b *Backup) Plan(ctx context.Context, c Cluster, options Options) (*Plan, error) {
	if c.Kubernetes == nil || c.Dynamic == nil || c.Namespace == "" {
		return nil, fmt.Errorf("Kubernetes clients and install namespace are required")
	}
	p := &Plan{Empty: true, Found: []string{}, Counts: map[string]int{}, CreatedAt: b.Manifest.CreatedAt, AgentHiveVersion: b.Manifest.AgentHiveVersion, FormatVersion: b.Manifest.FormatVersion, DataVersion: b.Manifest.DataVersion, Agents: []Agent{}, UnknownNamespaces: []string{}, StorageClasses: []string{}, UnresolvedStorageClasses: []string{}, Differences: []Difference{}, LeaveOutAPIKeys: options.LeaveOutAPIKeys}
	if b.Manifest.Includes != nil {
		p.SecretValues = b.Manifest.Includes.SecretValues
	}
	backupIDs := map[string]bool{}
	defaultStorageClass := ""
	for _, obj := range b.Objects {
		p.Counts[obj.GetKind()]++
		if obj.GetKind() == "AgentInstance" {
			backupIDs[obj.GetName()] = true
		}
		if obj.GetKind() == "Secret" && stringsHasPrefix(obj.GetName(), "agenthive-key-") {
			p.APIKeys++
		}
		if obj.GetKind() == "ConfigMap" && obj.GetName() == "agent-settings" {
			defaultStorageClass, _, _ = unstructured.NestedString(obj.Object, "data", "global.storageClassName")
		}
	}
	found := map[string]bool{}
	for _, kind := range []string{"AgentInstance", "AgentCapability", "AgentTemplate", "AgentWebhook", "AgentDefinition", "EgressPreset"} {
		entry, _ := backup.Match(kind, "x")
		list, err := c.Dynamic.Resource(entry.Resource).Namespace(c.Namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, fmt.Errorf("inspect current %s: %w", kind, err)
		}
		for _, obj := range list.Items {
			if isNonBuiltin(obj) {
				found[kind+"/"+obj.GetName()] = true
			}
		}
	}
	for _, kind := range []string{"ConfigMap", "Secret"} {
		var names []string
		if kind == "ConfigMap" {
			list, e := c.Kubernetes.CoreV1().ConfigMaps(c.Namespace).List(ctx, metav1.ListOptions{})
			if e != nil {
				return nil, fmt.Errorf("inspect current ConfigMaps: %w", e)
			}
			for _, x := range list.Items {
				names = append(names, x.Name)
			}
		} else {
			list, e := c.Kubernetes.CoreV1().Secrets(c.Namespace).List(ctx, metav1.ListOptions{})
			if e != nil {
				return nil, fmt.Errorf("inspect current Secrets: %w", e)
			}
			for _, x := range list.Items {
				names = append(names, x.Name)
			}
		}
		for _, name := range names {
			if entry, ok := backup.Match(kind, name); ok && entry.Decision != backup.LeftOut && (kind != "ConfigMap" || (name != "agent-settings" && name != "agenthive-known-users" && name != "agenthive-capability-migration" && name != "agenthive-opencode-seed-migration")) {
				found[kind+"/"+name] = true
			}
		}
	}
	for item := range found {
		p.Found = append(p.Found, item)
	}
	sort.Strings(p.Found)
	p.Empty = len(p.Found) == 0
	known := map[string]bool{}
	for _, obj := range b.Objects {
		if obj.GetKind() == "AgentInstance" {
			id := obj.GetName()
			known["hive-"+id] = true
			spec, _, _ := unstructured.NestedMap(obj.Object, "spec")
			owner, _ := spec["owner"].(string)
			typ, _ := spec["agentType"].(string)
			nsName := "hive-" + id
			outcome := "notDeployed"
			ns, err := c.Kubernetes.CoreV1().Namespaces().Get(ctx, nsName, metav1.GetOptions{})
			if err == nil {
				if ns.DeletionTimestamp != nil {
					outcome = "wait"
				} else if ns.Labels["agenthive.io/instance-id"] != id {
					outcome = "conflict"
				} else {
					outcome = "connect"
				}
			} else if !apierrors.IsNotFound(err) {
				return nil, fmt.Errorf("inspect namespace for AgentInstance/%s: %w", id, err)
			}
			p.Agents = append(p.Agents, Agent{Name: obj.GetName(), Owner: owner, Type: typ, Outcome: outcome})
		}
	}
	nss, err := c.Kubernetes.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list namespaces: %w", err)
	}
	for _, ns := range nss.Items {
		if stringsHasPrefix(ns.Name, "hive-") && !known[ns.Name] {
			p.UnknownNamespaces = append(p.UnknownNamespaces, ns.Name)
		}
	}
	sort.Strings(p.UnknownNamespaces)
	classes := map[string]bool{}
	if defaultStorageClass != "" {
		if replacement := options.StorageClassReplacements[defaultStorageClass]; replacement != "" {
			defaultStorageClass = replacement
		}
		classes[defaultStorageClass] = true
	}
	for _, obj := range b.Objects {
		if obj.GetKind() == "AgentInstance" {
			name, _, _ := unstructured.NestedString(obj.Object, "spec", "storageClassName")
			if name != "" {
				if replacement := options.StorageClassReplacements[name]; replacement != "" {
					name = replacement
				}
				classes[name] = true
			}
		}
	}
	classList, err := c.Kubernetes.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list StorageClasses: %w", err)
	}
	available := map[string]bool{}
	for _, sc := range classList.Items {
		available[sc.Name] = true
	}
	for name := range classes {
		p.StorageClasses = append(p.StorageClasses, name)
		if !available[name] {
			p.UnresolvedStorageClasses = append(p.UnresolvedStorageClasses, name)
		}
	}
	sort.Strings(p.StorageClasses)
	sort.Strings(p.UnresolvedStorageClasses)
	runtimeClasses, err := c.Kubernetes.NodeV1().RuntimeClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list RuntimeClasses: %w", err)
	}
	runtimeAvailable := map[string]bool{}
	for _, rc := range runtimeClasses.Items {
		runtimeAvailable[rc.Name] = true
	}
	for _, obj := range b.Objects {
		if obj.GetKind() != "AgentInstance" {
			continue
		}
		name, _, _ := unstructured.NestedString(obj.Object, "spec", "runtimeClassName")
		if name != "" && !runtimeAvailable[name] {
			p.Differences = append(p.Differences, Difference{Field: "runtimeClass", Backup: name, Current: "missing"})
		}
	}
	if b.Manifest.Namespace != c.Namespace {
		p.Differences = append(p.Differences, Difference{Field: "namespace", Backup: b.Manifest.Namespace, Current: c.Namespace})
	}
	if b.Manifest.Service != c.Service {
		p.Differences = append(p.Differences, Difference{Field: "service", Backup: b.Manifest.Service, Current: c.Service})
	}
	if b.Manifest.AuthMode != c.AuthMode {
		p.Differences = append(p.Differences, Difference{Field: "auth.mode", Backup: b.Manifest.AuthMode, Current: c.AuthMode})
	}
	return p, nil
}

func stringsHasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
func isNonBuiltin(o unstructured.Unstructured) bool {
	annotations := o.GetAnnotations()
	return annotations["agenthive.io/seeded-spec-hash"] == "" && annotations["agenthive.io/built-in-template"] != "true"
}
