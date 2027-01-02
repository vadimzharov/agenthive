package egressproxyclient

import (
	"context"
	"encoding/json"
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

// Runnable publishes complete snapshots to every proxy pod.
type Runnable struct {
	Kubernetes kubernetes.Interface
	Namespace  string
	Domain     string
	Logger     *slog.Logger
}

// NeedLeaderElection returns false: a new proxy pod serves nobody until it has
// a list, and after a crash the leader lock takes a minute to expire. The list
// only repeats what the cluster says, so a second sender does no harm.
func (Runnable) NeedLeaderElection() bool { return false }

type proxyUpdate struct {
	snapshot egressproxyapi.Snapshot
	ca       []byte
	secret   []byte
	force    bool
}

type proxyWorker struct {
	ip           netip.Addr
	uid          string
	restartCount int32
	cancel       context.CancelFunc
	update       chan proxyUpdate
}

func (r Runnable) Start(ctx context.Context) error {
	if r.Logger == nil {
		r.Logger = slog.Default()
	}
	updates := make(chan struct{}, 1)
	runErr := make(chan error, 1)
	var stateMu sync.Mutex
	var snapshotPods []*corev1.Pod
	var namespaceLabels map[string]map[string]string
	go func() {
		runErr <- egressproxyagents.Run(ctx, r.Kubernetes, r.Logger, func(pods []*corev1.Pod, labels map[string]map[string]string) {
			stateMu.Lock()
			snapshotPods, namespaceLabels = pods, labels
			stateMu.Unlock()
			select {
			case updates <- struct{}{}:
			default:
			}
		})
	}()
	workers := map[string]*proxyWorker{}
	defer func() {
		for _, worker := range workers {
			worker.cancel()
		}
	}()
	periodic := time.NewTicker(60 * time.Second)
	defer periodic.Stop()
	ready := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-runErr:
			if err != nil {
				return fmt.Errorf("run egress proxy agent informer: %w", err)
			}
			return nil
		case <-updates:
			stateMu.Lock()
			pods, labels := snapshotPods, namespaceLabels
			stateMu.Unlock()
			if err := r.publish(ctx, workers, pods, labels, false); err != nil {
				r.Logger.Error("publish egress proxy snapshot", "error", err)
			}
			ready = true
		case <-periodic.C:
			if ready {
				stateMu.Lock()
				pods, labels := snapshotPods, namespaceLabels
				stateMu.Unlock()
				if err := r.publish(ctx, workers, pods, labels, true); err != nil {
					r.Logger.Error("publish periodic egress proxy snapshot", "error", err)
				}
			}
		}
	}
}

func (r Runnable) publish(ctx context.Context, workers map[string]*proxyWorker, pods []*corev1.Pod, labels map[string]map[string]string, force bool) error {
	snapshot := egressproxyagents.SnapshotFromPods(pods, labels, r.Logger)
	secret, err := r.Kubernetes.CoreV1().Secrets(r.Namespace).Get(ctx, agenthivetls.EgressProxySecretName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read proxy credentials: %w", err)
	}
	proxyPods, err := r.Kubernetes.CoreV1().Pods(r.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "app=" + egressproxyapi.Name})
	if err != nil {
		return fmt.Errorf("list proxy pods: %w", err)
	}
	type identity struct {
		ip           netip.Addr
		uid          string
		restartCount int32
	}
	present := make(map[string]identity, len(proxyPods.Items))
	for i := range proxyPods.Items {
		pod := &proxyPods.Items[i]
		if pod.DeletionTimestamp != nil || len(pod.Status.PodIPs) == 0 {
			continue
		}
		ip, parseErr := netip.ParseAddr(pod.Status.PodIPs[0].IP)
		if parseErr == nil {
			restarts := int32(0)
			for _, status := range pod.Status.InitContainerStatuses {
				restarts += status.RestartCount
			}
			for _, status := range pod.Status.ContainerStatuses {
				restarts += status.RestartCount
			}
			present[pod.Name] = identity{ip: ip.Unmap(), uid: string(pod.UID), restartCount: restarts}
		}
	}
	for name, worker := range workers {
		if current, ok := present[name]; !ok || current.ip != worker.ip || current.uid != worker.uid || current.restartCount != worker.restartCount {
			worker.cancel()
			delete(workers, name)
		}
	}
	request := proxyUpdate{snapshot: snapshot, ca: append([]byte(nil), secret.Data["ca.crt"]...), secret: append([]byte(nil), secret.Data["secret"]...), force: force}
	for name, current := range present {
		worker := workers[name]
		if worker == nil {
			workerCtx, cancel := context.WithCancel(ctx)
			worker = &proxyWorker{ip: current.ip, uid: current.uid, restartCount: current.restartCount, cancel: cancel, update: make(chan proxyUpdate, 1)}
			workers[name] = worker
			service := egressproxyapi.Name + "." + r.Namespace + ".svc." + r.Domain
			go runProxyWorker(workerCtx, name, worker.update, r.Logger, func(sendCtx context.Context, update proxyUpdate) error {
				return Send(sendCtx, current.ip, service, update.ca, update.secret, update.snapshot)
			})
		}
		select {
		case worker.update <- request:
		default:
			select {
			case <-worker.update:
			default:
			}
			worker.update <- request
		}
	}
	return nil
}

func runProxyWorker(ctx context.Context, name string, updates <-chan proxyUpdate, logger *slog.Logger, send func(context.Context, proxyUpdate) error) {
	var last string
	loggedFailure := false
	for {
		select {
		case <-ctx.Done():
			return
		case request := <-updates:
			encoded, _ := json.Marshal(request.snapshot)
			key := string(encoded)
			if key == last && !request.force {
				continue
			}
			delay := time.Second
			for {
				sendCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
				err := send(sendCtx, request)
				cancel()
				if err == nil {
					last = key
					loggedFailure = false
					break
				}
				if !loggedFailure {
					logger.Error("failed to update egress proxy agent snapshot", "pod", name, "error", err)
					loggedFailure = true
				}
				// A new list is sent right away. An update with the same list only
				// replaces the credentials, and the wait goes on.
				timer := time.NewTimer(delay)
				waiting := true
				for waiting {
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case request = <-updates:
						encoded, _ = json.Marshal(request.snapshot)
						if string(encoded) != key {
							timer.Stop()
							key = string(encoded)
							delay = time.Second
							waiting = false
						}
					case <-timer.C:
						delay = min(2*delay, 10*time.Second)
						waiting = false
					}
				}
			}
		}
	}
}
