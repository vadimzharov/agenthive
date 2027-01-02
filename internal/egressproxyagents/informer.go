package egressproxyagents

import (
	"context"
	"log/slog"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

func labelsEverything() labels.Selector { return labels.Everything() }

// Run watches namespaces and pods, retaining only fields needed to build a
// snapshot. onSnapshot is called after the initial sync and on every change.
func Run(ctx context.Context, client kubernetes.Interface, logger *slog.Logger, onSnapshot func([]*corev1.Pod, map[string]map[string]string)) error {
	factory := informers.NewSharedInformerFactory(client, 0)
	pods := factory.Core().V1().Pods()
	namespaces := factory.Core().V1().Namespaces()
	if err := pods.Informer().SetTransform(transformPod); err != nil {
		return err
	}
	if err := namespaces.Informer().SetTransform(transformNamespace); err != nil {
		return err
	}
	changes := make(chan struct{}, 1)
	refresh := func() {
		select {
		case changes <- struct{}{}:
		default:
		}
	}
	publish := func() {
		podList, err := pods.Lister().List(labelsEverything())
		if err != nil {
			logger.Error("list egress proxy agent pods", "error", err)
			return
		}
		nsList, err := namespaces.Lister().List(labelsEverything())
		if err != nil {
			logger.Error("list egress proxy agent namespaces", "error", err)
			return
		}
		labels := make(map[string]map[string]string, len(nsList))
		for _, ns := range nsList {
			labels[ns.Name] = ns.Labels
		}
		onSnapshot(podList, labels)
	}
	_, _ = pods.Informer().AddEventHandler(cache.ResourceEventHandlerFuncs{AddFunc: func(any) { refresh() }, UpdateFunc: func(any, any) { refresh() }, DeleteFunc: func(any) { refresh() }})
	_, _ = namespaces.Informer().AddEventHandler(cache.ResourceEventHandlerFuncs{AddFunc: func(any) { refresh() }, UpdateFunc: func(any, any) { refresh() }, DeleteFunc: func(any) { refresh() }})
	factory.Start(ctx.Done())
	if !cache.WaitForCacheSync(ctx.Done(), pods.Informer().HasSynced, namespaces.Informer().HasSynced) {
		return ctx.Err()
	}
	publish()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-changes:
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			for {
				select {
				case <-changes:
				default:
					publish()
					goto next
				}
			}
		next:
		}
	}
}

func transformPod(obj interface{}) (interface{}, error) {
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return obj, nil
	}
	copy := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: pod.Namespace, Name: pod.Name, Labels: pod.Labels, DeletionTimestamp: pod.DeletionTimestamp}, Spec: corev1.PodSpec{HostNetwork: pod.Spec.HostNetwork}, Status: corev1.PodStatus{Phase: pod.Status.Phase, PodIPs: pod.Status.PodIPs}}
	return copy, nil
}

func transformNamespace(obj interface{}) (interface{}, error) {
	ns, ok := obj.(*corev1.Namespace)
	if !ok {
		return obj, nil
	}
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns.Name, Labels: ns.Labels}}, nil
}
