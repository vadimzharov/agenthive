package instances

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func cacheTestReader(t *testing.T, objects ...client.Object) (*CachedLiveStateReader, *kfake.Clientset) {
	t.Helper()
	scheme := k8sruntime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	reader := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	direct := kfake.NewSimpleClientset()
	out := NewCachedLiveStateReader(direct, reader)
	out.MarkSynced(true)
	return out, direct
}

func authorityObjects() []client.Object {
	return []client.Object{
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id", liveLabelsKey: "1"}}},
		&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id", liveLabelsKey: "1"}}},
	}
}

func TestCachedLiveStateReaderAuthoritativeMissDoesNotReadDirect(t *testing.T) {
	r, direct := cacheTestReader(t, authorityObjects()...)
	_, err := r.Client().AppsV1().StatefulSets("agent-ns").Get(context.Background(), "missing", metav1.GetOptions{})
	if err == nil {
		t.Fatal("expected authoritative cache miss")
	}
	if len(direct.Actions()) != 0 {
		t.Fatalf("authoritative miss made direct API calls: %#v", direct.Actions())
	}
}

func TestCachedLiveStateReaderMatchesDirectStatus(t *testing.T) {
	objects := authorityObjects()
	objects[1] = &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id", liveLabelsKey: "1"}}, Status: appsv1.StatefulSetStatus{Replicas: 1, ReadyReplicas: 1}}
	direct := kfake.NewSimpleClientset(objects[0].DeepCopyObject(), objects[1].DeepCopyObject())
	scheme := k8sruntime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = appsv1.AddToScheme(scheme)
	cached := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	live := NewCachedLiveStateReader(direct, cached)
	live.MarkSynced(true)
	spec := StoredSpec{Namespace: "agent-ns", Mode: "persistent"}
	directPhase, directMessage := computeStatus(context.Background(), direct, spec)
	cachePhase, cacheMessage := computeStatus(context.Background(), live.Client(), spec)
	if directPhase != cachePhase || directMessage != cacheMessage {
		t.Fatalf("cache status = (%q, %q), direct status = (%q, %q)", cachePhase, cacheMessage, directPhase, directMessage)
	}
}

func TestCachedLiveStateReaderObservesCacheUpdate(t *testing.T) {
	r, _ := cacheTestReader(t, authorityObjects()...)
	key := client.ObjectKey{Namespace: "agent-ns", Name: "agent"}
	sts := &appsv1.StatefulSet{}
	if err := r.reader.Get(context.Background(), key, sts); err != nil {
		t.Fatal(err)
	}
	sts.Annotations = map[string]string{"change": "visible"}
	if err := r.reader.(client.Writer).Update(context.Background(), sts); err != nil {
		t.Fatal(err)
	}
	got, err := r.Client().AppsV1().StatefulSets("agent-ns").Get(context.Background(), "agent", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Annotations["change"] != "visible" {
		t.Fatalf("cache update not visible: %#v", got.Annotations)
	}
}

func TestCachedLiveStateReaderUsesDirectBeforeSync(t *testing.T) {
	direct := kfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agent-ns"}})
	r := NewCachedLiveStateReader(direct, nil)
	if _, err := r.Client().CoreV1().Namespaces().Get(context.Background(), "agent-ns", metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(direct.Actions()) != 1 {
		t.Fatalf("expected one direct read, got %d", len(direct.Actions()))
	}
}

func TestCachedLiveStateReaderPodRolloutFallback(t *testing.T) {
	objects := authorityObjects()
	objects[1] = &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id", liveLabelsKey: "1"}}, Status: appsv1.StatefulSetStatus{Replicas: 1}}
	direct := kfake.NewSimpleClientset(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "agent-0", Namespace: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id"}}})
	scheme := k8sruntime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = appsv1.AddToScheme(scheme)
	reader := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	r := NewCachedLiveStateReader(direct, reader)
	r.MarkSynced(true)
	pods, err := r.Client().CoreV1().Pods("agent-ns").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(pods.Items) != 1 {
		t.Fatalf("expected direct rollout pod, got %d", len(pods.Items))
	}
	if len(direct.Actions()) != 1 {
		t.Fatalf("expected targeted pod fallback, got %d direct calls", len(direct.Actions()))
	}
}

func TestCachedLiveStateReaderStoppedAgentDoesNotFallback(t *testing.T) {
	objects := authorityObjects()
	objects[1] = &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id", liveLabelsKey: "1"}}}
	r, direct := cacheTestReader(t, objects...)
	if _, err := r.Client().CoreV1().Pods("agent-ns").List(context.Background(), metav1.ListOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(direct.Actions()) != 0 {
		t.Fatalf("stopped agent used direct fallback: %#v", direct.Actions())
	}
}

func TestCachedLiveStateReaderTaskJobIsAuthoritative(t *testing.T) {
	scheme := k8sruntime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = batchv1.AddToScheme(scheme)
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "task", Namespace: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id", liveLabelsKey: "1"}}}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id"}}}
	reader := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(job, ns).Build()
	direct := kfake.NewSimpleClientset()
	live := NewCachedLiveStateReader(direct, reader)
	live.MarkSynced(true)
	if _, err := live.Client().BatchV1().Jobs("agent-ns").Get(context.Background(), "missing", metav1.GetOptions{}); err == nil {
		t.Fatal("expected authoritative job miss")
	}
	if len(direct.Actions()) != 0 {
		t.Fatalf("authoritative task miss used direct client: %#v", direct.Actions())
	}
}

func TestCachedLiveStateReaderPVCFallbackOnlyForClaimTemplates(t *testing.T) {
	objects := authorityObjects()
	objects[1] = &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id", liveLabelsKey: "1"}}, Spec: appsv1.StatefulSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Volumes: []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data"}}}}}}}}
	direct := kfake.NewSimpleClientset(&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "agent-ns"}})
	scheme := k8sruntime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = appsv1.AddToScheme(scheme)
	reader := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	live := NewCachedLiveStateReader(direct, reader)
	live.MarkSynced(true)
	claims, err := live.Client().CoreV1().PersistentVolumeClaims("agent-ns").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(claims.Items) != 1 || len(direct.Actions()) != 1 {
		t.Fatalf("expected PVC fallback, claims=%d calls=%d", len(claims.Items), len(direct.Actions()))
	}
}

