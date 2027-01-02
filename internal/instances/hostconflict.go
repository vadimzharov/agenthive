package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// hostnameMatch checks whether `candidate` matches `pattern`. Both are
// already lower-cased by the caller. Pattern may be a wildcard
// (`*.example.com`) or an exact hostname. Per Gateway API spec, a
// wildcard matches exactly one or more leading labels: `*.example.com`
// matches `a.example.com` but NOT `example.com`.
func hostnameMatch(pattern, candidate string) bool {
	if pattern == candidate {
		return true
	}
	if !strings.HasPrefix(pattern, "*.") {
		return false
	}
	suffix := pattern[1:] // ".example.com"
	// Must have at least one leading label: candidate must start with
	// something before the suffix, and that something must not contain
	// a dot at the boundary (i.e. candidate is X+suffix where X ends
	// with a dot, and X has at least one label).
	if !strings.HasSuffix(candidate, suffix) {
		return false
	}
	prefix := candidate[:len(candidate)-len(suffix)]
	// prefix must be non-empty (at least one label is replaced by *).
	return len(prefix) > 0
}

// claimedHostIndex holds a cached view of all hostnames claimed by
// Ingresses and HTTPRoutes cluster-wide. Entries are keyed by the
// lower-cased hostname.
type claimedHostIndex struct {
	// map from lower-cased hostname -> list of resources that claim it.
	hosts map[string][]resourceRefWithInstance
	// When the index was last refreshed.
	refreshedAt time.Time
	// namespaceToInstance maps namespace -> instance name, built from
	// p.store.List once per refresh (no namespace list RBAC exists).
	namespaceToInstance   map[string]string
	namespaceToInstanceID map[string]string
	ownerNameToInstance   map[string]string
}

// resourceRefWithInstance is a cluster resource that claims a hostname,
// plus the AgentHive instance name if the resource belongs to one.
type resourceRefWithInstance struct {
	Kind       string // "Ingress" or "HTTPRoute"
	Namespace  string
	Name       string
	Instance   string // AgentHive instance name, empty if not managed by AgentHive
	InstanceID string // Stable AgentInstance ID used for ownership comparisons.
}

// hostnameCache is a shared, lazily-refreshed index of all Ingress and
// HTTPRoute hostnames cluster-wide. Used by both the precheck and the
// controller's periodic observe.
type hostnameCache struct {
	mu      sync.Mutex
	index   claimedHostIndex
	refresh func(ctx context.Context) claimedHostIndex
	// previousIndex is kept on error so a transient failure doesn't
	// silently clear all conflicts (item 7).
	previousIndex claimedHostIndex
}

const hostnameCacheTTL = 60 * time.Second

func newHostnameCache(refresh func(ctx context.Context) claimedHostIndex) *hostnameCache {
	return &hostnameCache{refresh: refresh}
}

// Get returns the cached index, refreshing it if it's stale. Precheck
// and post-apply checks can force a fresh list by calling Get with a
// context where the cache is expired.
func (c *hostnameCache) Get(ctx context.Context) claimedHostIndex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.index.refreshedAt) < hostnameCacheTTL {
		return c.index
	}
	newIndex := c.refresh(ctx)
	if newIndex.refreshedAt.IsZero() {
		// Refresh failed (item 7): keep the previous index.
		return c.index
	}
	c.previousIndex = c.index
	c.index = newIndex
	return c.index
}

// Force refreshes the cache immediately and returns the new index.
func (c *hostnameCache) Force(ctx context.Context) claimedHostIndex {
	c.mu.Lock()
	defer c.mu.Unlock()
	newIndex := c.refresh(ctx)
	if newIndex.refreshedAt.IsZero() {
		// Refresh failed: keep previous.
		return c.index
	}
	c.previousIndex = c.index
	c.index = newIndex
	return c.index
}

