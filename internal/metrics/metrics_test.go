package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestAttribute(t *testing.T) {
	pod := &corev1.Pod{}
	pod.Name = "buildkitd-0"
	pod.Namespace = "build"
	pod.Labels = map[string]string{}
	a, ok := Attribute(pod, map[string]string{InstanceIDLabel: "abc"})
	if !ok || a.InstanceID != "abc" || a.Component != "buildkit" {
		t.Fatalf("got %#v %v", a, ok)
	}
	if _, ok := Attribute(pod, map[string]string{InstanceIDLabel: "abc", CapabilityLabel: "k8s-sandbox"}); ok {
		t.Fatal("sandbox was attributed")
	}
	pod.Name = "custom-extra-0"
	a, ok = Attribute(pod, map[string]string{InstanceIDLabel: "abc"})
	if !ok || a.Component != "other" {
		t.Fatalf("unrecognized pod component = %#v, %v", a, ok)
	}
}

func TestCleanupSafetyAndNames(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	for _, name := range []string{"bcdfghjklmnp", "bad_name", "notes"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.Cleanup(false, true, nil, time.Now()); err != nil || n != 0 {
		t.Fatalf("unsynced cleanup: %d %v", n, err)
	}
	if n, err := s.Cleanup(true, false, nil, time.Now()); err != nil || n != 0 {
		t.Fatalf("failed list cleanup: %d %v", n, err)
	}
	old := filepath.Join(dir, "bcdfghjklmnp", "2020-01-01.jsonl")
	if err := os.WriteFile(old, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	strange := filepath.Join(dir, "bcdfghjklmnp", "keep.txt")
	if err := os.WriteFile(strange, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cleanup(true, true, map[string]bool{"bcdfghjklmnp": true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old day file kept: %v", err)
	}
	if _, err := os.Stat(strange); err != nil {
		t.Fatalf("non-day file removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad_name")); err != nil {
		t.Fatalf("invalid ID folder removed: %v", err)
	}
}

func TestMaxBucketsKeepsPeak(t *testing.T) {
	start := time.Unix(0, 0)
	in := make([]Sample, 1000)
	for i := range in {
		in[i] = Sample{Time: start.Add(time.Duration(i) * time.Second), CPUMillicores: int64(i), MemoryBytes: int64(1000 - i)}
	}
	out := MaxBuckets(in, 500)
	if len(out) > 500 {
		t.Fatalf("too many: %d", len(out))
	}
	found := false
	for _, s := range out {
		if s.CPUMillicores == 999 {
			found = true
		}
	}
	if !found {
		t.Fatal("CPU maximum was lost")
	}
}

func TestStorageRoundTripSkipsPartialLine(t *testing.T) {
	dir := t.TempDir()
	store := Store{Dir: dir}
	now := time.Now().UTC().Truncate(time.Second)
	id := "bcdfghjklmnp"
	want := Sample{Time: now, Pod: "pod-a", Component: "agent", Container: "agent", CPUMillicores: 42, MemoryBytes: 1000}
	if err := store.Append(id, []Sample{want}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id, now.Format("2006-01-02")+".jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"t":`)
	f.Close()
	got, _, err := store.Read(id, now.Add(-time.Minute), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].CPUMillicores != want.CPUMillicores {
		t.Fatalf("got %#v", got)
	}
	if _, err := json.Marshal(got); err != nil {
		t.Fatal(err)
	}
}

func TestStatusAdminFields(t *testing.T) {
	s := &Service{Enabled: true, Source: "metrics-server", Interval: time.Minute, Store: Store{Dir: t.TempDir()}, LastCollection: &Collection{At: time.Now()}, LastCleanup: &Cleanup{At: time.Now()}}
	user := s.Status(false)
	for _, key := range []string{"lastCollection", "lastCleanup", "storage"} {
		if _, ok := user[key]; ok {
			t.Fatalf("non-admin status leaked %s", key)
		}
	}
	admin := s.Status(true)
	for _, key := range []string{"lastCollection", "lastCleanup", "storage"} {
		if _, ok := admin[key]; !ok {
			t.Fatalf("admin status omitted %s", key)
		}
	}
}

func BenchmarkMetrics500Agents(b *testing.B) {
	dir := b.TempDir()
	store := Store{Dir: dir}
	now := time.Now().UTC()
	usage := make([]PodUsage, 1000)
	for i := range usage {
		alphabet := "bcdfghjklmnpqrstvwxz2456789"
		agent := i % 500
		id := "bcdfghjklm" + string(alphabet[(agent/len(alphabet))%len(alphabet)]) + string(alphabet[agent%len(alphabet)])
		usage[i] = PodUsage{InstanceID: id, Component: "agent", Namespace: "ns", Name: fmt.Sprintf("pod-%d", i), Containers: []ContainerUsage{{Name: "agent", Pod: fmt.Sprintf("pod-%d", i), CPUMillicores: int64(i), MemoryBytes: int64(i * 1024)}}}
	}
	// Seed a realistic seven-day history for one agent (four containers,
	// one sample per minute) outside the timed section.
	seedID := "bcdfghjklmbb"
	seedDir := filepath.Join(dir, seedID)
	if err := os.MkdirAll(seedDir, 0700); err != nil {
		b.Fatal(err)
	}
	files := map[string]*bytes.Buffer{}
	encoders := map[string]*json.Encoder{}
	for minute := 0; minute < 7*24*60; minute++ {
		ts := now.Add(-7*24*time.Hour + time.Duration(minute)*time.Minute)
		day := ts.Format("2006-01-02")
		if encoders[day] == nil {
			files[day] = &bytes.Buffer{}
			encoders[day] = json.NewEncoder(files[day])
		}
		for _, container := range []string{"agent", "browser", "ttyd", "proxy"} {
			if err := encoders[day].Encode(Sample{Time: ts, Pod: "agent-0", Component: "agent", Container: container, CPUMillicores: 125, MemoryBytes: 128 << 20}); err != nil {
				b.Fatal(err)
			}
		}
	}
	for day, data := range files {
		if err := os.WriteFile(filepath.Join(seedDir, day+".jsonl"), data.Bytes(), 0600); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		byAgent := make(map[string][]Sample, 500)
		for _, pod := range usage {
			for _, c := range pod.Containers {
				byAgent[pod.InstanceID] = append(byAgent[pod.InstanceID], Sample{Time: now, Pod: c.Pod, Component: pod.Component, Container: c.Name, CPUMillicores: c.CPUMillicores, MemoryBytes: c.MemoryBytes})
			}
		}
		for id, samples := range byAgent {
			if err := store.Append(id, samples); err != nil {
				b.Fatal(err)
			}
		}
		if _, _, err := store.Read("bcdfghjklmbb", now.Add(-7*24*time.Hour), 32<<20); err != nil {
			b.Fatal(err)
		}
	}
}

func TestAttributeUsesOwnersBeforePodNames(t *testing.T) {
	ns := map[string]string{InstanceIDLabel: "abc"}
	cases := []struct {
		name, component, ownerKind, ownerName string
	}{
		{"pi-agent-0", "agent", "StatefulSet", "pi-agent"},
		{"my-task-runner-0", "agent", "StatefulSet", "my-task-runner"},
		{"raw-resources-abc", "other", "Deployment", "raw-resources"},
	}
	for _, tc := range cases {
		pod := &corev1.Pod{}
		pod.Name = tc.name
		pod.Namespace = "agent"
		pod.OwnerReferences = []metav1.OwnerReference{{Kind: tc.ownerKind, Name: tc.ownerName}}
		a, ok := Attribute(pod, ns)
		if !ok || a.Component != tc.component {
			t.Errorf("%s attributed as %#v, %v; want %s", tc.name, a, ok, tc.component)
		}
	}
}

type metricsDiscovery struct{ discovery.DiscoveryInterface }

func (metricsDiscovery) ServerResourcesForGroupVersion(string) (*metav1.APIResourceList, error) {
	return &metav1.APIResourceList{GroupVersion: "metrics.k8s.io/v1beta1"}, nil
}

func TestSandboxUsageSumsPodsAndUsesQuota(t *testing.T) {
	const id = "bcdfghjklmnp"
	for _, tc := range []struct {
		name                string
		hard                corev1.ResourceList
		wantCPU, wantMemory int64
	}{
		{"limits", corev1.ResourceList{corev1.ResourceLimitsCPU: resource.MustParse("2"), corev1.ResourceLimitsMemory: resource.MustParse("1Gi")}, 1000, 512 << 20},
		{"requests fallback", corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse("1500m"), corev1.ResourceRequestsMemory: resource.MustParse("512Mi")}, 1500, 512 << 20},
		{"no quota", nil, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := []client.Object{&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Labels: map[string]string{InstanceIDLabel: id, CapabilityLabel: "k8s-sandbox"}}}}
			if tc.hard != nil {
				objects = append(objects, &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "quota", Namespace: "sandbox"}, Status: corev1.ResourceQuotaStatus{Hard: tc.hard}})
			}
			dynamicObjects := []runtime.Object{}
			listKinds := map[schema.GroupVersionResource]string{podMetricsGVR: "PodMetricsList", podsGVR: "PodList", resourceQuotaGVR: "ResourceQuotaList"}
			if tc.hard != nil {
				hard := map[string]interface{}{}
				for name, value := range tc.hard {
					hard[string(name)] = value.String()
				}
				dynamicObjects = append(dynamicObjects, &unstructured.Unstructured{Object: map[string]interface{}{
					"apiVersion": "v1", "kind": "ResourceQuota", "metadata": map[string]interface{}{"namespace": "sandbox", "name": "quota"},
					"status": map[string]interface{}{"hard": hard},
				}})
				if tc.name == "limits" {
					dynamicObjects = append(dynamicObjects, &unstructured.Unstructured{Object: map[string]interface{}{
						"apiVersion": "v1", "kind": "ResourceQuota", "metadata": map[string]interface{}{"namespace": "sandbox", "name": "quota-two"},
						"status": map[string]interface{}{"hard": map[string]interface{}{"limits.cpu": "1", "limits.memory": "512Mi"}},
					}})
				}
			}
			for i := 0; i < 3; i++ {
				name := fmt.Sprintf("work-%d", i)
				objects = append(objects, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "sandbox"}})
				dynamicObjects = append(dynamicObjects, &unstructured.Unstructured{Object: map[string]interface{}{
					"apiVersion": "metrics.k8s.io/v1beta1", "kind": "PodMetrics",
					"metadata":   map[string]interface{}{"namespace": "sandbox", "name": name},
					"containers": []interface{}{map[string]interface{}{"name": "c", "usage": map[string]interface{}{"cpu": fmt.Sprintf("%dm", (i+1)*100), "memory": fmt.Sprintf("%dMi", (i+1)*10)}}},
				}})
			}
			cache := fake.NewClientBuilder().WithObjects(objects...).Build()
			dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, dynamicObjects...)
			dyn.PrependReactor("list", "pods", func(action ktesting.Action) (bool, runtime.Object, error) {
				list := &unstructured.UnstructuredList{}
				if action.GetResource().Group == "metrics.k8s.io" {
					list.SetAPIVersion("metrics.k8s.io/v1beta1")
					list.SetKind("PodMetricsList")
					for _, object := range dynamicObjects {
						item := object.(*unstructured.Unstructured)
						if item.GetAPIVersion() == "metrics.k8s.io/v1beta1" {
							list.Items = append(list.Items, *item)
						}
					}
				} else {
					list.SetAPIVersion("v1")
					list.SetKind("PodList")
					for i := 0; i < 3; i++ {
						list.Items = append(list.Items, unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]interface{}{"name": fmt.Sprintf("work-%d", i), "namespace": "sandbox"}}})
					}
				}
				return true, list, nil
			})
			source := KubernetesSource{Discovery: metricsDiscovery{}, Dynamic: dyn, Cache: cache}
			got, err := source.ListPods(context.Background(), time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].Sandbox == nil {
				t.Fatalf("got %#v", got)
			}
			u := got[0].Sandbox
			if u.PodCount != 3 || u.CPUMillicores != 600 || u.MemoryBytes != 60<<20 {
				t.Fatalf("summed usage = %#v", u)
			}
			if u.CPULimit != tc.wantCPU || u.MemoryLimit != tc.wantMemory {
				t.Fatalf("quota = %dm/%d, want %dm/%d", u.CPULimit, u.MemoryLimit, tc.wantCPU, tc.wantMemory)
			}
			if tc.name == "limits" {
				quotaLists, podLists, corePodLists := 0, 0, 0
				for _, action := range dyn.Actions() {
					if action.GetVerb() != "list" {
						continue
					}
					resource := action.GetResource()
					switch resource.Resource {
					case "resourcequotas":
						quotaLists++
					case "pods":
						if resource.Group == "metrics.k8s.io" {
							podLists++
						} else {
							corePodLists++
						}
					}
				}
				if quotaLists != 1 || podLists != 1 || corePodLists != 0 {
					t.Fatalf("list calls: quotas=%d metrics pods=%d core pods=%d", quotaLists, podLists, corePodLists)
				}
			}
		})
	}
}

