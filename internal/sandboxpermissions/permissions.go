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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes"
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
		if len(r.NonResourceURLs) > 0 || len(r.ResourceNames) > 0 && len(r.Resources) == 0 {
			return nil, fmt.Errorf("rule %d must contain namespaced resource rules only", i+1)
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
		if strings.Contains(err.Error(), "not found") {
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
	data, err := json.Marshal(sets)
	if err != nil {
		return err
	}
	cms := s.Client.CoreV1().ConfigMaps(s.Namespace)
	cm, err := cms.Get(ctx, ConfigMapName, metav1.GetOptions{})
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			_, err = cms.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: ConfigMapName, Namespace: s.Namespace}, Data: map[string]string{dataKey: string(data)}}, metav1.CreateOptions{})
			return err
		}
		return err
	}
	cm.Data = map[string]string{dataKey: string(data)}
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	return err
}
