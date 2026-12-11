package metrics

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var podMetricsGVR = schema.GroupVersionResource{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods"}
var resourceQuotaGVR = schema.GroupVersionResource{Version: "v1", Resource: "resourcequotas"}

type KubernetesSource struct {
	Discovery discovery.DiscoveryInterface
	Dynamic   dynamic.Interface
	Cache     client.Reader
}

func quantity(value interface{}) resource.Quantity {
	q, _ := resource.ParseQuantity(fmt.Sprint(value))
	return q
}

// ListPods performs discovery and exactly one cluster-wide PodMetrics list.
// Pod and namespace details come only from the informer cache.
func (k *KubernetesSource) ListPods(ctx context.Context, now time.Time) ([]PodUsage, error) {
	if _, err := k.Discovery.ServerResourcesForGroupVersion("metrics.k8s.io/v1beta1"); err != nil {
		return nil, fmt.Errorf("metrics-server discovery failed: %w", err)
	}
	list, err := k.Dynamic.Resource(podMetricsGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("metrics-server pod list failed: %w", err)
	}
	var pods corev1.PodList
	if err := k.Cache.List(ctx, &pods); err != nil {
		return nil, fmt.Errorf("cached pod list: %w", err)
	}
	var namespaces corev1.NamespaceList
	if err := k.Cache.List(ctx, &namespaces); err != nil {
		return nil, fmt.Errorf("cached namespace list: %w", err)
	}
	nsLabels := map[string]map[string]string{}
	for _, ns := range namespaces.Items {
		nsLabels[ns.Name] = ns.Labels
	}
	podMap := map[string]corev1.Pod{}
	sandboxByAgent := map[string]*SandboxUsage{}
	for _, p := range pods.Items {
		podMap[p.Namespace+"/"+p.Name] = p
	}
	for _, namespace := range namespaces.Items {
		labels := namespace.Labels
		if labels[CapabilityLabel] != "k8s-sandbox" || labels[InstanceIDLabel] == "" {
			continue
		}
		id := labels[InstanceIDLabel]
		u := sandboxByAgent[id]
		if u == nil {
			u = &SandboxUsage{}
			sandboxByAgent[id] = u
		}
		u.Namespaces = append(u.Namespaces, namespace.Name)
	}
	quotasByNamespace := make(map[string][]*unstructured.Unstructured)
	if len(sandboxByAgent) > 0 {
		// Only sandbox limit lines need quotas; skip the call when no agent
		// has a sandbox namespace.
		quotas, quotaErr := k.Dynamic.Resource(resourceQuotaGVR).List(ctx, metav1.ListOptions{})
		if quotaErr != nil {
			log.Printf("metrics: resource quota list failed; collecting without sandbox limits: %v", quotaErr)
			quotas = &unstructured.UnstructuredList{}
		}
		for i := range quotas.Items {
			quota := &quotas.Items[i]
			quotasByNamespace[quota.GetNamespace()] = append(quotasByNamespace[quota.GetNamespace()], quota)
		}
	}
	out := make([]PodUsage, 0, len(list.Items))
	for _, item := range list.Items {
		ns, _, _ := unstructured.NestedString(item.Object, "metadata", "namespace")
		name, _, _ := unstructured.NestedString(item.Object, "metadata", "name")
		if labels := nsLabels[ns]; labels[CapabilityLabel] == "k8s-sandbox" && labels[InstanceIDLabel] != "" {
			u := sandboxByAgent[labels[InstanceIDLabel]]
			if u != nil {
				// Pod count follows metrics-server visibility; newly created pods may be absent for a minute.
				u.PodCount++
				containers, _, _ := unstructured.NestedSlice(item.Object, "containers")
				for _, raw := range containers {
					cm, ok := raw.(map[string]interface{})
					if !ok {
						continue
					}
					us, _ := cm["usage"].(map[string]interface{})
					if v, ok := us["cpu"]; ok {
						q := quantity(v)
						u.CPUMillicores += q.MilliValue()
					}
					if v, ok := us["memory"]; ok {
						q := quantity(v)
						u.MemoryBytes += q.Value()
					}
				}
			}
			continue
		}
		pod, ok := podMap[ns+"/"+name]
		if !ok {
			continue
		}
		attribution, ok := Attribute(&pod, nsLabels[ns])
		if !ok {
			continue
		}
		usage := PodUsage{InstanceID: attribution.InstanceID, Component: attribution.Component, Namespace: ns, Name: name, Labels: pod.Labels}
		containers, _, _ := unstructured.NestedSlice(item.Object, "containers")
		for _, raw := range containers {
			cm, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			cn, _ := cm["name"].(string)
			us, _ := cm["usage"].(map[string]interface{})
			c := ContainerUsage{Name: cn, Pod: name}
			if v, ok := us["cpu"]; ok {
				q := quantity(v)
				c.CPUMillicores = q.MilliValue()
			}
			if v, ok := us["memory"]; ok {
				q := quantity(v)
				c.MemoryBytes = q.Value()
			}
			for _, spec := range pod.Spec.Containers {
				if spec.Name == cn {
					if q, ok := spec.Resources.Requests[corev1.ResourceCPU]; ok {
						c.CPURequest = q.MilliValue()
					}
					if q, ok := spec.Resources.Limits[corev1.ResourceCPU]; ok {
						c.CPULimit = q.MilliValue()
					}
					if q, ok := spec.Resources.Requests[corev1.ResourceMemory]; ok {
						c.MemoryRequest = q.Value()
					}
					if q, ok := spec.Resources.Limits[corev1.ResourceMemory]; ok {
						c.MemoryLimit = q.Value()
					}
				}
			}
			usage.Containers = append(usage.Containers, c)
		}
		out = append(out, usage)
	}
	for id, usage := range sandboxByAgent {
		sort.Strings(usage.Namespaces)
		for _, namespace := range usage.Namespaces {
			cpu, cpuOK := tightestQuota(quotasByNamespace[namespace], corev1.ResourceLimitsCPU)
			if !cpuOK {
				cpu, cpuOK = tightestQuota(quotasByNamespace[namespace], corev1.ResourceRequestsCPU)
			}
			mem, memOK := tightestQuota(quotasByNamespace[namespace], corev1.ResourceLimitsMemory)
			if !memOK {
				mem, memOK = tightestQuota(quotasByNamespace[namespace], corev1.ResourceRequestsMemory)
			}
			if cpuOK {
				q := cpu
				usage.CPULimit += q.MilliValue()
			}
			if memOK {
				q := mem
				usage.MemoryLimit += q.Value()
			}
		}
		out = append(out, PodUsage{InstanceID: id, Component: "Sandbox", Sandbox: usage})
	}
	return out, nil
}

func tightestQuota(quotas []*unstructured.Unstructured, name corev1.ResourceName) (resource.Quantity, bool) {
	var tightest resource.Quantity
	found := false
	for _, quota := range quotas {
		value, ok, _ := unstructured.NestedString(quota.Object, "status", "hard", string(name))
		if !ok {
			continue
		}
		q, err := resource.ParseQuantity(value)
		if err != nil {
			continue
		}
		if !found || q.Cmp(tightest) < 0 {
			tightest = q
			found = true
		}
	}
	return tightest, found
}

type AgentLister func(context.Context) (map[string]bool, error)

func (s *Service) Run(ctx context.Context, source MetricsSource, cacheSynced func() bool, listAgents AgentLister) {
	if !s.Enabled {
		return
	}
	if s.Source == "" {
		s.Source = "metrics-server"
	}
	if s.Interval < time.Minute {
		s.Interval = time.Minute
	}
	ticker := time.NewTicker(s.Interval)
	defer ticker.Stop()
	cleanupTicker := time.NewTicker(10 * time.Minute)
	defer cleanupTicker.Stop()
	var active atomic.Bool
	collect := func() {
		defer active.Store(false)
		defer func() {
			if p := recover(); p != nil {
				log.Printf("metrics: recovered collector panic: %v", p)
			}
		}()
		started := time.Now().Truncate(time.Second)
		tickCtx, cancel := context.WithTimeout(ctx, min(s.Interval, 30*time.Second))
		defer cancel()
		snapshot, err := source.ListPods(tickCtx, started)
		if err != nil {
			if s.updateAvailability(false, err.Error()) {
				log.Printf("metrics: unavailable: %v", err)
			}
			return
		}
		if !s.isAvailable() {
			log.Printf("metrics: metrics-server available")
		}
		s.updateAvailability(true, "")
		byAgent := map[string][]Sample{}
		for _, pod := range snapshot {
			if pod.Sandbox != nil {
				u := pod.Sandbox
				byAgent[pod.InstanceID] = append(byAgent[pod.InstanceID], Sample{Time: started, Component: "Sandbox", Container: "Sandbox", Namespace: strings.Join(u.Namespaces, ", "), PodCount: u.PodCount, CPUMillicores: u.CPUMillicores, MemoryBytes: u.MemoryBytes, CPULimit: u.CPULimit, MemoryLimit: u.MemoryLimit})
				continue
			}
			for _, c := range pod.Containers {
				byAgent[pod.InstanceID] = append(byAgent[pod.InstanceID], Sample{Time: started, Pod: c.Pod, Component: pod.Component, Container: c.Name, CPUMillicores: c.CPUMillicores, MemoryBytes: c.MemoryBytes, CPURequest: c.CPURequest, CPULimit: c.CPULimit, MemoryRequest: c.MemoryRequest, MemoryLimit: c.MemoryLimit})
			}
		}
		containers := 0
		for id, samples := range byAgent {
			containers += len(samples)
			s.RecordRecent(id, samples, started)
			if err := s.Store.Append(id, samples); err != nil {
				log.Printf("metrics: append history for agent %s: %v", id, err)
			}
		}
		s.updateCollection(&Collection{At: started, Agents: len(byAgent), Containers: containers, DurationMs: time.Since(started).Milliseconds()})
	}
	cleanup := func() {
		defer func() {
			if p := recover(); p != nil {
				log.Printf("metrics: recovered cleanup panic: %v", p)
			}
		}()
		if cacheSynced == nil || !cacheSynced() || listAgents == nil {
			return
		}
		existing, err := listAgents(ctx)
		if err != nil {
			log.Printf("metrics: cleanup agent list failed: %v", err)
			return
		}
		s.pruneRecent(existing, time.Now())
		n, err := s.Store.Cleanup(true, true, existing, time.Now())
		if err != nil {
			log.Printf("metrics: cleanup failed: %v", err)
			return
		}
		s.updateCleanup(&Cleanup{At: time.Now(), RemovedAgents: n})
	}
	if cacheSynced != nil {
		for !cacheSynced() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	cleanup()
	// Probe immediately after the live-state cache sync so a restart does not
	// report metrics-server unavailable for an entire collection interval.
	if active.CompareAndSwap(false, true) {
		go collect()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-cleanupTicker.C:
			cleanup()
		case <-ticker.C:
			if !active.CompareAndSwap(false, true) {
				continue
			}
			go collect()
		}
	}
}