// buildHostIndex lists all Ingresses and HTTPRoutes cluster-wide and
// returns an index of claimed hostnames. This is the expensive part
// (two cluster-wide list calls) and is cached. On error returns an
// index with zero refreshedAt so the caller knows it failed.
func (p *Provisioner) buildHostIndex(ctx context.Context) claimedHostIndex {
	idx := claimedHostIndex{
		hosts:                 make(map[string][]resourceRefWithInstance),
		namespaceToInstance:   make(map[string]string),
		namespaceToInstanceID: make(map[string]string),
		ownerNameToInstance:   make(map[string]string),
	}

	// Build namespace->instance map from store (item 3: no namespace list RBAC).
	specs, err := p.store.List(ctx)
	if err != nil {
		log.Printf("buildHostIndex: listing instances: %v", err)
		return claimedHostIndex{}
	}
	for _, s := range specs {
		idx.namespaceToInstance[s.Namespace] = s.Name
		idx.namespaceToInstanceID[s.Namespace] = s.ID
		idx.ownerNameToInstance[s.ID] = s.Name
		// Also map sandbox namespace.
		idx.namespaceToInstance[s.sandboxNamespace()] = s.Name
		idx.namespaceToInstanceID[s.sandboxNamespace()] = s.ID
	}

	// Ingresses: list cluster-wide.
	ingErr := p.listIngresses(ctx, &idx)

	// HTTPRoutes: use dynamic client (Gateway API may not be installed).
	routeErr := p.listHTTPRoutes(ctx, &idx)

	// A missing CRD is not a failure: Gateway API may not be installed,
	// in which case HTTPRoutes legitimately have no entries. The dynamic
	// client returns a 404 (IsNotFound), not a NoMatchError (which only
	// comes from RESTMapper lookups).
	if routeErr != nil && (apierrors.IsNotFound(routeErr) || meta.IsNoMatchError(routeErr)) {
		routeErr = nil
	}

	// Any transient error (Ingress always fails, or HTTPRoute non-CRD
	// error) means the whole refresh is unreliable — return zero index
	// so the cache keeps the previous one.
	if ingErr != nil || routeErr != nil {
		log.Printf("buildHostIndex: transient list error: ingresses=%v, httproutes=%v", ingErr, routeErr)
		return claimedHostIndex{}
	}

	idx.refreshedAt = time.Now()
	return idx
}

func (p *Provisioner) listIngresses(ctx context.Context, idx *claimedHostIndex) error {
	ingresses, err := p.k8s.NetworkingV1().Ingresses(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	for _, ing := range ingresses.Items {
		ns := ing.Namespace
		ref := resourceRefWithInstance{
			Kind:       "Ingress",
			Namespace:  ns,
			Name:       ing.Name,
			Instance:   idx.namespaceToInstance[ns],
			InstanceID: idx.namespaceToInstanceID[ns],
		}
		for _, owner := range ing.OwnerReferences {
			if owner.Kind == "AgentInstance" {
				ref.Instance = idx.ownerNameToInstance[owner.Name]
				ref.InstanceID = owner.Name
			}
		}
		for _, rule := range ing.Spec.Rules {
			if rule.Host != "" {
				h := strings.ToLower(rule.Host)
				idx.hosts[h] = append(idx.hosts[h], ref)
			}
		}
		for _, tls := range ing.Spec.TLS {
			for _, h := range tls.Hosts {
				lower := strings.ToLower(h)
				idx.hosts[lower] = append(idx.hosts[lower], ref)
			}
		}
	}
	return nil
}

func (p *Provisioner) listHTTPRoutes(ctx context.Context, idx *claimedHostIndex) error {
	gvr := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	routeList, err := p.store.dyn.Resource(gvr).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	for _, item := range routeList.Items {
		ns := item.GetNamespace()
		spec, ok := item.Object["spec"].(map[string]any)
		if !ok {
			continue
		}
		hostnames, ok := spec["hostnames"].([]any)
		if !ok {
			continue
		}
		ref := resourceRefWithInstance{
			Kind:       "HTTPRoute",
			Namespace:  ns,
			Name:       item.GetName(),
			Instance:   idx.namespaceToInstance[ns],
			InstanceID: idx.namespaceToInstanceID[ns],
		}
		for _, owner := range item.GetOwnerReferences() {
			if owner.Kind == "AgentInstance" {
				ref.Instance = idx.ownerNameToInstance[owner.Name]
				ref.InstanceID = owner.Name
			}
		}
		for _, hn := range hostnames {
			if h, ok := hn.(string); ok {
				lower := strings.ToLower(h)
				idx.hosts[lower] = append(idx.hosts[lower], ref)
			}
		}
	}
	return nil
}

// exposedHosts returns only the hostname fields that are actually
// rendered for this spec, using the same conditions as the chart and
// routeValues (item 1). Only hosts that are non-empty AND enabled are
// returned.
//
// Conditions:
//   - ingressHost: persistent mode (always exposed)
//   - codeServerHost iff CodeServerEnabled
//   - browserHost iff BrowserEnabled AND persistent
//   - opencodeTerminalHost iff agentType == opencode AND OpencodeTerminalEnabled
//   - extension surface hosts from spec.Capabilities
//
// Flat alias fields (codeServerHost, browserHost, opencodeTerminalHost)
// are dual-written from spec.Capabilities. When the same host appears
// as both a flat alias and the corresponding capability surface, only
// one entry is returned (the flat field). A host only conflicts with
// another agent or a different surface of the same agent.
type exposedHostEntry struct {
	host  string
	field string
}

// ExposedHostNames returns the hostnames currently rendered for this agent.
// Flat aliases and their matching capability surfaces appear once.
func ExposedHostNames(spec StoredSpec) []string {
	entries := exposedHosts(spec)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.host)
	}
	return names
}

