package instances

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// hostConflict describes one hostname conflict found on the cluster.
// It is never an error in the Go-sense -- it's a warning that the
// instance still deploys but whose routes may silently collide.
type hostConflict struct {
	// Host is the conflicting hostname (e.g. "browser.example.com").
	Host string `json:"host"`
	// Field is the StoredSpec field that uses this host
	// (e.g. "browserHost", "codeServerHost", "ingressHost", "opencodeTerminalHost").
	Field string `json:"field"`
	// ConflictsWith names the cluster resource that already owns this host.
	ConflictsWith resourceRef `json:"conflictsWith"`
}

// resourceRef identifies a cluster object that claims a hostname.
type resourceRef struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// hostFieldLabel maps a StoredSpec hostname field to its display name
// for error messages.
var hostFieldLabel = map[string]string{
	"ingressHost":          "ingress host",
	"codeServerHost":       "code-server host",
	"browserHost":          "browser host",
	"opencodeTerminalHost": "opencode terminal host",
}

// checkHostConflicts lists Ingresses and HTTPRoutes cluster-wide and
// reports any hostname that spec exposes which is already claimed by
// another resource. It also catches duplicates within the same spec
// (e.g. browserHost == codeServerHost).
//
// The instance's own namespace (spec.Namespace) is excluded from the
// cluster-wide scan, since its own routes are expected to be there.
func (p *Provisioner) checkHostConflicts(ctx context.Context, spec StoredSpec) []hostConflict {
	// Collect all hosts this instance exposes (non-empty only).
	type hostEntry struct {
		host  string
		field string
	}
	var hosts []hostEntry
	if spec.IngressHost != "" {
		hosts = append(hosts, hostEntry{spec.IngressHost, "ingressHost"})
	}
	if spec.CodeServerHost != "" {
		hosts = append(hosts, hostEntry{spec.CodeServerHost, "codeServerHost"})
	}
	if spec.BrowserHost != "" {
		hosts = append(hosts, hostEntry{spec.BrowserHost, "browserHost"})
	}
	if spec.OpencodeTerminalHost != "" {
		hosts = append(hosts, hostEntry{spec.OpencodeTerminalHost, "opencodeTerminalHost"})
	}
	if len(hosts) == 0 {
		return nil
	}

	// Check intra-instance duplicates first.
	var conflicts []hostConflict
	seen := make(map[string]string, len(hosts))
	for _, h := range hosts {
		if prev, dup := seen[h.host]; dup {
			conflicts = append(conflicts, hostConflict{
				Host:  h.host,
				Field: h.field,
				ConflictsWith: resourceRef{
					Kind:      "instance",
					Namespace: spec.Namespace,
					Name:      fmt.Sprintf("%s (%s)", spec.Name, prev),
				},
			})
		} else {
			seen[h.host] = h.field
		}
	}

	// Collect hosts already claimed on the cluster by other Ingresses
	// and HTTPRoutes (excluding this instance's own namespace).
	claimed := p.collectClaimedHosts(ctx, spec.Namespace)

	for _, h := range hosts {
		if ref, ok := claimed[h.host]; ok {
			conflicts = append(conflicts, hostConflict{
				Host:          h.host,
				Field:         h.field,
				ConflictsWith: ref,
			})
		}
	}
	return conflicts
}

// collectClaimedHosts returns a map from hostname to the first
// resourceRef that claims it, scanning Ingresses and HTTPRoutes
// cluster-wide. ownNamespace is excluded.
func (p *Provisioner) collectClaimedHosts(ctx context.Context, ownNamespace string) map[string]resourceRef {
	claimed := make(map[string]resourceRef)

	// Ingresses: list cluster-wide.
	ingresses, err := p.k8s.NetworkingV1().Ingresses(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err == nil {
		for _, ing := range ingresses.Items {
			if ing.Namespace == ownNamespace {
				continue
			}
			for _, rule := range ing.Spec.Rules {
				if rule.Host != "" {
					if _, exists := claimed[rule.Host]; !exists {
						claimed[rule.Host] = resourceRef{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}
					}
				}
			}
			for _, tls := range ing.Spec.TLS {
				for _, h := range tls.Hosts {
					if _, exists := claimed[h]; !exists {
						claimed[h] = resourceRef{Kind: "Ingress", Namespace: ing.Namespace, Name: ing.Name}
					}
				}
			}
		}
	}

	// HTTPRoutes: use dynamic client (Gateway API may not be installed).
	gvr := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	routeList, err := p.store.dyn.Resource(gvr).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err == nil {
		for _, item := range routeList.Items {
			ns := item.GetNamespace()
			if ns == ownNamespace {
				continue
			}
			// Extract hostnames from the unstructured object.
			// spec.hostnames is a top-level array of strings.
			spec, ok := item.Object["spec"].(map[string]any)
			if !ok {
				continue
			}
			hostnames, ok := spec["hostnames"].([]any)
			if !ok {
				continue
			}
			for _, hn := range hostnames {
				if h, ok := hn.(string); ok {
					if _, exists := claimed[h]; !exists {
						claimed[h] = resourceRef{Kind: "HTTPRoute", Namespace: ns, Name: item.GetName()}
					}
				}
			}
		}
	}

	return claimed
}

// formatHostConflicts returns a human-readable warning message for the
// given conflicts, suitable for display in the UI or as a status message.
func formatHostConflicts(conflicts []hostConflict) string {
	if len(conflicts) == 0 {
		return ""
	}
	msg := fmt.Sprintf("%d hostname conflict(s):", len(conflicts))
	for _, c := range conflicts {
		label := hostFieldLabel[c.Field]
		if label == "" {
			label = c.Field
		}
		msg += fmt.Sprintf(" %s (%s) is already used by %s %s/%s;", c.Host, label, c.ConflictsWith.Kind, c.ConflictsWith.Namespace, c.ConflictsWith.Name)
	}
	return msg
}

// checkHostConflictsForUpdate checks hostname conflicts for an update,
// comparing against the existing spec so it only reports new conflicts
// introduced by the change (not ones that already existed).
func (p *Provisioner) checkHostConflictsForUpdate(ctx context.Context, existing, updated StoredSpec) []hostConflict {
	// Collect all new conflicts.
	newConflicts := p.checkHostConflicts(ctx, updated)
	if len(newConflicts) == 0 {
		return nil
	}

	// Filter out conflicts that already existed for the same host+field.
	oldConflicts := p.checkHostConflicts(ctx, existing)
	oldSet := make(map[string]bool, len(oldConflicts))
	for _, c := range oldConflicts {
		oldSet[c.Host+"|"+c.Field] = true
	}

	var newOnly []hostConflict
	for _, c := range newConflicts {
		if !oldSet[c.Host+"|"+c.Field] {
			newOnly = append(newOnly, c)
		}
	}
	return newOnly
}

// checkExplicitHostConflicts checks one user-provided hostname against
// cluster-wide Ingresses and HTTPRoutes. Used by the precheck where the
// instance ID doesn't exist yet so default hosts can't be checked.
func (p *Provisioner) checkExplicitHostConflicts(ctx context.Context, host, field, excludeNamespace string) []hostConflict {
	if host == "" {
		return nil
	}
	claimed := p.collectClaimedHosts(ctx, excludeNamespace)
	if ref, ok := claimed[host]; ok {
		return []hostConflict{{
			Host:          host,
			Field:         field,
			ConflictsWith: ref,
		}}
	}
	return nil
}
