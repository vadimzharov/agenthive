package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"reflect"
	"regexp"
	"strings"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/surfaceproxy"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

const surfaceRouteLabel = "agenthive.io/surface-auth-route"

type desiredSurfaceRoute struct {
	spec instances.StoredSpec
	part surfaceHostTarget
}

// RunSurfaceRouteReconciler keeps AgentHive-owned routes aligned with the
// protected terminal and browser hosts. It creates desired routes before
// removing obsolete ones so a mode switch does not create an avoidable gap.
func (s *Server) RunSurfaceRouteReconciler(ctx context.Context) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.reconcileSurfaceRoutes(ctx); err != nil && ctx.Err() == nil {
			log.Printf("surface route reconciliation failed: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) reconcileSurfaceRoutes(ctx context.Context) error {
	s.surfaceRouteReconcileMu.Lock()
	defer s.surfaceRouteReconcileMu.Unlock()
	return s.reconcileSurfaceRoutesLocked(ctx)
}

func (s *Server) reconcileSurfaceRoutesLocked(ctx context.Context) error {
	desired := map[string]desiredSurfaceRoute{}
	ready := map[string]bool{}
	var reconcileErrors []error
	if s.authMode != AuthModeNone && s.publicURL != "" {
		specs, err := s.provisioner.ListStoredSpecs(ctx)
		if err != nil {
			return err
		}
		for _, spec := range specs {
			for _, part := range instances.AgentHiveProtectedSurfaces(spec) {
				if !part.External || part.Host == "" {
					continue
				}
				partName := surfacePartName(part)
				target, ok, err := s.surfaceTargetForHost(ctx, part.Host)
				if err != nil {
					desired[surfaceRouteName(spec.ID, partName)] = desiredSurfaceRoute{}
					reconcileErrors = append(reconcileErrors, fmt.Errorf("resolving protected host %q: %w", part.Host, err))
					continue
				}
				if ok && target.Spec.ID == spec.ID && string(target.Part) == partName {
					desired[surfaceRouteName(spec.ID, partName)] = desiredSurfaceRoute{spec: spec, part: target}
				}
			}
		}
	}
	settings, err := s.provisioner.RoutingSettings(ctx)
	if err != nil {
		return err
	}
	for name, route := range desired {
		if route.spec.ID == "" {
			continue // the lookup failed: keep the existing route as it is
		}
		if err := s.ensureSurfaceRoute(ctx, name, route, settings); err != nil {
			reconcileErrors = append(reconcileErrors, fmt.Errorf("ensuring protected route %q: %w", name, err))
		} else {
			ready[name] = true
		}
	}
	if err := s.pruneSurfaceRoutes(ctx, desired, ready, settings.Type); err != nil {
		reconcileErrors = append(reconcileErrors, err)
	}
	return errors.Join(reconcileErrors...)
}

type surfaceRouteCreateError struct{ err error }

func (e *surfaceRouteCreateError) Error() string { return e.err.Error() }
func (e *surfaceRouteCreateError) Unwrap() error { return e.err }

func isSurfaceRouteCreateError(err error) bool {
	var createErr *surfaceRouteCreateError
	return errors.As(err, &createErr)
}

func (s *Server) invalidateSurfaceHostCache() {
	s.surfaceHostCacheMu.Lock()
	s.surfaceHostCache = nil
	s.surfaceHostCacheAt = time.Time{}
	s.surfaceHostCacheMu.Unlock()
}

func (s *Server) freshSurfaceTargetForHost(ctx context.Context, host string) (surfaceHostTarget, bool, error) {
	normalized := normalizeSurfaceHost(host)
	if normalized == "" || s.authMode == AuthModeNone || s.publicURLHost == "" || normalized == normalizeSurfaceHost(s.webhookPublicHost) || normalized == normalizeSurfaceHost(s.publicURLHost) {
		return surfaceHostTarget{}, false, nil
	}
	specs, err := s.provisioner.ListStoredSpecs(ctx)
	if err != nil {
		return surfaceHostTarget{}, false, err
	}
	entry := buildSurfaceHostCache(specs)[normalized]
	if entry.Claims != 1 {
		return surfaceHostTarget{}, false, nil
	}
	if strings.HasPrefix(string(entry.Target.Part), "surfaces:") {
		parts := strings.SplitN(strings.TrimPrefix(string(entry.Target.Part), "surfaces:"), ":", 2)
		if len(parts) != 2 {
			return surfaceHostTarget{}, false, nil
		}
		supported, err := s.surfaceSignInSupported(ctx, instances.SurfaceAuthPart{Capability: parts[0], Key: parts[1]})
		if err != nil {
			return surfaceHostTarget{}, false, err
		}
		if !supported {
			return surfaceHostTarget{}, false, nil
		}
	} else if entry.Target.Part == surfaceproxy.WebUI {
		supported, err := s.surfaceSignInSupported(ctx, instances.SurfaceAuthPart{Capability: "agent", Key: "web-ui", AgentType: string(entry.Target.Spec.AgentType)})
		if err != nil {
			return surfaceHostTarget{}, false, err
		}
		if !supported {
			return surfaceHostTarget{}, false, nil
		}
	}
	return entry.Target, true, nil
}

func (s *Server) reconcileSurfaceRoutesForApply(ctx context.Context, spec instances.StoredSpec) error {
	s.surfaceRouteReconcileMu.Lock()
	defer s.surfaceRouteReconcileMu.Unlock()
	s.invalidateSurfaceHostCache()

	parts := instances.AgentHiveProtectedSurfaces(spec)
	if len(parts) == 0 {
		hasExisting, err := s.hasSurfaceRouteForInstance(ctx, spec.ID)
		if err != nil || !hasExisting {
			if err != nil {
				log.Printf("surface route pre/post-render check for instance %s: %v", spec.ID, err)
			}
			return nil
		}
	}
	settings, err := s.provisioner.RoutingSettings(ctx)
	if err != nil {
		log.Printf("surface route settings for instance %s: %v", spec.ID, err)
		return nil
	}
	ready := map[string]bool{}
	keep := map[string]bool{}
	if s.authMode != AuthModeNone && s.publicURL != "" {
		for _, part := range parts {
			if !part.External || part.Host == "" {
				continue
			}
			partName := surfacePartName(part)
			if partName == "" {
				continue
			}
			target, ok, targetErr := s.freshSurfaceTargetForHost(ctx, part.Host)
			if targetErr != nil {
				log.Printf("fresh surface host lookup for instance %s: %v", spec.ID, targetErr)
				keep[surfaceRouteName(spec.ID, partName)] = true
				continue
			}
			if !ok || target.Spec.ID != spec.ID || string(target.Part) != partName {
				continue
			}
			name := surfaceRouteName(spec.ID, partName)
			keep[name] = true
			if routeErr := s.ensureSurfaceRoute(ctx, name, desiredSurfaceRoute{spec: spec, part: target}, settings); routeErr != nil {
				if isSurfaceRouteCreateError(routeErr) {
					return routeErr
				}
				log.Printf("surface route update for instance %s: %v", spec.ID, routeErr)
				continue
			}
			ready[name] = true
		}
	}
	if err := s.pruneSurfaceRoutesForApply(ctx, spec, keep, ready, settings.Type); err != nil {
		log.Printf("surface route cleanup for instance %s: %v", spec.ID, err)
	}
	return nil
}

func surfacePartName(part instances.SurfaceAuthPart) string {
	return instances.SurfacePartName(part.Capability, part.Key)
}

func (s *Server) hasSurfaceRouteForInstance(ctx context.Context, instanceID string) (bool, error) {
	ingresses, err := s.provisioner.KubernetesClient().NetworkingV1().Ingresses(s.definitionNS).List(ctx, metav1.ListOptions{LabelSelector: surfaceRouteLabel + "=true"})
	if err != nil {
		return false, err
	}
	for _, route := range ingresses.Items {
		for _, owner := range route.OwnerReferences {
			if owner.Name == instanceID {
				return true, nil
			}
		}
	}
	resource, err := s.dynamicRoutes()
	if err != nil {
		return false, err
	}
	routes, err := resource.List(ctx, metav1.ListOptions{LabelSelector: surfaceRouteLabel + "=true"})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, route := range routes.Items {
		for _, owner := range route.GetOwnerReferences() {
			if owner.Name == instanceID {
				return true, nil
			}
		}
	}
	return false, nil
}

func surfaceRouteName(id, part string) string {
	if part == "terminal" || part == "browser" {
		return "surface-" + strings.Trim(id, "-") + "-" + part
	}
	sum := sha256.Sum256([]byte(part))
	return "surface-" + strings.Trim(id, "-") + "-s-" + hex.EncodeToString(sum[:])[:10]
}

func (s *Server) ensureSurfaceRoute(ctx context.Context, name string, route desiredSurfaceRoute, settings instances.RoutingSettings) error {
	if s.templateClient == nil || s.definitionNS == "" {
		return fmt.Errorf("AgentInstance route owner lookup is unavailable")
	}
	owner := &v1alpha1.AgentInstance{}
	if err := s.templateClient.Get(ctx, types.NamespacedName{Namespace: s.definitionNS, Name: route.spec.ID}, owner); err != nil {
		return err
	}
	controller, block := true, true
	ownerRef := metav1.OwnerReference{APIVersion: v1alpha1.GroupVersion.String(), Kind: "AgentInstance", Name: owner.Name, UID: owner.UID, Controller: &controller, BlockOwnerDeletion: &block}
	labels := routeLabels(settings.Labels)
	labels[surfaceRouteLabel] = "true"
	labels["agenthive.io/instance"] = route.spec.Name
	annotations := routeAnnotations(settings.Annotations)
	if settings.Type == instances.RouteTypeHTTPRoute {
		return s.ensureSurfaceHTTPRoute(ctx, name, route.part.Host, settings, labels, annotations, ownerRef)
	}
	return s.ensureSurfaceIngress(ctx, name, route.part.Host, settings, labels, surfaceIngressAnnotations(annotations), ownerRef)
}

// Agent Ingresses get these from charts/agenthive-instance/values.yaml, and
// the Agent routes settings are merged over them. Surface Ingresses aren't
// rendered by that chart, so they need the same defaults: without the
// timeouts, ingress-nginx cuts a terminal after 60 quiet seconds.
const surfaceIngressDefaultClass = "nginx"

var surfaceIngressDefaultAnnotations = map[string]string{
	"cert-manager.io/cluster-issuer":                 "letsencrypt",
	"nginx.ingress.kubernetes.io/proxy-read-timeout": "3600",
	"nginx.ingress.kubernetes.io/proxy-send-timeout": "3600",
	"nginx.ingress.kubernetes.io/proxy-buffering":    "off",
}

func surfaceIngressAnnotations(configured map[string]string) map[string]string {
	result := make(map[string]string, len(surfaceIngressDefaultAnnotations)+len(configured))
	for key, value := range surfaceIngressDefaultAnnotations {
		result[key] = value
	}
	for key, value := range configured {
		result[key] = value
	}
	return result
}

func routeLabels(entries []instances.RouteMetadataEntry) map[string]string {
	result := map[string]string{}
	for _, e := range entries {
		result[e.Key] = e.Value
	}
	return result
}
func routeAnnotations(entries []instances.RouteMetadataEntry) map[string]string {
	result := map[string]string{}
	for _, e := range entries {
		result[e.Key] = e.Value
	}
	return result
}

var httpRouteGVR = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
var certificateGVR = schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}

