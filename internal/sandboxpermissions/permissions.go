// Package sandboxpermissions stores and validates administrator-defined RBAC
// rules that can be attached to K8s sandbox namespaces.
package sandboxpermissions

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const ConfigMapName = "agenthive-sandbox-permission-sets"
const dataKey = "sets.json"

type Set struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Rules       []rbacv1.PolicyRule `json:"rules"`
}

var namePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$`)

// Validate checks the stable name and the shape/safety of namespaced RBAC rules.
// Discovery failures and cluster-scoped resource matches are surfaced as warnings;
// the authorization boundary remains a Role in the sandbox namespace.
func Validate(s Set, d discovery.DiscoveryInterface) ([]string, error) {
	if !namePattern.MatchString(s.Name) {
		return nil, fmt.Errorf("name must be a DNS label of at most 40 characters")
	}
	if strings.TrimSpace(s.Description) == "" {
		return nil, fmt.Errorf("description is required")
	}
	if len(s.Rules) == 0 {
		return nil, fmt.Errorf("at least one RBAC rule is required")
	}
	warnings := []string{}
	resources := map[string]bool{}
	if d != nil {
		list, err := d.ServerPreferredResources()
		if err != nil {
			warnings = append(warnings, "Kubernetes resource discovery was incomplete; cluster-scope checks are best-effort")
		}
		for _, group := range list {
			if group == nil {
				continue
			}
			for _, r := range group.APIResources {
				if !r.Namespaced {
					apiGroup := ""
					if gv, err := schema.ParseGroupVersion(group.GroupVersion); err == nil {
						apiGroup = gv.Group
					}
					resources[apiGroup+":"+r.Name] = true
				}
			}
		}
	} else {
		warnings = append(warnings, "Kubernetes resource discovery unavailable; cluster-scope checks are best-effort")
	}
	for i, r := range s.Rules {
		if len(r.APIGroups) == 0 || len(r.Resources) == 0 || len(r.Verbs) == 0 {
			return nil, fmt.Errorf("rule %d requires apiGroups, resources, and verbs", i+1)
		}
		if len(r.NonResourceURLs) > 0 {
			return nil, fmt.Errorf("rule %d must contain namespaced resource rules only", i+1)
		}
		if contains(r.APIGroups, "*") || contains(r.Resources, "*") || contains(r.Verbs, "*") {
			return nil, fmt.Errorf("rule %d cannot contain wildcard permissions", i+1)
		}
		if contains(r.APIGroups, "rbac.authorization.k8s.io") {
			return nil, fmt.Errorf("rule %d cannot grant RBAC API access", i+1)
		}
		// Refuse write access to network policy resources in Cilium and
		// Calico API groups — they would bypass the sandbox egress guard.
		if hasNetworkPolicyWrite(r.APIGroups, r.Resources, r.Verbs) {
			return nil, fmt.Errorf("rule %d cannot grant write access to network policy resources (cilium.io, crd.projectcalico.org)", i+1)
		}
		for _, v := range r.Verbs {
			if v == "escalate" || v == "bind" || v == "impersonate" {
				return nil, fmt.Errorf("rule %d cannot grant verb %q", i+1, v)
			}
		}
		// "" is the core API group (pods, services, configmaps, ...), so an
		// empty API group is valid; whitespace around a name is not.
		for _, group := range r.APIGroups {
			if group != strings.TrimSpace(group) {
				return nil, fmt.Errorf("rule %d has an invalid API group %q", i+1, group)
			}
		}
		for _, values := range [][]string{r.Resources, r.Verbs} {
			for _, value := range values {
				if strings.TrimSpace(value) == "" {
					return nil, fmt.Errorf("rule %d contains an empty value", i+1)
				}
			}
		}
		for _, resource := range r.Resources {
			for _, group := range r.APIGroups {
				if resources[group+":"+resource] {
					warnings = append(warnings, fmt.Sprintf("%s/%s is cluster-scoped and will not be granted by a namespaced Role", group, resource))
				}
			}
		}
	}
	sort.Strings(warnings)
	return unique(warnings), nil
}

func unique(in []string) []string {
	out := in[:0]
	for _, s := range in {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}

type Store struct {
	Client    kubernetes.Interface
	Namespace string
}

func (s Store) List(ctx context.Context) ([]Set, error) {
	cm, err := s.Client.CoreV1().ConfigMaps(s.Namespace).Get(ctx, ConfigMapName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return []Set{}, nil
		}
		return nil, err
	}
	var sets []Set
	if err := json.Unmarshal([]byte(cm.Data[dataKey]), &sets); err != nil {
		return nil, fmt.Errorf("decode sandbox permission sets: %w", err)
	}
	if sets == nil {
		sets = []Set{}
	}
	return sets, nil
}

// Put replaces the collection using resourceVersion optimistic concurrency.
func (s Store) Put(ctx context.Context, sets []Set) error {
	seen := map[string]bool{}
	for _, set := range sets {
		if seen[set.Name] {
			return fmt.Errorf("duplicate permission set name %q", set.Name)
		}
		seen[set.Name] = true
	}
	data, err := json.Marshal(sets)
	if err != nil {
		return err
	}
	cms := s.Client.CoreV1().ConfigMaps(s.Namespace)
	cm, err := cms.Get(ctx, ConfigMapName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			_, err = cms.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: ConfigMapName, Namespace: s.Namespace}, Data: map[string]string{dataKey: string(data)}}, metav1.CreateOptions{})
			return err
		}
		return err
	}
	cm.Data = map[string]string{dataKey: string(data)}
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

// Update applies a read-modify-write transaction and retries resourceVersion conflicts.
func (s Store) Update(ctx context.Context, mutate func([]Set) ([]Set, error)) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current, err := s.List(ctx)
		if err != nil {
			return err
		}
		next, err := mutate(current)
		if err != nil {
			return err
		}
		return s.Put(ctx, next)
	})
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// hasNetworkPolicyWrite returns true when a rule grants write verbs on
// network policy resources in Cilium or Calico API groups.
func hasNetworkPolicyWrite(apiGroups, resources, verbs []string) bool {
	writeVerbs := map[string]bool{
		"create": true, "update": true, "patch": true,
		"delete": true, "deletecollection": true,
	}
	for _, v := range verbs {
		if writeVerbs[v] {
			for _, g := range apiGroups {
				if g == "cilium.io" || g == "crd.projectcalico.org" {
					for _, r := range resources {
						if r == "ciliumnetworkpolicies" || r == "networkpolicies" || r == "felixnetworkpolicies" || r == "caliconetoworkapppolicies" || strings.HasSuffix(r, "networkpolicy") {
							return true
						}
					}
				}
			}
		}
	}
	return false
}
