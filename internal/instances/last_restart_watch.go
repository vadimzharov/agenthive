package instances

import (
	"context"
	"log"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	toolscache "k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

type restartEvent struct {
	pod     *corev1.Pod
	restart *LastRestart
}

// LastRestartRecorder consumes the existing instance-labeled pod informer.
// Event callbacks only classify and queue; the worker checks ownership and
// writes monotonic status updates through Store.UpdateStatus.
type LastRestartRecorder struct {
	store   *Store
	queue   workqueue.TypedRateLimitingInterface[string]
	mu      sync.Mutex
	pending map[string]restartEvent
}

func NewLastRestartRecorder(store *Store) *LastRestartRecorder {
	return &LastRestartRecorder{
		store: store, queue: workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]()),
		pending: make(map[string]restartEvent),
	}
}

// HandlePodEvent accepts pod add/update/delete events, including informer
// tombstones, and queues the newest restart candidate for the instance.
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
	r.mu.Lock()
	if current, ok := r.pending[id]; !ok || restart.At.After(current.restart.At) {
		r.pending[id] = restartEvent{pod: pod.DeepCopy(), restart: restart}
	}
	r.mu.Unlock()
	r.queue.Add(id)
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
		id, shutdown := r.queue.Get()
		if shutdown {
			return
		}
		r.process(ctx, id)
		r.queue.Done(id)
	}
}

func (r *LastRestartRecorder) process(ctx context.Context, id string) {
	r.mu.Lock()
	event, ok := r.pending[id]
	delete(r.pending, id)
	r.mu.Unlock()
	if !ok || ctx.Err() != nil {
		return
	}
	spec, err := r.store.GetByID(ctx, id)
	if err != nil || spec.Mode == "task" || event.pod.Name != spec.podName() {
		return
	}
	if err := r.store.UpdateStatus(ctx, id, func(status *v1alpha1.AgentInstanceStatus) {
		current := lastRestartFromStatus(status.LastRestart)
		if event.restart.At.After(current) {
			status.LastRestart = lastRestartToCR(event.restart)
		}
	}); err != nil {
		log.Printf("recording last restart for instance %s: %v", id, err)
	}
}

func lastRestartFromStatus(status *v1alpha1.LastRestart) time.Time {
	if status == nil {
		return time.Time{}
	}
	return status.At.Time
}

// ObservePodEvent is a small test seam that runs one queued event using a
// supplied context; production uses Run for the long-lived worker.
func (r *LastRestartRecorder) ObservePodEvent(ctx context.Context, obj any) {
	r.HandlePodEvent(obj)
	for {
		id, shutdown := r.queue.Get()
		if shutdown {
			return
		}
		r.process(ctx, id)
		r.queue.Done(id)
		return
	}
}

// NewLastRestartRecorder creates the leader-only status writer for this
// provisioner's instance store.
func (p *Provisioner) NewLastRestartRecorder() *LastRestartRecorder {
	return NewLastRestartRecorder(p.store)
}