func (s *Server) ensureSurfaceIngress(ctx context.Context, name, host string, settings instances.RoutingSettings, labels, annotations map[string]string, owner metav1.OwnerReference) error {
	obj := buildSurfaceIngress(name, s.definitionNS, host, settings, labels, annotations, owner)
	resource := s.provisioner.KubernetesClient().NetworkingV1().Ingresses(s.definitionNS)
	for attempt := 0; attempt < 3; attempt++ {
		current, err := resource.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			if _, err := resource.Create(ctx, obj, metav1.CreateOptions{}); err != nil {
				if apierrors.IsAlreadyExists(err) {
					continue
				}
				return &surfaceRouteCreateError{err: err}
			}
			return nil
		}
		if err != nil {
			return err
		}
		if reflect.DeepEqual(current.Spec, obj.Spec) && managedMetadataMatches(current.Labels, labels) && managedMetadataMatches(current.Annotations, annotations) && reflect.DeepEqual(current.OwnerReferences, obj.OwnerReferences) {
			return nil
		}
		obj.Labels = mergeManagedMetadata(current.Labels, labels)
		obj.Annotations = mergeManagedMetadata(current.Annotations, annotations)
		obj.ResourceVersion = current.ResourceVersion
		if _, err := resource.Update(ctx, obj, metav1.UpdateOptions{}); apierrors.IsConflict(err) {
			continue
		} else {
			return err
		}
	}
	return fmt.Errorf("reconciling Ingress %q exceeded retry limit", name)
}

