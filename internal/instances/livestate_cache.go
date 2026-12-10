package instances

import (
	"context"
	"strings"
	"sync/atomic"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/client-go/kubernetes"
	appstyped "k8s.io/client-go/kubernetes/typed/apps/v1"
	batchtyped "k8s.io/client-go/kubernetes/typed/batch/v1"
	coretyped "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const liveLabelsKey = "agenthive.io/live-labels"

// CachedLiveStateReader overlays only list-response reads. Its client embeds
// the direct client, so all mutation methods retain their existing behavior.
type CachedLiveStateReader struct {
	direct kubernetes.Interface
	reader client.Reader
	synced atomic.Bool
}

func NewCachedLiveStateReader(direct kubernetes.Interface, reader client.Reader) *CachedLiveStateReader {
	return &CachedLiveStateReader{direct: direct, reader: reader}
}

func (r *CachedLiveStateReader) Client() kubernetes.Interface {
	return cachedClientset{Interface: r.direct, owner: r}
}
func (r *CachedLiveStateReader) MarkSynced(synced bool) { r.synced.Store(synced) }

// CacheRunnable starts the informer cache and publishes synchronization
// asynchronously so neither manager startup nor HTTP readiness waits for it.
func (r *CachedLiveStateReader) CacheRunnable(c cache.Cache) func(context.Context) error {
	return func(ctx context.Context) error {
		go func() {
			if c.Start(ctx) != nil {
				r.synced.Store(false)
				return
			}
			if !c.WaitForCacheSync(ctx) {
				r.synced.Store(false)
				return
			}
			r.synced.Store(true)
			<-ctx.Done()
			r.synced.Store(false)
		}()
		return nil
	}
}

func (r *CachedLiveStateReader) authoritative(ctx context.Context, ns string) bool {
	if !r.synced.Load() || r.reader == nil {
		return false
	}
	var sts appsv1.StatefulSetList
	if err := r.reader.List(ctx, &sts, client.InNamespace(ns)); err == nil {
		for i := range sts.Items {
			if sts.Items[i].Labels[liveLabelsKey] == "1" {
				return true
			}
		}
	}
	var jobs batchv1.JobList
	if err := r.reader.List(ctx, &jobs, client.InNamespace(ns)); err == nil {
		for i := range jobs.Items {
			if jobs.Items[i].Labels[liveLabelsKey] == "1" {
				return true
			}
		}
	}
	// The BuildKit namespace has no StatefulSet or Job. Its instance-ID label
	// associates it with the authoritative main namespace.
	var namespaces corev1.NamespaceList
	if err := r.reader.List(ctx, &namespaces); err == nil {
		own := &corev1.Namespace{}
		if err := r.reader.Get(ctx, client.ObjectKey{Name: ns}, own); err == nil {
			id := own.Labels[instanceIDLabel]
			if id != "" {
				for i := range namespaces.Items {
					if namespaces.Items[i].Labels[instanceIDLabel] == id && namespaces.Items[i].Labels[liveLabelsKey] == "1" {
						return true
					}
				}
			}
		}
	}
	return false
}

func cacheListOptions(opts metav1.ListOptions, ns string) []client.ListOption {
	var out []client.ListOption
	if ns != "" {
		out = append(out, client.InNamespace(ns))
	}
	if strings.TrimSpace(opts.LabelSelector) != "" {
		if sel, err := labels.Parse(opts.LabelSelector); err == nil {
			out = append(out, client.MatchingLabelsSelector{Selector: sel})
		}
	}
	return out
}

func cacheMiss(err error) bool { return apierrors.IsNotFound(err) }
func notFound(resource, name string) error {
	return apierrors.NewNotFound(schema.GroupResource{Resource: resource}, name)
}

type cachedClientset struct {
	kubernetes.Interface
	owner *CachedLiveStateReader
}

func (c cachedClientset) CoreV1() coretyped.CoreV1Interface {
	return cachedCore{CoreV1Interface: c.Interface.CoreV1(), owner: c.owner}
}
func (c cachedClientset) AppsV1() appstyped.AppsV1Interface {
	return cachedApps{AppsV1Interface: c.Interface.AppsV1(), owner: c.owner}
}
func (c cachedClientset) BatchV1() batchtyped.BatchV1Interface {
	return cachedBatch{BatchV1Interface: c.Interface.BatchV1(), owner: c.owner}
}

type cachedCore struct {
	coretyped.CoreV1Interface
	owner *CachedLiveStateReader
}

func (c cachedCore) Pods(ns string) coretyped.PodInterface {
	return cachedPods{PodInterface: c.CoreV1Interface.Pods(ns), owner: c.owner, ns: ns}
}
func (c cachedCore) PersistentVolumeClaims(ns string) coretyped.PersistentVolumeClaimInterface {
	return cachedPVCs{PersistentVolumeClaimInterface: c.CoreV1Interface.PersistentVolumeClaims(ns), owner: c.owner, ns: ns}
}
func (c cachedCore) Namespaces() coretyped.NamespaceInterface {
	return cachedNamespaces{NamespaceInterface: c.CoreV1Interface.Namespaces(), owner: c.owner}
}
func (c cachedCore) Secrets(ns string) coretyped.SecretInterface {
	return cachedSecrets{SecretInterface: c.CoreV1Interface.Secrets(ns), owner: c.owner, ns: ns}
}
func (c cachedCore) ConfigMaps(ns string) coretyped.ConfigMapInterface {
	return cachedConfigMaps{ConfigMapInterface: c.CoreV1Interface.ConfigMaps(ns), owner: c.owner, ns: ns}
}

type cachedPods struct {
	coretyped.PodInterface
	owner *CachedLiveStateReader
	ns    string
}

func (c cachedPods) Get(ctx context.Context, name string, o metav1.GetOptions) (*corev1.Pod, error) {
	var x corev1.Pod
	if c.owner.authoritative(ctx, c.ns) {
		if e := c.owner.reader.Get(ctx, client.ObjectKey{Namespace: c.ns, Name: name}, &x); e == nil {
			return &x, nil
		} else if cacheMiss(e) {
			return nil, notFound("pods", name)
		}
	}
	return c.PodInterface.Get(ctx, name, o)
}
func (c cachedPods) List(ctx context.Context, o metav1.ListOptions) (*corev1.PodList, error) {
	if c.owner.authoritative(ctx, c.ns) {
		var x corev1.PodList
		if e := c.owner.reader.List(ctx, &x, cacheListOptions(o, c.ns)...); e == nil {
			if len(x.Items) == 0 && c.hasRunningWorkload(ctx) {
				return c.PodInterface.List(ctx, o)
			}
			return &x, nil
		}
	}
	return c.PodInterface.List(ctx, o)
}
func (c cachedPods) hasRunningWorkload(ctx context.Context) bool {
	var l appsv1.StatefulSetList
	if c.owner.reader.List(ctx, &l, client.InNamespace(c.ns)) != nil {
		return false
	}
	for _, s := range l.Items {
		if s.Status.Replicas > 0 {
			return true
		}
	}
	return false
}

type cachedPVCs struct {
	coretyped.PersistentVolumeClaimInterface
	owner *CachedLiveStateReader
	ns    string
}

func (c cachedPVCs) Get(ctx context.Context, n string, o metav1.GetOptions) (*corev1.PersistentVolumeClaim, error) {
	var x corev1.PersistentVolumeClaim
	if c.owner.authoritative(ctx, c.ns) {
		if e := c.owner.reader.Get(ctx, client.ObjectKey{Namespace: c.ns, Name: n}, &x); e == nil {
			return &x, nil
		} else if cacheMiss(e) {
			return nil, notFound("persistentvolumeclaims", n)
		}
	}
	return c.PersistentVolumeClaimInterface.Get(ctx, n, o)
}
func (c cachedPVCs) List(ctx context.Context, o metav1.ListOptions) (*corev1.PersistentVolumeClaimList, error) {
	if c.owner.authoritative(ctx, c.ns) {
		var x corev1.PersistentVolumeClaimList
		if e := c.owner.reader.List(ctx, &x, cacheListOptions(o, c.ns)...); e == nil {
			if len(x.Items) == 0 && c.hasClaimTemplates(ctx) {
				return c.PersistentVolumeClaimInterface.List(ctx, o)
			}
			return &x, nil
		}
	}
	return c.PersistentVolumeClaimInterface.List(ctx, o)
}
func (c cachedPVCs) hasClaimTemplates(ctx context.Context) bool {
	var l appsv1.StatefulSetList
	if c.owner.reader.List(ctx, &l, client.InNamespace(c.ns)) != nil {
		return false
	}
	for _, s := range l.Items {
		if len(s.Spec.VolumeClaimTemplates) > 0 {
			return true
		}
	}
	return false
}

type cachedNamespaces struct {
	coretyped.NamespaceInterface
	owner *CachedLiveStateReader
}

func (c cachedNamespaces) Get(ctx context.Context, n string, o metav1.GetOptions) (*corev1.Namespace, error) {
	if c.owner.authoritative(ctx, n) {
		var x corev1.Namespace
		if e := c.owner.reader.Get(ctx, client.ObjectKey{Name: n}, &x); e == nil {
			return &x, nil
		} else if cacheMiss(e) {
			return nil, notFound("namespaces", n)
		}
	}
	return c.NamespaceInterface.Get(ctx, n, o)
}
func (c cachedNamespaces) List(ctx context.Context, o metav1.ListOptions) (*corev1.NamespaceList, error) {
	if c.owner.synced.Load() {
		var x corev1.NamespaceList
		if e := c.owner.reader.List(ctx, &x, cacheListOptions(o, "")...); e == nil {
			return &x, nil
		}
	}
	return c.NamespaceInterface.List(ctx, o)
}

type cachedSecrets struct {
	coretyped.SecretInterface
	owner *CachedLiveStateReader
	ns    string
}

func (c cachedSecrets) Get(ctx context.Context, n string, o metav1.GetOptions) (*corev1.Secret, error) {
	if c.owner.authoritative(ctx, c.ns) {
		var x metav1.PartialObjectMetadata
		x.SetGroupVersionKind(schema.GroupVersionKind{Version: "v1", Kind: "Secret"})
		if e := c.owner.reader.Get(ctx, client.ObjectKey{Namespace: c.ns, Name: n}, &x); e == nil {
			return &corev1.Secret{ObjectMeta: x.ObjectMeta}, nil
		} else if cacheMiss(e) {
			return nil, notFound("secrets", n)
		}
	}
	return c.SecretInterface.Get(ctx, n, o)
}

type cachedConfigMaps struct {
	coretyped.ConfigMapInterface
	owner *CachedLiveStateReader
	ns    string
}

func (c cachedConfigMaps) Get(ctx context.Context, n string, o metav1.GetOptions) (*corev1.ConfigMap, error) {
	if c.owner.authoritative(ctx, c.ns) {
		var x metav1.PartialObjectMetadata
		x.SetGroupVersionKind(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"})
		if e := c.owner.reader.Get(ctx, client.ObjectKey{Namespace: c.ns, Name: n}, &x); e == nil {
			return &corev1.ConfigMap{ObjectMeta: x.ObjectMeta}, nil
		} else if cacheMiss(e) {
			return nil, notFound("configmaps", n)
		}
	}
	return c.ConfigMapInterface.Get(ctx, n, o)
}

type cachedApps struct {
	appstyped.AppsV1Interface
	owner *CachedLiveStateReader
}

func (c cachedApps) StatefulSets(ns string) appstyped.StatefulSetInterface {
	return cachedStatefulSets{StatefulSetInterface: c.AppsV1Interface.StatefulSets(ns), owner: c.owner, ns: ns}
}
func (c cachedApps) Deployments(ns string) appstyped.DeploymentInterface {
	return cachedDeployments{DeploymentInterface: c.AppsV1Interface.Deployments(ns), owner: c.owner, ns: ns}
}

type cachedStatefulSets struct {
	appstyped.StatefulSetInterface
	owner *CachedLiveStateReader
	ns    string
}

func (c cachedStatefulSets) Get(ctx context.Context, n string, o metav1.GetOptions) (*appsv1.StatefulSet, error) {
	if c.owner.authoritative(ctx, c.ns) {
		var x appsv1.StatefulSet
		if e := c.owner.reader.Get(ctx, client.ObjectKey{Namespace: c.ns, Name: n}, &x); e == nil {
			return &x, nil
		} else if cacheMiss(e) {
			return nil, notFound("statefulsets", n)
		}
	}
	return c.StatefulSetInterface.Get(ctx, n, o)
}
func (c cachedStatefulSets) List(ctx context.Context, o metav1.ListOptions) (*appsv1.StatefulSetList, error) {
	if c.owner.authoritative(ctx, c.ns) {
		var x appsv1.StatefulSetList
		if e := c.owner.reader.List(ctx, &x, cacheListOptions(o, c.ns)...); e == nil {
			return &x, nil
		}
	}
	return c.StatefulSetInterface.List(ctx, o)
}

type cachedDeployments struct {
	appstyped.DeploymentInterface
	owner *CachedLiveStateReader
	ns    string
}

func (c cachedDeployments) Get(ctx context.Context, n string, o metav1.GetOptions) (*appsv1.Deployment, error) {
	if c.owner.authoritative(ctx, c.ns) {
		var x appsv1.Deployment
		if e := c.owner.reader.Get(ctx, client.ObjectKey{Namespace: c.ns, Name: n}, &x); e == nil {
			return &x, nil
		} else if cacheMiss(e) {
			return nil, notFound("deployments", n)
		}
	}
	return c.DeploymentInterface.Get(ctx, n, o)
}
func (c cachedDeployments) List(ctx context.Context, o metav1.ListOptions) (*appsv1.DeploymentList, error) {
	if c.owner.authoritative(ctx, c.ns) {
		var x appsv1.DeploymentList
		if e := c.owner.reader.List(ctx, &x, cacheListOptions(o, c.ns)...); e == nil {
			return &x, nil
		}
	}
	return c.DeploymentInterface.List(ctx, o)
}

type cachedBatch struct {
	batchtyped.BatchV1Interface
	owner *CachedLiveStateReader
}

func (c cachedBatch) Jobs(ns string) batchtyped.JobInterface {
	return cachedJobs{JobInterface: c.BatchV1Interface.Jobs(ns), owner: c.owner, ns: ns}
}

type cachedJobs struct {
	batchtyped.JobInterface
	owner *CachedLiveStateReader
	ns    string
}

func (c cachedJobs) Get(ctx context.Context, n string, o metav1.GetOptions) (*batchv1.Job, error) {
	if c.owner.authoritative(ctx, c.ns) {
		var x batchv1.Job
		if e := c.owner.reader.Get(ctx, client.ObjectKey{Namespace: c.ns, Name: n}, &x); e == nil {
			return &x, nil
		} else if cacheMiss(e) {
			return nil, notFound("jobs", n)
		}
	}
	return c.JobInterface.Get(ctx, n, o)
}
func (c cachedJobs) List(ctx context.Context, o metav1.ListOptions) (*batchv1.JobList, error) {
	if c.owner.authoritative(ctx, c.ns) {
		var x batchv1.JobList
		if e := c.owner.reader.List(ctx, &x, cacheListOptions(o, c.ns)...); e == nil {
			return &x, nil
		}
	}
	return c.JobInterface.List(ctx, o)
}

// NewLiveStateCache configures the separate, selector-limited informer cache.
func NewLiveStateCache(cfg *rest.Config) (cache.Cache, error) {
	partialSecret := &metav1.PartialObjectMetadata{}
	partialSecret.SetGroupVersionKind(schema.GroupVersionKind{Version: "v1", Kind: "Secret"})
	partialConfig := &metav1.PartialObjectMetadata{}
	partialConfig.SetGroupVersionKind(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"})
	return cache.New(cfg, cache.Options{ByObject: map[client.Object]cache.ByObject{
		&corev1.Pod{}: {Label: instanceSelector()}, &corev1.PersistentVolumeClaim{}: {Label: instanceSelector()}, &corev1.Namespace{}: {Label: instanceSelector()},
		&appsv1.StatefulSet{}: {Label: instanceSelector()}, &batchv1.Job{}: {Label: instanceSelector()}, &appsv1.Deployment{}: {Label: instanceSelector()},
		partialSecret: {Label: instanceSelector()}, partialConfig: {Label: instanceSelector()},
	}})
}

func instanceSelector() labels.Selector {
	req, _ := labels.NewRequirement("agenthive.io/instance-id", selection.Exists, nil)
	return labels.NewSelector().Add(*req)
}
