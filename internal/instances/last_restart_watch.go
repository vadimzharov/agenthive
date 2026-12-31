package instances

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	toolscache "k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// maxRestartWriteRetries bounds the retries of one event, so a status that
// can't be written doesn't stay in the queue forever.
const maxRestartWriteRetries = 10

// podKey identifies the pod an event is about. Events are kept per pod, not
// per instance: a capability's pod carries the same instance label, and its
// event must not replace the agent pod's.
type podKey struct {
	instanceID, namespace, name string
}

// LastRestartRecorder consumes the existing instance-labeled pod informer.
// Event callbacks only classify and queue; the worker checks ownership and
// writes monotonic status updates through Store.UpdateStatus.
type LastRestartRecorder struct {
	store   *Store
	queue   workqueue.TypedRateLimitingInterface[podKey]
	mu      sync.Mutex
	pending map[podKey]*LastRestart
}

func NewLastRestartRecorder(store *Store) *LastRestartRecorder {
	return &LastRestartRecorder{
		store: store, queue: workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[podKey]()),
		pending: make(map[podKey]*LastRestart),
	}
}

// HandlePodEvent accepts pod add/update/delete events, including informer
// tombstones, and queues the newest restart candidate of the pod.
func (r *LastRestartRecorder) HandlePodEvent(obj any) {
	pod, ok := podFromEvent(obj)
	if !ok {
		return
	}
	id := pod.Labels[instanceIDLabel]
	if id == "" {
		return
	}
	restart := lastRestartFromPod(pod)
	if restart == nil {
		return
	}
	key := podKey{instanceID: id, namespace: pod.Namespace, name: pod.Name}
	r.keepNewest(key, restart)
	r.queue.Add(key)
}

func (r *LastRestartRecorder) keepNewest(key podKey, restart *LastRestart) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if current, ok := r.pending[key]; !ok || restart.At.After(current.At) {
		r.pending[key] = restart
	}
}

func podFromEvent(obj any) (*corev1.Pod, bool) {
	if pod, ok := obj.(*corev1.Pod); ok {
		return pod, true
	}
	if tombstone, ok := obj.(toolscache.DeletedFinalStateUnknown); ok {
		pod, ok := tombstone.Obj.(*corev1.Pod)
		return pod, ok
	}
	if tombstone, ok := obj.(*toolscache.DeletedFinalStateUnknown); ok && tombstone != nil {
		pod, ok := tombstone.Obj.(*corev1.Pod)
		return pod, ok
	}
	return nil, false
}

// Run writes queued candidates until ctx is cancelled.
func (r *LastRestartRecorder) Run(ctx context.Context) {
	defer r.queue.ShutDown()
	go func() {
		<-ctx.Done()
		r.queue.ShutDown()
	}()
	for {
		key, shutdown := r.queue.Get()
		if shutdown {
			return
		}
		r.processNext(ctx, key)
	}
}

// processNext handles one queued pod. A failed write is retried: a replaced
// pod sends no further event, so the reason would be lost otherwise.
func (r *LastRestartRecorder) processNext(ctx context.Context, key podKey) {
	defer r.queue.Done(key)
	r.mu.Lock()
	restart, ok := r.pending[key]
	delete(r.pending, key)
	r.mu.Unlock()
	if !ok {
		return
	}
	err := r.record(ctx, key, restart)
	if err == nil {
		r.queue.Forget(key)
		return
	}
	if ctx.Err() != nil {
		return
	}
	if r.queue.NumRequeues(key) >= maxRestartWriteRetries {
		log.Printf("recording last restart for instance %s: giving up: %v", key.instanceID, err)
		r.queue.Forget(key)
		return
	}
	r.keepNewest(key, restart)
	r.queue.AddRateLimited(key)
}

// record writes restart to the instance's status if the pod is the instance's
// own workload pod and the event is newer than the stored one.
func (r *LastRestartRecorder) record(ctx context.Context, key podKey, restart *LastRestart) error {
	cr, err := r.store.GetCR(ctx, key.instanceID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	spec := crToSpec(cr)
	// The namespace check matters: the instance label alone is no proof, any
	// pod in the cluster can carry it.
	if spec.Mode == "task" || key.namespace != spec.Namespace || key.name != spec.podName() {
		return nil
	}
	err = r.store.UpdateStatus(ctx, key.instanceID, func(status *v1alpha1.AgentInstanceStatus) {
		if restart.At.After(lastRestartFromStatus(status.LastRestart)) {
			status.LastRestart = lastRestartToCR(restart)
		}
	})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func lastRestartFromStatus(status *v1alpha1.LastRestart) time.Time {
	if status == nil {
		return time.Time{}
	}
	return status.At.Time
}

// NewLastRestartRecorder creates the leader-only status writer for this
// provisioner's instance store.
func (p *Provisioner) NewLastRestartRecorder() *LastRestartRecorder {
	return NewLastRestartRecorder(p.store)
}