func buildSurfaceIngress(name, namespace, host string, settings instances.RoutingSettings, labels, annotations map[string]string, owner metav1.OwnerReference) *networkingv1.Ingress {
	pathType := networkingv1.PathTypePrefix
	secretName := name + "-tls"
	className := settings.IngressClassName
	if className == "" {
		className = surfaceIngressDefaultClass
	}
	obj := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels, Annotations: annotations, OwnerReferences: []metav1.OwnerReference{owner}},
		Spec: networkingv1.IngressSpec{
			IngressClassName: &className,
			TLS:              []networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: secretName}},
			Rules: []networkingv1.IngressRule{{
				Host: host,
				IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{
					Path: "/", PathType: &pathType,
					Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: "agenthive-surfaces", Port: networkingv1.ServiceBackendPort{Number: 8091}}},
				}}}},
			}},
		},
	}
	return obj
}

func (s *Server) ensureSurfaceHTTPRoute(ctx context.Context, name, host string, settings instances.RoutingSettings, labels, annotations map[string]string, owner metav1.OwnerReference) error {
	obj := buildSurfaceHTTPRoute(name, s.definitionNS, host, settings, labels, annotations, owner)
	resource, err := s.dynamicRoutes()
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 3; attempt++ {
		current, err := resource.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			if _, err := resource.Create(ctx, obj, metav1.CreateOptions{}); err != nil {
				if apierrors.IsAlreadyExists(err) {
					continue
				}
				return &surfaceRouteCreateError{err: err}
			}
			return nil
		}
		if err != nil {
			return err
		}
		if surfaceHTTPRouteSpecMatches(current.Object["spec"], obj.Object["spec"], s.definitionNS) && managedMetadataMatches(current.GetLabels(), labels) && managedMetadataMatches(current.GetAnnotations(), annotations) && reflect.DeepEqual(current.GetOwnerReferences(), obj.GetOwnerReferences()) {
			return nil
		}
		obj.SetLabels(mergeManagedMetadata(current.GetLabels(), labels))
		obj.SetAnnotations(mergeManagedMetadata(current.GetAnnotations(), annotations))
		obj.SetResourceVersion(current.GetResourceVersion())
		if _, err := resource.Update(ctx, obj, metav1.UpdateOptions{}); apierrors.IsConflict(err) {
			continue
		} else {
			return err
		}
	}
	return fmt.Errorf("reconciling HTTPRoute %q exceeded retry limit", name)
}