// flatToCapability maps a flat hostname field to the (capability, surface)
// that it mirrors when written from spec.Capabilities. These entries are
// the same surface, not a second claim.
var flatToCapability = map[string]struct {
	capability string
	surface    string
}{
	"codeServerHost":       {"code-server", "ide"},
	"browserHost":          {"browser", "web"},
	"opencodeTerminalHost": {"terminal", "tty"},
}

func exposedHosts(spec StoredSpec) []exposedHostEntry {
	var hosts []exposedHostEntry
	// ingressHost: persistent mode
	if spec.Mode != "task" && spec.IngressHost != "" {
		hosts = append(hosts, exposedHostEntry{spec.IngressHost, "ingressHost"})
	}
	// codeServerHost iff CodeServerEnabled
	if spec.CodeServerEnabled && spec.CodeServerHost != "" {
		hosts = append(hosts, exposedHostEntry{spec.CodeServerHost, "codeServerHost"})
	}
	// browserHost iff BrowserEnabled AND persistent
	if spec.BrowserEnabled && spec.Mode != "task" && spec.BrowserHost != "" {
		hosts = append(hosts, exposedHostEntry{spec.BrowserHost, "browserHost"})
	}
	// opencodeTerminalHost iff agentType == opencode AND OpencodeTerminalEnabled AND persistent
	if agentHasOptionalTerminal(spec.AgentType) && spec.OpencodeTerminalEnabled && spec.Mode != "task" && spec.OpencodeTerminalHost != "" {
		hosts = append(hosts, exposedHostEntry{spec.OpencodeTerminalHost, "opencodeTerminalHost"})
	}
	// Extension surface hosts from spec.Capabilities.
	for id, capRaw := range spec.Capabilities {
		if capRaw == nil || string(capRaw) == "null" {
			continue
		}
		if isHardcodedCatalogID(id) {
			continue
		}
		var settings map[string]interface{}
		_ = json.Unmarshal(capRaw, &settings)
		if err := extractSurfaceHostsFromSettings(id, settings, &hosts); err != nil {
			log.Printf("exposedHosts: capability %s: %v", id, err)
		}
	}
	// Deduplicate: a flat alias that mirrors a capability surface is the
	// same surface, not a second claim. When both the flat field and the
	// corresponding capability surface carry the same host, keep only the
	// flat field entry.
	return dedupeFlatAliases(hosts)
}

