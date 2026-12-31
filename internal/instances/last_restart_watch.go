package instances

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	toolscache "k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// maxRestartWriteRetries bounds the retries of one event, so a status that
// can't be written doesn't stay in the queue forever.
const maxRestartWriteRetries = 10

// The kubelet writes the eviction event and the pod's final status separately,
// so the event can arrive a moment after the pod has ended.
const (
	evictionEventLookups = 3
	evictionEventDelay   = 2 * time.Second
)

// podKey identifies the pod an event is about. Events are kept per pod, not
// per instance: a capability's pod carries the same instance label, and its
// event must not replace the agent pod's.
type podKey struct {
	instanceID, namespace, name string
}

// restartEvent is one observed end of a pod or its agent container.
type restartEvent struct {
	restart *LastRestart
	podUID  types.UID
	// podEnded: the whole pod reached a final phase. The pods of a
	// StatefulSet restart their containers in place, so this only happens
	// when Kubernetes ended the pod.
	podEnded bool
	lookups  int
}

// LastRestartRecorder consumes the existing instance-labeled pod informer.
// Event callbacks only classify and queue; the worker checks ownership and
// writes monotonic status updates through Store.UpdateStatus.
type LastRestartRecorder struct {
	store   *Store
	queue   workqueue.TypedRateLimitingInterface[podKey]
	mu      sync.Mutex
	pending map[podKey]restartEvent
	// eventDelay is evictionEventDelay; tests shorten it.
	eventDelay time.Duration
}

func NewLastRestartRecorder(store *Store) *LastRestartRecorder {
	return &LastRestartRecorder{
		store: store, queue: workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[podKey]()),
		pending: make(map[podKey]restartEvent), eventDelay: evictionEventDelay,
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
	r.keepNewest(key, restartEvent{
		restart: restart, podUID: pod.UID,
		podEnded: pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed,
	})
	r.queue.Add(key)
}

func (r *LastRestartRecorder) keepNewest(key podKey, event restartEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if current, ok := r.pending[key]; !ok || !event.restart.At.Before(current.restart.At) {
		r.pending[key] = event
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
	event, ok := r.pending[key]
	delete(r.pending, key)
	r.mu.Unlock()
	if !ok {
		return
	}
	err := r.record(ctx, key, event)
	if errors.Is(err, errNoEvictionEvent) {
		event.lookups++
		r.requeue(key, event)
		r.queue.AddAfter(key, r.eventDelay)
		return
	}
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
	r.requeue(key, event)
	r.queue.AddRateLimited(key)
}

// requeue puts an event back unless a later one of the same pod is waiting.
func (r *LastRestartRecorder) requeue(key podKey, event restartEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if current, ok := r.pending[key]; !ok || event.restart.At.After(current.restart.At) {
		r.pending[key] = event
	}
}

// errNoEvictionEvent means a pod has ended and its eviction event may still
// be on its way.
var errNoEvictionEvent = errors.New("no eviction event yet")

// record writes restart to the instance's status if the pod is the instance's
// own workload pod and the event is newer than the stored one.
func (r *LastRestartRecorder) record(ctx context.Context, key podKey, event restartEvent) error {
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
	restart := event.restart
	if !replacesLastRestart(cr.Status.LastRestart, restart) && !(event.podEnded && sameUnexplainedEnd(cr.Status.LastRestart, restart)) {
		return nil
	}
	if event.podEnded && restart.Reason != RestartReasonEvicted {
		message, found, err := r.evictionMessage(ctx, key, event.podUID)
		switch {
		case err != nil:
			return err
		case found:
			restart = &LastRestart{Reason: RestartReasonEvicted, Message: evictionRestartMessage(message), At: restart.At}
		case event.lookups < evictionEventLookups:
			return errNoEvictionEvent
		}
	}
	err = r.store.UpdateStatus(ctx, key.instanceID, func(status *v1alpha1.AgentInstanceStatus) {
		if replacesLastRestart(status.LastRestart, restart) {
			status.LastRestart = lastRestartToCR(restart)
		}
	})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// evictionMessage returns the text of the pod's Evicted event. The pod itself
// doesn't always say that it was evicted: when the agent exits cleanly on the
// kubelet's signal, the pod ends as Succeeded without a reason.
func (r *LastRestartRecorder) evictionMessage(ctx context.Context, key podKey, uid types.UID) (string, bool, error) {
	events, err := r.store.client.CoreV1().Events(key.namespace).List(ctx, metav1.ListOptions{
		FieldSelector: "reason=Evicted,involvedObject.uid=" + string(uid),
	})
	if err != nil {
		return "", false, err
	}
	for _, event := range events.Items {
		if event.Reason == "Evicted" && event.InvolvedObject.UID == uid {
			return event.Message, true, nil
		}
	}
	return "", false, nil
}

// replacesLastRestart reports whether restart is newer than the stored one, or
// explains the same end better: the container's end can be seen before the
// pod's eviction.
func replacesLastRestart(stored *v1alpha1.LastRestart, restart *LastRestart) bool {
	return stored == nil || restart.At.After(stored.At.Time) ||
		restart.Reason == RestartReasonEvicted && sameUnexplainedEnd(stored, restart)
}

// sameUnexplainedEnd reports whether stored is about the same end as restart
// and isn't known to be an eviction.
func sameUnexplainedEnd(stored *v1alpha1.LastRestart, restart *LastRestart) bool {
	return stored != nil && string(stored.Reason) != RestartReasonEvicted && restart.At.Equal(stored.At.Time)
}

// NewLastRestartRecorder creates the leader-only status writer for this
// provisioner's instance store.
func (p *Provisioner) NewLastRestartRecorder() *LastRestartRecorder {
	return NewLastRestartRecorder(p.store)
}
