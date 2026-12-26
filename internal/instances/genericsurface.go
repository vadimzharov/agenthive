package instances

import (
	"fmt"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// BuildSurfaceObjects generates the Service + Ingress/HTTPRoute objects
// for each surface declared in an extension's AgentCapability. Returns
// the list of unstructured objects to add to Addition.Objects, and the
// surface name -> sidecar port mapping (for the Service targetPort).
// workloadSelectorLabels are the pod labels of the agent workload (e.g.
// {app: "opencode-01"}); the Service selects the agent pod, not a
// separate workload.
func BuildSurfaceObjects(
	cap *v1alpha1.AgentCapability,
	capID string,
	namespace string,
	settings map[string]interface{},
	routeType RouteType,
	parentRefs []interface{},
	ingressClassName string,
	labels map[string]interface{},
	annotations map[string]interface{},
	workloadSelectorLabels map[string]string,
) ([]*unstructured.Unstructured, error) {
	if cap.Spec.Agent == nil {
		return nil, nil
	}

	var objects []*unstructured.Unstructured

	for _, surface := range cap.Spec.Agent.Surfaces {
		name := surfaceName(capID, surface)
		host, enabled := getSurfaceHost(settings, surface.Key)
		protected := getSurfaceAuth(settings, surface.Key) == "agenthive"

		// When proxy is enabled, the Service is always created so
		// AgentHive can proxy the surface through its own URL, even
		// without an external host. The route (Ingress/HTTPRoute) is
		// still only created when there is an external host.
		if surface.Proxy {
			svc := buildSurfaceService(name, namespace, surface, workloadSelectorLabels)
			objects = append(objects, svc)
			if enabled && host != "" && !protected {
				route := buildSurfaceRoute(name, namespace, routeType, host, parentRefs, ingressClassName, labels, annotations)
				objects = append(objects, route)
			}
			continue
		}

		if !enabled || host == "" {
			continue
		}

		// Build the Service.
		svc := buildSurfaceService(name, namespace, surface, workloadSelectorLabels)
		objects = append(objects, svc)
		if protected {
			continue
		}

		// Build the route (Ingress or HTTPRoute).
		route := buildSurfaceRoute(name, namespace, routeType, host, parentRefs, ingressClassName, labels, annotations)
		objects = append(objects, route)
	}

	return objects, nil
}

func getSurfaceAuth(settings map[string]interface{}, key string) string {
	value, ok := settings[key].(map[string]interface{})
	if !ok {
		return "password"
	}
	auth, _ := value["auth"].(string)
	if auth != "agenthive" {
		return "password"
	}
	return auth
}

// surfaceName returns the surface's object name. Uses the surface's Key
// field; for code-server compatibility, the capability ID is used when
// the key matches the convention (e.g. "ide" → "code-server").
func surfaceName(capID string, surface v1alpha1.SurfaceSpec) string {
	// For code-server compatibility: the surface key "ide" maps to
	// the capability ID "code-server" as the object name.
	// In general, the object name is the capability ID.
	return capID
}

// getSurfaceHost returns the host and enabled status for a surface
// from the instance settings.
func getSurfaceHost(settings map[string]interface{}, key string) (string, bool) {
	if settings == nil {
		return "", false
	}
	sv, ok := settings[key]
	if !ok {
		return "", false
	}
	sm, ok := sv.(map[string]interface{})
	if !ok {
		return "", false
	}
	// An explicit external:false wins over a leftover host: the dialog
	// keeps the typed host in the form when the box is unticked.
	if ext, ok := sm["external"].(bool); ok && !ext {
		return "", false
	}
	// Check explicit host.
	if h, ok := sm["host"]; ok && h != nil {
		if s, ok := h.(string); ok && s != "" {
			return s, true
		}
	}
	// Check external flag.
	if ext, ok := sm["external"]; ok {
		if b, ok := ext.(bool); ok && b {
			// External but no explicit host — caller must resolve
			// the default host. Return empty host with enabled=true.
			return "", true
		}
	}
	return "", false
}

// buildSurfaceService creates a ClusterIP Service for the surface.
func buildSurfaceService(name, namespace string, surface v1alpha1.SurfaceSpec, selector map[string]string) *unstructured.Unstructured {
	serviceSelector := make(map[string]interface{}, len(selector))
	for k, v := range selector {
		serviceSelector[k] = v
	}
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]interface{}{
			"name":      name,
			"namespace": namespace,
		},
		"spec": map[string]interface{}{
			"selector": serviceSelector,
			"ports": []interface{}{
				map[string]interface{}{
					"name":       "http",
					"port":       int64(80),
					"targetPort": surfaceTargetPort(surface),
				},
			},
		},
	}}
}

