package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

// RouteType picks which Kubernetes object fronts every agent-related
// external URL (the main UI's ingressHost plus every capability host:
// code-server, browser, opencode terminal) -- fleet-wide, see issue #19.
type RouteType string

const (
	RouteTypeHTTPRoute RouteType = "httpRoute"
	RouteTypeIngress   RouteType = "ingress"
)

// RouteMetadataEntry is one key/value pair of RoutingSettings.Labels/
// Annotations. A list rather than a map so the Settings UI round-trips the
// order the admin typed them in.
type RouteMetadataEntry struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// RoutingSettings is the Settings panel's fleet-wide "Routing" tile.
//
// Read by Provisioner.buildValues on every Create AND Update, so a saved
// change reaches an existing instance the next time it's edited/redeployed
// (not immediately) -- switching Type on an existing instance swaps its
// HTTPRoutes for Ingresses (or back) on that next Update, since every
// route key is set explicitly in both directions (see routeValues.apply).
//
// Labels/Annotations are added to every HTTPRoute/Ingress AgentHive
// renders. For Ingress they MERGE with the chart's own per-route default
// annotations (cert-manager issuer, the main UI's nginx timeout/buffering
// annotations opencode's long-lived connections need) -- Helm coalesces a
// values map over the chart's default map key by key -- so an entry here
// with the same key overrides that one default, and every other default
// stays.
type RoutingSettings struct {
	Type RouteType `json:"type"`
	// ParentRefs: HTTPRoute mode only, at least one required.
	ParentRefs []GatewayParentRef `json:"parentRefs"`
	// IngressClassName: Ingress mode only. Empty keeps the chart's own
	// default ("nginx").
	IngressClassName string               `json:"ingressClassName"`
	Labels           []RouteMetadataEntry `json:"labels"`
	Annotations      []RouteMetadataEntry `json:"annotations"`
	// IsDefault is response-only: true when nothing has been saved yet and
	// these are ProvisionerConfig's built-in defaults.
	IsDefault bool `json:"isDefault,omitempty"`
}

// routingSettingsKey stores RoutingSettings as one JSON blob in the
// agent-settings ConfigMap -- same convention as litellmEndpointsKey.
const routingSettingsKey = "global.routing"

// defaultRoutingSettings is what applies until an admin saves anything --
// exactly today's pre-#19 behavior: HTTPRoute to cfg.GatewayParentRefs, or
// Ingress if that's empty. Upgrading AgentHive therefore changes nothing
// about existing deployments.
func defaultRoutingSettings(cfg ProvisionerConfig) RoutingSettings {
	if len(cfg.GatewayParentRefs) == 0 {
		return RoutingSettings{Type: RouteTypeIngress, IsDefault: true}
	}
	refs := append([]GatewayParentRef(nil), cfg.GatewayParentRefs...)
	return RoutingSettings{Type: RouteTypeHTTPRoute, ParentRefs: refs, IsDefault: true}
}

// GetRoutingSettings returns the saved routing settings, or fallback if
// none are saved.
func (s *AgentSettingsStore) GetRoutingSettings(ctx context.Context, fallback RoutingSettings) (RoutingSettings, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return RoutingSettings{}, err
	}
	raw, ok := data[routingSettingsKey]
	if !ok || raw == "" {
		return fallback, nil
	}
	var rs RoutingSettings
	if err := json.Unmarshal([]byte(raw), &rs); err != nil {
		return RoutingSettings{}, fmt.Errorf("decoding saved routing settings: %w", err)
	}
	rs.IsDefault = false
	return rs, nil
}

// SetRoutingSettings validates and saves rs. Validation happens here, at
// save time, so e.g. HTTPRoute mode with no parentRefs is rejected in the
// Settings tile instead of surfacing later as a Helm render/apply failure
// on some unrelated instance's Create.
func (s *AgentSettingsStore) SetRoutingSettings(ctx context.Context, rs RoutingSettings) error {
	normalized, err := normalizeRoutingSettings(rs)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return fmt.Errorf("encoding routing settings: %w", err)
	}
	return s.setJSONKey(ctx, routingSettingsKey, string(raw))
}