func TestSandboxQuotaListFailureKeepsCollectionAvailable(t *testing.T) {
	const id = "bcdfghjklmnp"
	cache := fake.NewClientBuilder().WithObjects(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Labels: map[string]string{InstanceIDLabel: id, CapabilityLabel: "k8s-sandbox"}}}).Build()
	metricsPod := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "metrics.k8s.io/v1beta1", "kind": "PodMetrics",
		"metadata":   map[string]interface{}{"namespace": "sandbox", "name": "work"},
		"containers": []interface{}{map[string]interface{}{"name": "c", "usage": map[string]interface{}{"cpu": "100m", "memory": "1Mi"}}},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{podMetricsGVR: "PodMetricsList", resourceQuotaGVR: "ResourceQuotaList"}, metricsPod)
	dyn.PrependReactor("list", "resourcequotas", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, fmt.Errorf("quota API unavailable")
	})
	dyn.PrependReactor("list", "pods", func(action ktesting.Action) (bool, runtime.Object, error) {
		if action.GetResource().Group != "metrics.k8s.io" {
			return false, nil, nil
		}
		list := &unstructured.UnstructuredList{}
		list.SetAPIVersion("metrics.k8s.io/v1beta1")
		list.SetKind("PodMetricsList")
		list.Items = append(list.Items, *metricsPod)
		return true, list, nil
	})
	source := KubernetesSource{Discovery: metricsDiscovery{}, Dynamic: dyn, Cache: cache}
	got, err := source.ListPods(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Sandbox == nil || got[0].Sandbox.CPUMillicores != 100 || got[0].Sandbox.CPULimit != 0 {
		t.Fatalf("collection after quota list failure = %#v", got)
	}
}