// buildSurfaceRoute creates an Ingress or HTTPRoute for the surface.
func buildSurfaceRoute(
	name, namespace string,
	routeType RouteType,
	host string,
	parentRefs []interface{},
	ingressClassName string,
	labels map[string]interface{},
	annotations map[string]interface{},
) *unstructured.Unstructured {
	if routeType == RouteTypeHTTPRoute && len(parentRefs) > 0 {
		return buildHTTPRoute(name, namespace, host, parentRefs, labels, annotations)
	}
	return buildIngress(name, namespace, host, ingressClassName, labels, annotations)
}

func buildIngress(name, namespace, host, ingressClassName string, labels, annotations map[string]interface{}) *unstructured.Unstructured {
	meta := map[string]interface{}{
		"name":      name,
		"namespace": namespace,
	}
	if len(labels) > 0 {
		meta["labels"] = labels
	}
	if len(annotations) > 0 {
		meta["annotations"] = annotations
	}

	spec := map[string]interface{}{
		"rules": []interface{}{
			map[string]interface{}{
				"host": host,
				"http": map[string]interface{}{
					"paths": []interface{}{
						map[string]interface{}{
							"path":     "/",
							"pathType": "Prefix",
							"backend": map[string]interface{}{
								"service": map[string]interface{}{
									"name": name,
									"port": map[string]interface{}{
										"name": "http",
									},
								},
							},
						},
					},
				},
			},
		},
	}
	if ingressClassName != "" {
		spec["ingressClassName"] = ingressClassName
	}

	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "Ingress",
		"metadata":   meta,
		"spec":       spec,
	}}
}

func buildHTTPRoute(name, namespace, host string, parentRefs []interface{}, labels, annotations map[string]interface{}) *unstructured.Unstructured {
	meta := map[string]interface{}{
		"name":      name,
		"namespace": namespace,
	}
	if len(labels) > 0 {
		meta["labels"] = labels
	}
	if len(annotations) > 0 {
		meta["annotations"] = annotations
	}

	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata":   meta,
		"spec": map[string]interface{}{
			"parentRefs": parentRefs,
			"hostnames":  []interface{}{host},
			"rules": []interface{}{
				map[string]interface{}{
					"backendRefs": []interface{}{
						map[string]interface{}{
							"name": name,
							"port": int64(80),
						},
					},
				},
			},
		},
	}}
}

// ResolveDefaultHost computes the default host for a surface when no
// explicit host is set. Uses the same convention as core capabilities:
// hive-<id>-<suffix>.<domain>.
func ResolveDefaultHost(instanceID, suffix, domain string) string {
	if domain == "" {
		return ""
	}
	return fmt.Sprintf("hive-%s-%s.%s", instanceID, strings.ToLower(suffix), domain)
}

// surfaceTargetPort is the Service targetPort for a surface: the container's
// named port when the definition gives one (code-server's "code-server", as
// before #325), else the port number.
func surfaceTargetPort(surface v1alpha1.SurfaceSpec) interface{} {
	if surface.PortName != "" {
		return surface.PortName
	}
	return int64(surface.Port)
}