// ValidationError marks an error caused by bad user input (-> HTTP 400)
// rather than a cluster-side failure.
type ValidationError struct{ msg string }

func (e *ValidationError) Error() string { return e.msg }

func validationErrorf(format string, args ...interface{}) error {
	return &ValidationError{msg: fmt.Sprintf(format, args...)}
}

// normalizeRoutingSettings trims whitespace, drops the options that don't
// apply to the chosen Type (parentRefs in Ingress mode, ingressClassName
// in HTTPRoute mode), and validates everything.
func normalizeRoutingSettings(rs RoutingSettings) (RoutingSettings, error) {
	out := RoutingSettings{Type: rs.Type}
	switch rs.Type {
	case RouteTypeHTTPRoute:
		if len(rs.ParentRefs) == 0 {
			return RoutingSettings{}, validationErrorf("HTTPRoute mode needs at least one Gateway parentRef")
		}
		for i, ref := range rs.ParentRefs {
			ref = GatewayParentRef{
				Name:        strings.TrimSpace(ref.Name),
				Namespace:   strings.TrimSpace(ref.Namespace),
				SectionName: strings.TrimSpace(ref.SectionName),
			}
			if ref.Name == "" {
				return RoutingSettings{}, validationErrorf("parentRef %d: Gateway name is required", i+1)
			}
			if errs := validation.IsDNS1123Subdomain(ref.Name); len(errs) > 0 {
				return RoutingSettings{}, validationErrorf("parentRef %d: invalid Gateway name %q: %s", i+1, ref.Name, strings.Join(errs, "; "))
			}
			if ref.Namespace != "" {
				if errs := validation.IsDNS1123Label(ref.Namespace); len(errs) > 0 {
					return RoutingSettings{}, validationErrorf("parentRef %d: invalid namespace %q: %s", i+1, ref.Namespace, strings.Join(errs, "; "))
				}
			}
			if ref.SectionName != "" {
				if errs := validation.IsDNS1123Subdomain(ref.SectionName); len(errs) > 0 {
					return RoutingSettings{}, validationErrorf("parentRef %d: invalid sectionName %q: %s", i+1, ref.SectionName, strings.Join(errs, "; "))
				}
			}
			out.ParentRefs = append(out.ParentRefs, ref)
		}
	case RouteTypeIngress:
		out.IngressClassName = strings.TrimSpace(rs.IngressClassName)
		if out.IngressClassName != "" {
			if errs := validation.IsDNS1123Subdomain(out.IngressClassName); len(errs) > 0 {
				return RoutingSettings{}, validationErrorf("invalid ingressClassName %q: %s", out.IngressClassName, strings.Join(errs, "; "))
			}
		}
	default:
		return RoutingSettings{}, validationErrorf("route type must be %q or %q, got %q", RouteTypeHTTPRoute, RouteTypeIngress, rs.Type)
	}

	var err error
	if out.Labels, err = normalizeMetadata("label", rs.Labels, true); err != nil {
		return RoutingSettings{}, err
	}
	if out.Annotations, err = normalizeMetadata("annotation", rs.Annotations, false); err != nil {
		return RoutingSettings{}, err
	}
	return out, nil
}

// normalizeMetadata trims, skips fully-blank rows (an "Add" click never
// filled in), rejects duplicate keys, and checks keys (and, for labels,
// values) against Kubernetes' own syntax rules.
func normalizeMetadata(kind string, entries []RouteMetadataEntry, isLabel bool) ([]RouteMetadataEntry, error) {
	var out []RouteMetadataEntry
	seen := map[string]bool{}
	for _, e := range entries {
		key := strings.TrimSpace(e.Key)
		value := e.Value
		if isLabel {
			value = strings.TrimSpace(value)
		}
		if key == "" && strings.TrimSpace(value) == "" {
			continue
		}
		if key == "" {
			return nil, validationErrorf("%s with value %q has no key", kind, value)
		}
		if errs := validation.IsQualifiedName(key); len(errs) > 0 {
			return nil, validationErrorf("invalid %s key %q: %s", kind, key, strings.Join(errs, "; "))
		}
		if isLabel {
			if errs := validation.IsValidLabelValue(value); len(errs) > 0 {
				return nil, validationErrorf("invalid value for label %q: %s", key, strings.Join(errs, "; "))
			}
		}
		if seen[key] {
			return nil, validationErrorf("duplicate %s key %q", kind, key)
		}
		seen[key] = true
		out = append(out, RouteMetadataEntry{Key: key, Value: value})
	}
	return out, nil
}

