package egressproxyclient

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"github.com/vadimzharov/agenthive/internal/agenthivetls"
	"github.com/vadimzharov/agenthive/internal/egressproxyagents"
	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Runnable publishes complete snapshots to every proxy pod. Controller
// runtime starts it only on the elected leader.
type Runnable struct {
	Kubernetes kubernetes.Interface
	Namespace  string
	Domain     string
	Logger     *slog.Logger
}

func (Runnable) NeedLeaderElection() bool { return true }

func (r Runnable) Start(ctx context.Context) error {
	if r.Logger == nil {
		r.Logger = slog.Default()
	}
	updates := make(chan struct{}, 1)
	runErr := make(chan error, 1)
	var mu sync.Mutex
	var snapshotPods []*corev1.Pod
	var namespaceLabels map[string]map[string]string
	go func() {
		runErr <- egressproxyagents.Run(ctx, r.Kubernetes, r.Logger, func(pods []*corev1.Pod, labels map[string]map[string]string) {
			mu.Lock()
			snapshotPods, namespaceLabels = pods, labels
			mu.Unlock()
			select {
			case updates <- struct{}{}:
			default:
			}
		})
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	periodic := time.NewTicker(60 * time.Second)
	defer periodic.Stop()
	type retryState struct {
		delay  time.Duration
		next   time.Time
		logged bool
	}
	retries := map[string]retryState{}
	ready := false
	var latestPods []*corev1.Pod
	var latestLabels map[string]map[string]string
	for {
		syncNow := false
		select {
		case <-ctx.Done():
			return nil
		case err := <-runErr:
			if err != nil {
				return fmt.Errorf("run egress proxy agent informer: %w", err)
			}
			return nil
		case <-updates:
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			mu.Lock()
			latestPods, latestLabels = snapshotPods, namespaceLabels
			mu.Unlock()
			ready = true
			syncNow = true
		case <-periodic.C:
			if ready {
				mu.Lock()
				for key, state := range retries {
					state.next = time.Time{}
					retries[key] = state
				}
				mu.Unlock()
				syncNow = true
			}
		case <-ticker.C:
			if !ready {
				continue
			}
			mu.Lock()
			for _, state := range retries {
				if !time.Now().Before(state.next) {
					syncNow = true
					break
				}
			}
			mu.Unlock()
		}
		if !ready || !syncNow {
			continue
		}
		snapshot := egressproxyagents.SnapshotFromPods(latestPods, latestLabels, r.Logger)
		secret, err := r.Kubernetes.CoreV1().Secrets(r.Namespace).Get(ctx, agenthivetls.EgressProxySecretName, metav1.GetOptions{})
		if err != nil {
			r.Logger.Error("read egress proxy credentials for snapshot update", "error", err)
			continue
		}
		pods, err := r.Kubernetes.CoreV1().Pods(r.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "app=" + egressproxyapi.Name})
		if err != nil {
			r.Logger.Error("list egress proxy pods for snapshot update", "error", err)
			continue
		}
		var wg sync.WaitGroup
		for i := range pods.Items {
			pod := &pods.Items[i]
			if pod.DeletionTimestamp != nil || len(pod.Status.PodIPs) == 0 {
				continue
			}
			ip, parseErr := netip.ParseAddr(pod.Status.PodIPs[0].IP)
			if parseErr != nil {
				continue
			}
			key := pod.Name + "/" + ip.String()
			mu.Lock()
			state := retries[key]
			mu.Unlock()
			if time.Now().Before(state.next) {
				continue
			}
			wg.Add(1)
			go func(key string, ip netip.Addr) {
				defer wg.Done()
				serviceName := egressproxyapi.Name + "." + r.Namespace + ".svc." + r.Domain
				sendCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
				defer cancel()
				err := Send(sendCtx, ip, serviceName, secret.Data["ca.crt"], secret.Data["secret"], snapshot)
				mu.Lock()
				defer mu.Unlock()
				state := retries[key]
				if err == nil {
					delete(retries, key)
					return
				}
				if !state.logged {
					r.Logger.Error("failed to update egress proxy agent snapshot", "pod", key, "error", err)
					state.logged = true
				}
				if state.delay == 0 {
					state.delay = time.Second
				} else if state.delay < 10*time.Second {
					state.delay *= 2
					if state.delay > 10*time.Second {
						state.delay = 10 * time.Second
					}
				}
				state.next = time.Now().Add(state.delay)
				retries[key] = state
			}(key, ip)
		}
		wg.Wait()
	}
}