// dedupeFlatAliases removes capability surface entries that duplicate a
// flat alias with the same host. Returns a new slice.
func dedupeFlatAliases(hosts []exposedHostEntry) []exposedHostEntry {
	// Build set of (lowered host, capability, surface) from flat fields.
	type capSurface struct {
		capability, surface string
	}
	flatSet := make(map[string]capSurface, len(hosts))
	for _, h := range hosts {
		if cs, ok := flatToCapability[h.field]; ok {
			flatSet[strings.ToLower(h.host)] = cs
		}
	}
	// Filter out capability entries that match a flat alias.
	result := make([]exposedHostEntry, 0, len(hosts))
	for _, h := range hosts {
		if !strings.HasPrefix(h.field, "capability.") {
			result = append(result, h)
			continue
		}
		// Parse "capability.<id>.<surface>".
		parts := strings.Split(strings.TrimPrefix(h.field, "capability."), ".")
		if len(parts) != 2 {
			result = append(result, h)
			continue
		}
		lowerHost := strings.ToLower(h.host)
		if cs, dup := flatSet[lowerHost]; dup && cs.capability == parts[0] && cs.surface == parts[1] {
			// This capability surface duplicates a flat alias — skip.
			continue
		}
		result = append(result, h)
	}
	return result
}

// extractSurfaceHostsFromSettings extracts surface hosts from the
// capability settings map. Reads all top-level keys that have a
// "host" or "url" field (indicating a surface), and adds the host
// to the exposed list.
func extractSurfaceHostsFromSettings(capID string, settings map[string]interface{}, hosts *[]exposedHostEntry) error {
	if settings == nil {
		return nil
	}
	for key, val := range settings {
		sm, ok := val.(map[string]interface{})
		if !ok {
			continue
		}
		host, _ := sm["host"].(string)
		if host == "" {
			continue
		}
		// An explicit external:false means no route, even with a
		// leftover host (same rule as getSurfaceHost).
		if external, ok := sm["external"].(bool); ok && !external {
			continue
		}
		*hosts = append(*hosts, exposedHostEntry{
			host:  host,
			field: fmt.Sprintf("capability.%s.%s", capID, key),
		})
	}
	return nil
}