// RoutingSettings returns the effective fleet-wide routing settings
// (saved, or ProvisionerConfig's defaults).
func (p *Provisioner) RoutingSettings(ctx context.Context) (RoutingSettings, error) {
	return p.agentSettings.GetRoutingSettings(ctx, defaultRoutingSettings(p.cfg))
}

// SetRoutingSettings validates and saves rs. Only takes effect on each
// instance's next Create/Update -- see RoutingSettings' doc comment.
func (p *Provisioner) SetRoutingSettings(ctx context.Context, rs RoutingSettings) error {
	return p.agentSettings.SetRoutingSettings(ctx, rs)
}

// routeValues is RoutingSettings pre-converted into chart-values shape,
// built once per buildValues call. Every host-exposing piece (the main UI
// and each capability) goes through apply, so the type/labels/annotations
// choice can't be applied inconsistently -- and a new capability that
// exposes a host gets all of it by calling one method.
type routeValues struct {
	routeType        RouteType
	parentRefs       []map[string]interface{}
	ingressClassName string
	labels           map[string]interface{}
	annotations      map[string]interface{}
}

func newRouteValues(rs RoutingSettings) routeValues {
	rv := routeValues{routeType: rs.Type, ingressClassName: rs.IngressClassName}
	for _, ref := range rs.ParentRefs {
		m := map[string]interface{}{"name": ref.Name}
		if ref.Namespace != "" {
			m["namespace"] = ref.Namespace
		}
		if ref.SectionName != "" {
			m["sectionName"] = ref.SectionName
		}
		rv.parentRefs = append(rv.parentRefs, m)
	}
	if len(rs.Labels) > 0 {
		rv.labels = map[string]interface{}{}
		for _, e := range rs.Labels {
			rv.labels[e.Key] = e.Value
		}
	}
	if len(rs.Annotations) > 0 {
		rv.annotations = map[string]interface{}{}
		for _, e := range rs.Annotations {
			rv.annotations[e.Key] = e.Value
		}
	}
	return rv
}

// apply sets values[ingressKey] and values[httpRouteKey] (e.g.
// "codeServerIngress"/"codeServerHttpRoute") for one exposed host. Both
// keys are always set explicitly -- exactly one enabled when enabled &&
// host != "", neither otherwise -- so the chart's own defaults (the main
// `ingress.enabled: true` especially) never leak through, and switching
// route type on an existing instance's Update cleanly swaps one kind for
// the other instead of tripping the chart's "at most one" guard.
//
// HTTPRoute mode with no parentRefs (only reachable if a saved setting
// predates validation, or ProvisionerConfig has none) falls back to
// Ingress rather than rendering an HTTPRoute the Gateway API rejects.
func (rv routeValues) apply(values map[string]interface{}, ingressKey, httpRouteKey, host string, enabled bool) {
	off := func() map[string]interface{} { return map[string]interface{}{"enabled": false} }
	values[ingressKey] = off()
	values[httpRouteKey] = off()
	if !enabled || host == "" {
		return
	}
	route := map[string]interface{}{"enabled": true, "host": host}
	// Fresh copies per route, never the shared maps: Helm's value
	// coalescing merges each route's chart-default annotations INTO the
	// map it's given, so one shared map would carry e.g. the main
	// Ingress's nginx defaults onto every other route too.
	if rv.labels != nil {
		route["labels"] = copyValuesMap(rv.labels)
	}
	if rv.annotations != nil {
		route["annotations"] = copyValuesMap(rv.annotations)
	}
	if rv.routeType == RouteTypeHTTPRoute && len(rv.parentRefs) > 0 {
		route["parentRefs"] = rv.parentRefs
		values[httpRouteKey] = route
		return
	}
	if rv.ingressClassName != "" {
		route["className"] = rv.ingressClassName
	}
	values[ingressKey] = route
}

func copyValuesMap(m map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