func managedMetadataMatches(current, desired map[string]string) bool {
	for key, value := range desired {
		if current[key] != value {
			return false
		}
	}
	return true
}

func mergeManagedMetadata(current, desired map[string]string) map[string]string {
	merged := make(map[string]string, len(current)+len(desired))
	for key, value := range current {
		merged[key] = value
	}
	for key, value := range desired {
		merged[key] = value
	}
	return merged
}

func surfaceHTTPRouteSpecMatches(currentValue, desiredValue interface{}, namespace string) bool {
	current, ok := currentValue.(map[string]interface{})
	if !ok {
		return false
	}
	desired, ok := desiredValue.(map[string]interface{})
	if !ok {
		return false
	}
	if !reflect.DeepEqual(current["hostnames"], desired["hostnames"]) {
		return false
	}
	currentParents, okCurrent := current["parentRefs"].([]interface{})
	desiredParents, okDesired := desired["parentRefs"].([]interface{})
	if !okCurrent || !okDesired || len(currentParents) != len(desiredParents) {
		return false
	}
	for i, raw := range desiredParents {
		want, okWant := raw.(map[string]interface{})
		got, okGot := currentParents[i].(map[string]interface{})
		if !okWant || !okGot || got["name"] != want["name"] {
			return false
		}
		for _, field := range []string{"namespace", "sectionName"} {
			if expected, exists := want[field]; exists {
				if got[field] != expected {
					return false
				}
			} else if field == "namespace" && got[field] != nil && got[field] != namespace {
				return false
			} else if field == "sectionName" && got[field] != nil {
				return false
			}
		}
	}
	currentRules, okCurrent := current["rules"].([]interface{})
	desiredRules, okDesired := desired["rules"].([]interface{})
	if !okCurrent || !okDesired || len(currentRules) != len(desiredRules) {
		return false
	}
	for i, raw := range desiredRules {
		wantRule, okWant := raw.(map[string]interface{})
		gotRule, okGot := currentRules[i].(map[string]interface{})
		if !okWant || !okGot {
			return false
		}
		wantBackends, okWant := wantRule["backendRefs"].([]interface{})
		gotBackends, okGot := gotRule["backendRefs"].([]interface{})
		if !okWant || !okGot || len(wantBackends) != len(gotBackends) {
			return false
		}
		for j, backendRaw := range wantBackends {
			want, okWant := backendRaw.(map[string]interface{})
			got, okGot := gotBackends[j].(map[string]interface{})
			if !okWant || !okGot || got["name"] != want["name"] || got["port"] != want["port"] {
				return false
			}
		}
	}
	return true
}