func TestCachedLiveStateReaderSecretMetadataHasNoPayload(t *testing.T) {
	objects := authorityObjects()
	scheme := k8sruntime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = appsv1.AddToScheme(scheme)
	_ = metav1.AddMetaToScheme(scheme)
	meta := &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: "credentials", Namespace: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id"}}}
	meta.SetGroupVersionKind(schema.GroupVersionKind{Version: "v1", Kind: "Secret"})
	reader := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(append(objects, meta)...).Build()
	r := NewCachedLiveStateReader(kfake.NewSimpleClientset(), reader)
	r.MarkSynced(true)
	secret, err := r.Client().CoreV1().Secrets("agent-ns").Get(context.Background(), "credentials", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(secret.Data) != 0 || len(secret.StringData) != 0 {
		t.Fatalf("metadata-only Secret unexpectedly has payload: %#v", secret)
	}
}

func BenchmarkCachedLiveStateReader100Agents(b *testing.B) {
	scheme := k8sruntime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = appsv1.AddToScheme(scheme)
	_ = batchv1.AddToScheme(scheme)
	_ = metav1.AddMetaToScheme(scheme)
	objects := make([]client.Object, 0, 800)
	for i := 0; i < 100; i++ {
		ns := fmt.Sprintf("agent-%03d", i)
		id := fmt.Sprintf("id-%03d", i)
		labels := map[string]string{instanceIDLabel: id}
		objects = append(objects,
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: labels}},
			&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: ns, Labels: map[string]string{instanceIDLabel: id, liveLabelsKey: "1"}}},
			&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "agent-0", Namespace: ns, Labels: labels}},
			&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: ns, Labels: labels}},
			&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "buildkit", Namespace: ns, Labels: map[string]string{instanceIDLabel: id}}, Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}}}},
			&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "task", Namespace: ns, Labels: map[string]string{instanceIDLabel: id, liveLabelsKey: "1"}}},
		)
		for _, kind := range []string{"Secret", "ConfigMap"} {
			meta := &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: strings.ToLower(kind), Namespace: ns, Labels: labels}}
			meta.SetGroupVersionKind(schema.GroupVersionKind{Version: "v1", Kind: kind})
			objects = append(objects, meta)
		}
	}
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	reader := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	live := NewCachedLiveStateReader(kfake.NewSimpleClientset(), reader)
	live.MarkSynced(true)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ns := fmt.Sprintf("agent-%03d", i%100)
		_, _ = live.Client().CoreV1().Pods(ns).List(context.Background(), metav1.ListOptions{})
		_, _ = live.Client().CoreV1().PersistentVolumeClaims(ns).List(context.Background(), metav1.ListOptions{})
	}
	if after.TotalAlloc > before.TotalAlloc {
		b.ReportMetric(float64(after.TotalAlloc-before.TotalAlloc)/100, "B/agent-fixture-alloc")
	}
	runtime.KeepAlive(reader)
}

// The namespace marker alone (set before Helm re-renders the agent) must not
// make the cache authoritative: the agent's Secrets may still be unlabeled.
func TestCachedLiveStateReaderNamespaceMarkerAloneIsNotAuthoritative(t *testing.T) {
	r, direct := cacheTestReader(t,
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id", liveLabelsKey: "1"}}},
		&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "agent-ns", Labels: map[string]string{instanceIDLabel: "agent-id"}}},
	)
	_, _ = r.Client().CoreV1().Secrets("agent-ns").Get(context.Background(), "agent-env", metav1.GetOptions{})
	if len(direct.Actions()) != 1 {
		t.Fatalf("want one direct read for a namespace without a marked workload, got %#v", direct.Actions())
	}
}

// The BuildKit namespace has no marked workload of its own; the agent's
// marked StatefulSet in its main namespace makes it authoritative.
func TestCachedLiveStateReaderBuildNamespaceFollowsAgent(t *testing.T) {
	objects := append(authorityObjects(),
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agent-ns-build", Labels: map[string]string{instanceIDLabel: "agent-id"}}},
	)
	r, direct := cacheTestReader(t, objects...)
	if _, err := r.Client().AppsV1().Deployments("agent-ns-build").Get(context.Background(), "buildkitd", metav1.GetOptions{}); err == nil {
		t.Fatal("expected an authoritative miss")
	}
	if len(direct.Actions()) != 0 {
		t.Fatalf("build namespace read went direct: %#v", direct.Actions())
	}
}