// checkHostConflicts checks only the exposed hostname fields on spec
// against the cluster-wide index of Ingress/HTTPRoute hosts. Returns
// conflicts sorted and de-duplicated (item 4). The instance's own
// namespace is excluded from the scan, but its -sandbox namespace is
// NOT excluded (an agent hijacking its own host is worth seeing).
func (p *Provisioner) checkHostConflicts(ctx context.Context, spec StoredSpec) []v1alpha1.HostConflictEntry {
	hosts := exposedHosts(spec)
	if len(hosts) == 0 {
		return nil
	}

	idx := p.hostCache.Get(ctx)
	var conflicts []v1alpha1.HostConflictEntry
	// AgentInstance specs claim hosts before their rendered routes exist. This
	// also catches ambiguous surface hosts, for which the route reconciler
	// intentionally creates no route at all.
	if peers, err := p.store.List(ctx); err == nil {
		for _, peer := range peers {
			if (spec.ID != "" && peer.ID == spec.ID) || (spec.ID == "" && peer.Namespace == spec.Namespace) {
				continue
			}
			for _, ownHost := range hosts {
				for _, peerHost := range exposedHosts(peer) {
					if !strings.EqualFold(ownHost.host, peerHost.host) {
						continue
					}
					conflicts = append(conflicts, v1alpha1.HostConflictEntry{
						Field: ownHost.field,
						Host:  ownHost.host,
						ConflictsWith: v1alpha1.HostConflictResourceRef{
							Kind: "AgentInstance", Namespace: peer.Namespace, Name: peer.Name, Instance: peer.Name,
						},
					})
				}
			}
		}
	}

	// Check intra-instance duplicates first.
	seen := make(map[string]string, len(hosts))
	for _, h := range hosts {
		lower := strings.ToLower(h.host)
		if prev, dup := seen[lower]; dup {
			conflicts = append(conflicts, v1alpha1.HostConflictEntry{
				Field: h.field,
				Host:  h.host,
				ConflictsWith: v1alpha1.HostConflictResourceRef{
					Kind: "SameInstance",
					Name: prev,
				},
			})
		} else {
			seen[lower] = h.field
		}
	}

	// Check against cluster-wide index.
	excludeNS := spec.Namespace
	type conflictKey struct {
		field, host, kind, ns, name string
	}
	seenConflicts := make(map[conflictKey]bool)

	for _, h := range hosts {
		lower := strings.ToLower(h.host)
		for _, ref := range idx.hosts[lower] {
			if ref.Namespace == excludeNS || (spec.ID != "" && ref.InstanceID == spec.ID) {
				continue
			}
			k := conflictKey{h.field, h.host, ref.Kind, ref.Namespace, ref.Name}
			if seenConflicts[k] {
				continue
			}
			seenConflicts[k] = true
			conflicts = append(conflicts, v1alpha1.HostConflictEntry{
				Field: h.field,
				Host:  h.host,
				ConflictsWith: v1alpha1.HostConflictResourceRef{
					Kind:      ref.Kind,
					Namespace: ref.Namespace,
					Name:      ref.Name,
					Instance:  ref.Instance,
				},
			})
		}
		// Check wildcards: does any claimed host pattern match this host?
		for pattern, refs := range idx.hosts {
			if pattern == lower {
				continue // already checked exact match above
			}
			if !strings.HasPrefix(pattern, "*.") {
				continue
			}
			if !hostnameMatch(pattern, lower) {
				continue
			}
			for _, ref := range refs {
				if ref.Namespace == excludeNS || (spec.ID != "" && ref.InstanceID == spec.ID) {
					continue
				}
				k := conflictKey{h.field, h.host, ref.Kind, ref.Namespace, ref.Name}
				if seenConflicts[k] {
					continue
				}
				seenConflicts[k] = true
				conflicts = append(conflicts, v1alpha1.HostConflictEntry{
					Field: h.field,
					Host:  h.host,
					ConflictsWith: v1alpha1.HostConflictResourceRef{
						Kind:      ref.Kind,
						Namespace: ref.Namespace,
						Name:      ref.Name,
						Instance:  ref.Instance,
					},
				})
			}
		}
	}

	// Sort by (field, host, kind, namespace, name) for deterministic output (item 4).
	sort.Slice(conflicts, func(i, j int) bool {
		a, b := conflicts[i], conflicts[j]
		if a.Field != b.Field {
			return a.Field < b.Field
		}
		if a.Host != b.Host {
			return a.Host < b.Host
		}
		if a.ConflictsWith.Kind != b.ConflictsWith.Kind {
			return a.ConflictsWith.Kind < b.ConflictsWith.Kind
		}
		if a.ConflictsWith.Namespace != b.ConflictsWith.Namespace {
			return a.ConflictsWith.Namespace < b.ConflictsWith.Namespace
		}
		return a.ConflictsWith.Name < b.ConflictsWith.Name
	})

	return conflicts
}