func buildSurfaceHTTPRoute(name, namespace, host string, settings instances.RoutingSettings, labels, annotations map[string]string, owner metav1.OwnerReference) *unstructured.Unstructured {
	refs := make([]interface{}, 0, len(settings.ParentRefs))
	for _, ref := range settings.ParentRefs {
		item := map[string]interface{}{"name": ref.Name}
		if ref.Namespace != "" {
			item["namespace"] = ref.Namespace
		}
		if ref.SectionName != "" {
			item["sectionName"] = ref.SectionName
		}
		refs = append(refs, item)
	}
	obj := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute",
		"metadata": map[string]interface{}{
			"name": name, "namespace": namespace, "labels": stringMapAny(labels), "annotations": stringMapAny(annotations),
			"ownerReferences": []interface{}{map[string]interface{}{"apiVersion": owner.APIVersion, "kind": owner.Kind, "name": owner.Name, "uid": string(owner.UID), "controller": true, "blockOwnerDeletion": true}},
		},
		"spec": map[string]interface{}{"parentRefs": refs, "hostnames": []interface{}{host}, "rules": []interface{}{map[string]interface{}{"backendRefs": []interface{}{map[string]interface{}{"name": "agenthive-surfaces", "port": int64(8091)}}}}},
	}}
	return obj
}

func (s *Server) dynamicRoutes() (dynamic.ResourceInterface, error) {
	dyn, err := s.provisioner.DynamicClient()
	if err != nil {
		return nil, err
	}
	return dyn.Resource(httpRouteGVR).Namespace(s.definitionNS), nil
}
func stringMapAny(values map[string]string) map[string]interface{} {
	result := map[string]interface{}{}
	for k, v := range values {
		result[k] = v
	}
	return result
}
func (s *Server) pruneSurfaceRoutes(ctx context.Context, desired map[string]desiredSurfaceRoute, ready map[string]bool, routeType instances.RouteType) error {
	kube := s.provisioner.KubernetesClient()
	var errs []error
	ingresses, err := kube.NetworkingV1().Ingresses(s.definitionNS).List(ctx, metav1.ListOptions{LabelSelector: surfaceRouteLabel + "=true"})
	if err != nil {
		errs = append(errs, fmt.Errorf("listing surface Ingresses: %w", err))
	} else {
		for _, ing := range ingresses.Items {
			if _, ok := desired[ing.Name]; ok {
				if routeType == instances.RouteTypeIngress || !ready[ing.Name] {
					continue
				}
			} else if len(ing.Spec.Rules) > 0 && len(ing.OwnerReferences) > 0 {
				waiting, waitErr := s.surfaceRouteWaitingForAgentRoute(ctx, ing.OwnerReferences[0].Name, ing.Spec.Rules[0].Host, routeType)
				if waitErr != nil {
					errs = append(errs, waitErr)
				}
				if waiting {
					continue
				}
			}
			if err := kube.NetworkingV1().Ingresses(s.definitionNS).Delete(ctx, ing.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				errs = append(errs, fmt.Errorf("deleting surface Ingress %q: %w", ing.Name, err))
			}
		}
	}
	resource, clientErr := s.dynamicRoutes()
	if clientErr != nil {
		return errors.Join(append(errs, fmt.Errorf("getting HTTPRoute client: %w", clientErr))...)
	}
	routes, err := resource.List(ctx, metav1.ListOptions{LabelSelector: surfaceRouteLabel + "=true"})
	if apierrors.IsNotFound(err) {
		// No Gateway API on this cluster: there are no HTTPRoutes to prune.
		return errors.Join(append(errs, s.pruneOrphanedSurfaceTLSSecrets(ctx))...)
	}
	if err != nil {
		errs = append(errs, fmt.Errorf("listing surface HTTPRoutes: %w", err))
		return errors.Join(append(errs, s.pruneOrphanedSurfaceTLSSecrets(ctx))...)
	}
	for _, route := range routes.Items {
		if _, ok := desired[route.GetName()]; ok {
			if routeType == instances.RouteTypeHTTPRoute || !ready[route.GetName()] {
				continue
			}
		} else if hosts, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames"); len(hosts) > 0 && len(route.GetOwnerReferences()) > 0 {
			waiting, waitErr := s.surfaceRouteWaitingForAgentRoute(ctx, route.GetOwnerReferences()[0].Name, hosts[0], routeType)
			if waitErr != nil {
				errs = append(errs, waitErr)
			}
			if waiting {
				continue
			}
		}
		if err := resource.Delete(ctx, route.GetName(), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("deleting surface HTTPRoute %q: %w", route.GetName(), err))
		}
	}
	return errors.Join(append(errs, s.pruneOrphanedSurfaceTLSSecrets(ctx))...)
}