func TestSandboxStoreUsesOneSampleForAnyPodCount(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	now := time.Now().UTC().Truncate(time.Second)
	id := "bcdfghjklmnp"
	if err := store.Append(id, []Sample{{Time: now, Component: "Sandbox", Container: "Sandbox", Namespace: "sandbox", PodCount: 100, CPUMillicores: 2500, MemoryBytes: 100 << 20}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.Dir, id, now.Format("2006-01-02")+".jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if lines := bytes.Count(data, []byte("\n")); lines != 1 {
		t.Fatalf("stored %d lines, want one series sample", lines)
	}
	got, _, err := store.Read(id, now.Add(-time.Minute), 1<<20)
	if err != nil || len(got) != 1 || got[0].PodCount != 100 {
		t.Fatalf("round trip = %#v, %v", got, err)
	}
}

func TestCleanupRemovesSandboxSeriesWithDeletedAgent(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	now := time.Now().UTC()
	id := "bcdfghjklmnp"
	if err := store.Append(id, []Sample{{Time: now, Component: "Sandbox", Container: "Sandbox", Namespace: "sandbox", PodCount: 4, CPUMillicores: 900}}); err != nil {
		t.Fatal(err)
	}
	removed, err := store.Cleanup(true, true, map[string]bool{}, now)
	if err != nil || removed != 1 {
		t.Fatalf("cleanup = %d, %v; want one removed agent", removed, err)
	}
	if _, _, err := store.Read(id, now.Add(-time.Hour), 1<<20); err != nil {
		t.Fatal(err)
	} else if _, err := os.Stat(filepath.Join(store.Dir, id)); !os.IsNotExist(err) {
		t.Fatalf("deleted agent metrics remain: %v", err)
	}
}