// checkExplicitHostConflicts checks one user-provided hostname against
// the cluster-wide index. Used by the precheck where the instance ID
// doesn't exist yet so default hosts can't be checked. Returns only
// conflicts (empty slice if none).
func (p *Provisioner) checkExplicitHostConflicts(ctx context.Context, host, field, excludeNamespace string) []hostConflict {
	if host == "" {
		return nil
	}
	lower := strings.ToLower(host)
	idx := p.hostCache.Get(ctx)
	var conflicts []hostConflict

	type conflictKey struct {
		kind, ns, name string
	}
	seen := make(map[conflictKey]bool)

	for _, ref := range idx.hosts[lower] {
		if ref.Namespace == excludeNamespace {
			continue
		}
		k := conflictKey{ref.Kind, ref.Namespace, ref.Name}
		if seen[k] {
			continue
		}
		seen[k] = true
		conflicts = append(conflicts, hostConflict{
			Host:  host,
			Field: field,
			ConflictsWith: resourceRef{
				Kind:      ref.Kind,
				Namespace: ref.Namespace,
				Name:      ref.Name,
				Instance:  ref.Instance,
			},
		})
	}

	// Wildcard match: does any pattern match this host?
	for pattern, refs := range idx.hosts {
		if pattern == lower || !strings.HasPrefix(pattern, "*.") {
			continue
		}
		if !hostnameMatch(pattern, lower) {
			continue
		}
		for _, ref := range refs {
			if ref.Namespace == excludeNamespace {
				continue
			}
			k := conflictKey{ref.Kind, ref.Namespace, ref.Name}
			if seen[k] {
				continue
			}
			seen[k] = true
			conflicts = append(conflicts, hostConflict{
				Host:  host,
				Field: field,
				ConflictsWith: resourceRef{
					Kind:      ref.Kind,
					Namespace: ref.Namespace,
					Name:      ref.Name,
					Instance:  ref.Instance,
				},
			})
		}
	}

	return conflicts
}

// checkIntraInstanceDuplicates checks whether any two of the four
// hostname fields are equal (case-insensitive). Returns conflicts for
// duplicates found. Only checks explicitly non-empty hosts.
func checkIntraInstanceDuplicates(hosts map[string]string) []hostConflict {
	// hosts: map from field name -> host value
	seen := make(map[string]string)
	var conflicts []hostConflict
	for field, host := range hosts {
		lower := strings.ToLower(host)
		if prev, dup := seen[lower]; dup {
			conflicts = append(conflicts, hostConflict{
				Host:  host,
				Field: field,
				ConflictsWith: resourceRef{
					Kind: "SameInstance",
					Name: prev,
				},
			})
		} else {
			seen[lower] = field
		}
	}
	return conflicts
}

// formatHostConflicts returns a human-readable warning message for the
// given conflicts, suitable for display in the UI or as a status message.
func formatHostConflicts(conflicts []v1alpha1.HostConflictEntry) string {
	if len(conflicts) == 0 {
		return ""
	}
	var parts []string
	for _, c := range conflicts {
		label := hostFieldLabel[c.Field]
		if label == "" {
			label = c.Field
		}
		if c.ConflictsWith.Kind == "SameInstance" {
			parts = append(parts, fmt.Sprintf("%s (%s) is duplicated (also %s)", c.Host, label, c.ConflictsWith.Name))
			continue
		}
		msg := fmt.Sprintf("%s (%s) conflicts with %s %s/%s", c.Host, label, c.ConflictsWith.Kind, c.ConflictsWith.Namespace, c.ConflictsWith.Name)
		if c.ConflictsWith.Instance != "" {
			msg += fmt.Sprintf(" (agent %q)", c.ConflictsWith.Instance)
		}
		parts = append(parts, msg)
	}
	return strings.Join(parts, "; ")
}

// hostFieldLabel maps a StoredSpec hostname field to its display name
// for error messages.
var hostFieldLabel = map[string]string{
	"ingressHost":          "ingress host",
	"codeServerHost":       "code-server host",
	"browserHost":          "browser host",
	"opencodeTerminalHost": "opencode terminal host",
}

// checkCreateWarnings is the flat warnings array returned by the
// precheck endpoints (item 5).
type checkCreateWarnings struct {
	Warnings            []hostConflictWarning `json:"warnings"`
	ProxyVariables      []string              `json:"proxyVariables,omitempty"`
	ProxyPresetWarnings []string              `json:"proxyPresetWarnings,omitempty"`
}

// newCheckCreateWarnings returns a clean result whose Warnings is an
// empty, non-nil slice, so it encodes as `"warnings": []` (the documented
// shape) rather than `null`.
func newCheckCreateWarnings() checkCreateWarnings {
	return checkCreateWarnings{Warnings: []hostConflictWarning{}}
}