func (s *Server) pruneOrphanedSurfaceTLSSecrets(ctx context.Context) error {
	kube := s.provisioner.KubernetesClient()
	secrets, err := kube.CoreV1().Secrets(s.definitionNS).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("listing surface TLS Secrets: %w", err)
	}
	dyn, err := s.provisioner.DynamicClient()
	if err != nil {
		return fmt.Errorf("getting Certificate client: %w", err)
	}
	var certificates []unstructured.Unstructured
	certificatesLoaded := false
	for _, secret := range secrets.Items {
		if secret.Type != corev1.SecretTypeTLS || !surfaceTLSSecretName.MatchString(secret.Name) {
			continue
		}
		ingressName := strings.TrimSuffix(secret.Name, "-tls")
		if _, err := kube.NetworkingV1().Ingresses(s.definitionNS).Get(ctx, ingressName, metav1.GetOptions{}); err == nil {
			continue
		} else if !apierrors.IsNotFound(err) {
			return fmt.Errorf("checking surface Ingress %q for TLS Secret: %w", ingressName, err)
		}
		if !certificatesLoaded {
			list, err := dyn.Resource(certificateGVR).Namespace(s.definitionNS).List(ctx, metav1.ListOptions{})
			if err != nil && !apierrors.IsNotFound(err) {
				return fmt.Errorf("listing cert-manager Certificates before deleting surface TLS Secret %q: %w", secret.Name, err)
			}
			// Not found means that cert-manager isn't installed, so nothing
			// would issue the Secret again.
			if err == nil {
				certificates = list.Items
			}
			certificatesLoaded = true
		}
		if certificatesReferenceSecret(certificates, secret.Name) {
			continue
		}
		if err := kube.CoreV1().Secrets(s.definitionNS).Delete(ctx, secret.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting orphaned surface TLS Secret %q: %w", secret.Name, err)
		}
	}
	return nil
}

var surfaceTLSSecretName = regexp.MustCompile(`^surface-[a-z0-9]+(?:-[a-z0-9]+)*-(terminal|browser|s-[a-f0-9]{10})-tls$`)

func certificatesReferenceSecret(items []unstructured.Unstructured, secretName string) bool {
	for _, certificate := range items {
		name, _, _ := unstructured.NestedString(certificate.Object, "spec", "secretName")
		if name == secretName {
			return true
		}
	}
	return false
}

