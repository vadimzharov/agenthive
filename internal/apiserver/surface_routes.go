package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"reflect"
	"strings"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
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
	desired := map[string]desiredSurfaceRoute{}
	if s.authMode != AuthModeNone && s.publicURL != "" {
		specs, err := s.provisioner.ListStoredSpecs(ctx)
		if err != nil {
			return err
		}
		for _, spec := range specs {
			for capID, raw := range spec.Capabilities {
				var parts map[string]json.RawMessage
				if json.Unmarshal(raw, &parts) != nil {
					continue
				}
				for key, rawPart := range parts {
					var config struct {
						External   bool `json:"external"`
						Host, Auth string
					}
					if json.Unmarshal(rawPart, &config) != nil || !config.External || config.Auth != "agenthive" {
						continue
					}
					partName := ""
					if capID == "terminal" && key == "tty" {
						partName = "terminal"
					}
					if capID == "browser" && key == "web" {
						partName = "browser"
					}
					if partName == "" || config.Host == "" {
						continue
					}
					target, ok, err := s.surfaceTargetForHost(ctx, config.Host)
					if err != nil {
						return err
					}
					if ok && target.Spec.ID == spec.ID && string(target.Part) == partName {
						desired[surfaceRouteName(spec.ID, partName)] = desiredSurfaceRoute{spec: spec, part: target}
					}
				}
			}
		}
	}
	settings, err := s.provisioner.RoutingSettings(ctx)
	if err != nil {
		return err
	}
	for name, route := range desired {
		if err := s.ensureSurfaceRoute(ctx, name, route, settings); err != nil {
			return err
		}
	}
	return s.pruneSurfaceRoutes(ctx, desired, settings.Type)
}

func surfaceRouteName(id, part string) string { return "surface-" + strings.Trim(id, "-") + "-" + part }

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
	return s.ensureSurfaceIngress(ctx, name, route.part.Host, settings, labels, annotations, ownerRef)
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

func (s *Server) ensureSurfaceIngress(ctx context.Context, name, host string, settings instances.RoutingSettings, labels, annotations map[string]string, owner metav1.OwnerReference) error {
	obj := buildSurfaceIngress(name, s.definitionNS, host, settings, labels, annotations, owner)
	current, err := s.provisioner.KubernetesClient().NetworkingV1().Ingresses(s.definitionNS).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = s.provisioner.KubernetesClient().NetworkingV1().Ingresses(s.definitionNS).Create(ctx, obj, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if reflect.DeepEqual(current.Spec, obj.Spec) && reflect.DeepEqual(current.Labels, obj.Labels) && reflect.DeepEqual(current.Annotations, obj.Annotations) && reflect.DeepEqual(current.OwnerReferences, obj.OwnerReferences) {
		return nil
	}
	obj.ResourceVersion = current.ResourceVersion
	_, err = s.provisioner.KubernetesClient().NetworkingV1().Ingresses(s.definitionNS).Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func buildSurfaceIngress(name, namespace, host string, settings instances.RoutingSettings, labels, annotations map[string]string, owner metav1.OwnerReference) *networkingv1.Ingress {
	pathType := networkingv1.PathTypePrefix
	secretName := name + "-tls"
	obj := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels, Annotations: annotations, OwnerReferences: []metav1.OwnerReference{owner}},
		Spec: networkingv1.IngressSpec{
			IngressClassName: nonEmptyString(settings.IngressClassName),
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
	resource := s.dynamicRoutes()
	current, err := resource.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = resource.Create(ctx, obj, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if reflect.DeepEqual(current.Object["spec"], obj.Object["spec"]) && reflect.DeepEqual(current.GetLabels(), obj.GetLabels()) && reflect.DeepEqual(current.GetAnnotations(), obj.GetAnnotations()) && reflect.DeepEqual(current.GetOwnerReferences(), obj.GetOwnerReferences()) {
		return nil
	}
	obj.SetResourceVersion(current.GetResourceVersion())
	_, err = resource.Update(ctx, obj, metav1.UpdateOptions{})
	return err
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

func (s *Server) dynamicRoutes() dynamic.ResourceInterface {
	dyn, _ := s.provisioner.DynamicClient()
	return dyn.Resource(httpRouteGVR).Namespace(s.definitionNS)
}
func stringMapAny(values map[string]string) map[string]interface{} {
	result := map[string]interface{}{}
	for k, v := range values {
		result[k] = v
	}
	return result
}
func nonEmptyString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (s *Server) pruneSurfaceRoutes(ctx context.Context, desired map[string]desiredSurfaceRoute, routeType instances.RouteType) error {
	kube := s.provisioner.KubernetesClient()
	ingresses, err := kube.NetworkingV1().Ingresses(s.definitionNS).List(ctx, metav1.ListOptions{LabelSelector: surfaceRouteLabel + "=true"})
	if err != nil {
		return err
	}
	for _, ing := range ingresses.Items {
		if _, ok := desired[ing.Name]; ok && routeType == instances.RouteTypeIngress {
			continue
		}
		if err := kube.NetworkingV1().Ingresses(s.definitionNS).Delete(ctx, ing.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		for _, tls := range ing.Spec.TLS {
			if err := kube.CoreV1().Secrets(s.definitionNS).Delete(ctx, tls.SecretName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return fmt.Errorf("deleting surface Ingress certificate Secret %q: %w", tls.SecretName, err)
			}
		}
	}
	routes, err := s.dynamicRoutes().List(ctx, metav1.ListOptions{LabelSelector: surfaceRouteLabel + "=true"})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, route := range routes.Items {
		if _, ok := desired[route.GetName()]; ok && routeType == instances.RouteTypeHTTPRoute {
			continue
		}
		if err := s.dynamicRoutes().Delete(ctx, route.GetName(), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}