// hostConflictWarning is the API-level warning shape for hostname
// conflicts returned by the precheck endpoint.
type hostConflictWarning struct {
	Type          string         `json:"type"`
	Host          string         `json:"host"`
	Field         string         `json:"field,omitempty"`
	Fields        []string       `json:"fields,omitempty"`
	ConflictsWith resourceRefAPI `json:"conflictsWith,omitempty"`
}

// resourceRefAPI is the API-level resource reference for precheck warnings.
type resourceRefAPI struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Instance  string `json:"instance,omitempty"`
}

// resourceRef is the internal representation of a cluster resource that
// claims a hostname.
type resourceRef struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Instance  string `json:"instance,omitempty"`
}

// hostConflict is the internal representation of a hostname conflict
// used by the precheck (before the CRD types are involved).
type hostConflict struct {
	Host          string
	Field         string
	ConflictsWith resourceRef
}

// validateHostname validates a hostname value for use in a host field.
// Returns nil if valid, or a validation error.
func validateHostname(host string) error {
	if host == "" {
		return nil
	}
	if strings.HasPrefix(host, "*.") {
		return fmt.Errorf("hostname %q must not be a wildcard", host)
	}
	if errs := validation.IsDNS1123Subdomain(host); len(errs) > 0 {
		return fmt.Errorf("hostname %q: %s", host, strings.Join(errs, "; "))
	}
	return nil
}

// runningRecheck is how often the controller requeues a Running instance
// to re-evaluate host conflicts. 2 minutes means new conflicts appear
// within ~2-3 minutes (cache TTL is 60s, requeue is 2m).
const runningRecheck = 2 * time.Minute

// hostConflictConditionType is the metav1.Condition type for host conflicts.
const hostConflictConditionType = "HostConflict"

// hostConflictReasonInUse is the reason when a conflict exists.
const hostConflictReasonInUse = "HostnameInUse"

// hostConflictReasonNone is the reason when no conflict exists.
const hostConflictReasonNone = "NoConflict"

// updateHostConflictCondition evaluates host conflicts for the given
// spec and updates the CR status with the HostConflict condition and
// hostConflicts list. Also updates spec.Conditions in-place so the
// caller can use phaseFor immediately. Returns the conflicts (may be empty).
func (p *Provisioner) updateHostConflictCondition(ctx context.Context, id string, spec *StoredSpec) []v1alpha1.HostConflictEntry {
	conflicts := p.checkHostConflicts(ctx, *spec)

	cond := metav1.Condition{
		Type: hostConflictConditionType,
	}
	if len(conflicts) == 0 {
		cond.Status, cond.Reason, cond.Message = metav1.ConditionFalse, hostConflictReasonNone, "no hostname conflicts"
	} else {
		cond.Status, cond.Reason, cond.Message = metav1.ConditionTrue, hostConflictReasonInUse, formatHostConflicts(conflicts)
	}

	// Update in-memory conditions so phaseFor sees them.
	for i, c := range spec.Conditions {
		if c.Type == hostConflictConditionType {
			spec.Conditions[i] = cond
			goto found
		}
	}
	spec.Conditions = append(spec.Conditions, cond)
found:

	_ = p.store.UpdateStatus(ctx, id, func(s *v1alpha1.AgentInstanceStatus) {
		s.HostConflicts = conflicts
		meta.SetStatusCondition(&s.Conditions, cond)
	})

	return conflicts
}

// hasHostConflict returns whether the HostConflict condition is True.
func hasHostConflict(conditions []metav1.Condition) bool {
	for _, c := range conditions {
		if c.Type == hostConflictConditionType && c.Status == metav1.ConditionTrue {
			return true
		}
	}
	return false
}

// hostConflictRequeueAfter returns the requeue delay for an instance
// based on its phase and host conflict state. Running instances with
// a conflict recheck faster (30s) so they clear promptly. Running
// instances without a conflict get a slow recheck (2m) to detect new ones.
func hostConflictRequeueAfter(phase Phase, hasConflict bool) time.Duration {
	if phase != PhaseRunning {
		return 0
	}
	if hasConflict {
		return 30 * time.Second
	}
	return runningRecheck
}