func (s *Server) pruneSurfaceRoutesForApply(ctx context.Context, spec instances.StoredSpec, keep, ready map[string]bool, routeType instances.RouteType) error {
	var errs []error
	names := map[string]bool{}
	ingresses, err := s.provisioner.KubernetesClient().NetworkingV1().Ingresses(s.definitionNS).List(ctx, metav1.ListOptions{LabelSelector: surfaceRouteLabel + "=true"})
	if err != nil {
		errs = append(errs, fmt.Errorf("listing surface Ingresses for instance %s: %w", spec.ID, err))
	} else {
		for _, ingress := range ingresses.Items {
			for _, owner := range ingress.OwnerReferences {
				if owner.Name == spec.ID {
					names[ingress.Name] = true
				}
			}
		}
	}
	resource, routeErr := s.dynamicRoutes()
	if routeErr != nil {
		errs = append(errs, routeErr)
	} else if routes, listErr := resource.List(ctx, metav1.ListOptions{LabelSelector: surfaceRouteLabel + "=true"}); listErr != nil && !apierrors.IsNotFound(listErr) {
		errs = append(errs, fmt.Errorf("listing surface HTTPRoutes for instance %s: %w", spec.ID, listErr))
	} else if listErr == nil {
		for _, route := range routes.Items {
			for _, owner := range route.GetOwnerReferences() {
				if owner.Name == spec.ID {
					names[route.GetName()] = true
				}
			}
		}
	}
	for name := range names {
		keepRoute := keep[name]
		if keepRoute && !ready[name] {
			continue
		}
		if !keepRoute {
			if ingress, err := s.provisioner.KubernetesClient().NetworkingV1().Ingresses(s.definitionNS).Get(ctx, name, metav1.GetOptions{}); err == nil && len(ingress.Spec.Rules) > 0 {
				waiting, waitErr := s.surfaceRouteWaitingForAgentRoute(ctx, spec.ID, ingress.Spec.Rules[0].Host, routeType)
				if waitErr != nil {
					errs = append(errs, waitErr)
				}
				if waiting {
					continue
				}
			} else if err != nil && !apierrors.IsNotFound(err) {
				errs = append(errs, fmt.Errorf("reading surface Ingress %q: %w", name, err))
			}
			if resource, err := s.dynamicRoutes(); err != nil {
				errs = append(errs, err)
			} else if route, err := resource.Get(ctx, name, metav1.GetOptions{}); err == nil {
				hosts, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
				if len(hosts) > 0 {
					waiting, waitErr := s.surfaceRouteWaitingForAgentRoute(ctx, spec.ID, hosts[0], routeType)
					if waitErr != nil {
						errs = append(errs, waitErr)
					}
					if waiting {
						continue
					}
				}
			} else if !apierrors.IsNotFound(err) {
				errs = append(errs, fmt.Errorf("reading surface HTTPRoute %q: %w", name, err))
			}
		}
		if routeType == instances.RouteTypeIngress {
			if resource, err := s.dynamicRoutes(); err != nil {
				errs = append(errs, err)
			} else if err := resource.Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				errs = append(errs, fmt.Errorf("deleting surface HTTPRoute %q: %w", name, err))
			}
		} else if err := s.deleteSurfaceIngress(ctx, name); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Server) deleteSurfaceIngress(ctx context.Context, name string) error {
	resource := s.provisioner.KubernetesClient().NetworkingV1().Ingresses(s.definitionNS)
	_, err := resource.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := resource.Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting surface Ingress %q: %w", name, err)
	}
	return nil
}

func (s *Server) surfaceRouteWaitingForAgentRoute(ctx context.Context, instanceID, host string, routeType instances.RouteType) (bool, error) {
	specs, err := s.provisioner.ListStoredSpecs(ctx)
	if err != nil {
		return false, fmt.Errorf("checking password route replacement for %q: %w", host, err)
	}
	var spec *instances.StoredSpec
	for i := range specs {
		if specs[i].ID == instanceID {
			spec = &specs[i]
			break
		}
	}
	if spec == nil {
		return false, nil
	}
	wanted := false
	for _, exposed := range instances.ExposedHostNames(*spec) {
		if strings.EqualFold(exposed, host) {
			wanted = true
			break
		}
	}
	if !wanted {
		return false, nil
	}
	for _, protected := range instances.AgentHiveProtectedSurfaces(*spec) {
		if protected.External && strings.EqualFold(protected.Host, host) {
			return false, nil
		}
	}
	if routeType == instances.RouteTypeHTTPRoute {
		dyn, err := s.provisioner.DynamicClient()
		if err != nil {
			return false, fmt.Errorf("checking password HTTPRoute for %q: %w", host, err)
		}
		list, err := dyn.Resource(httpRouteGVR).Namespace(spec.Namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return false, fmt.Errorf("listing password HTTPRoutes for %q: %w", host, err)
		}
		for _, route := range list.Items {
			hosts, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
			for _, candidate := range hosts {
				if strings.EqualFold(candidate, host) {
					return false, nil
				}
			}
		}
		return true, nil
	}
	ingresses, err := s.provisioner.KubernetesClient().NetworkingV1().Ingresses(spec.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return false, fmt.Errorf("listing password Ingresses for %q: %w", host, err)
	}
	for _, ingress := range ingresses.Items {
		for _, rule := range ingress.Spec.Rules {
			if strings.EqualFold(rule.Host, host) {
				return false, nil
			}
		}
	}
	return true, nil
}
