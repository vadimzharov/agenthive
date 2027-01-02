package egressproxyclient

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

func TestProxyWorkersAreIndependentAndSkipUnchangedSnapshots(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var slowCalls, fastCalls atomic.Int32
	slowUpdates, fastUpdates := make(chan proxyUpdate, 1), make(chan proxyUpdate, 1)
	go runProxyWorker(ctx, "slow", slowUpdates, logger, func(ctx context.Context, _ proxyUpdate) error {
		if slowCalls.Add(1) == 1 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
		return nil
	})
	go runProxyWorker(ctx, "fast", fastUpdates, logger, func(context.Context, proxyUpdate) error {
		fastCalls.Add(1)
		return nil
	})
	request := proxyUpdate{snapshot: egressproxyapi.Snapshot{Agents: []egressproxyapi.Agent{}}}
	slowUpdates <- request
	fastUpdates <- request
	waitFor(t, func() bool { return fastCalls.Load() == 1 })
	newer := proxyUpdate{snapshot: egressproxyapi.Snapshot{Agents: []egressproxyapi.Agent{{IP: netip.MustParseAddr("192.0.2.2"), AgentID: "new", Part: egressproxyapi.PartAgent}}}}
	slowUpdates <- newer
	waitFor(t, func() bool { return slowCalls.Load() == 2 })
	fastUpdates <- request
	time.Sleep(30 * time.Millisecond)
	if got := fastCalls.Load(); got != 1 {
		t.Fatalf("unchanged snapshot was sent %d times", got)
	}
	if slowCalls.Load() != 2 {
		t.Fatalf("slow worker did not move to its newest snapshot: %d", slowCalls.Load())
	}
}

func TestUnchangedSnapshotsDoNotCancelRunningSend(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var started, finished atomic.Int32
	updates := make(chan proxyUpdate, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go runProxyWorker(ctx, "p", updates, logger, func(ctx context.Context, _ proxyUpdate) error {
		started.Add(1)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
			finished.Add(1)
			return nil
		}
	})
	same := proxyUpdate{snapshot: egressproxyapi.Snapshot{Agents: []egressproxyapi.Agent{{IP: netip.MustParseAddr("192.0.2.1"), AgentID: "a", Part: egressproxyapi.PartAgent}}}}
	for i := 0; i < 15; i++ {
		updates <- same
		time.Sleep(200 * time.Millisecond)
	}
	if finished.Load() == 0 {
		t.Fatalf("started %d sends in 3 s, none finished", started.Load())
	}
}

func TestPublishRemovesDeletedProxyWorker(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-egress-proxy", Namespace: "agenthive"}, Data: map[string][]byte{"ca.crt": []byte("ca"), "secret": []byte("token")}})
	ctx, cancel := context.WithCancel(context.Background())
	worker := &proxyWorker{ip: netip.MustParseAddr("192.0.2.12"), cancel: cancel, update: make(chan proxyUpdate, 1)}
	workers := map[string]*proxyWorker{"gone": worker}
	r := Runnable{Kubernetes: client, Namespace: "agenthive", Domain: "cluster.local", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := r.publish(ctx, workers, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if len(workers) != 0 {
		t.Fatalf("deleted proxy worker remains: %#v", workers)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("deleted proxy worker was not cancelled")
	}
}

func TestPublishRecreatesWorkerAfterContainerRestart(t *testing.T) {
	proxyPod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "proxy", Namespace: "agenthive", UID: types.UID("proxy-uid"), Labels: map[string]string{"app": egressproxyapi.Name}}, Status: corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "192.0.2.13"}}, ContainerStatuses: []corev1.ContainerStatus{{RestartCount: 0}}}}
	client := fake.NewSimpleClientset(proxyPod, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-egress-proxy", Namespace: "agenthive"}, Data: map[string][]byte{"ca.crt": []byte("ca"), "secret": []byte("token")}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := Runnable{Kubernetes: client, Namespace: "agenthive", Domain: "cluster.local", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	workers := map[string]*proxyWorker{}
	if err := r.publish(ctx, workers, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	first := workers["proxy"]
	updated := proxyPod.DeepCopy()
	updated.Status.ContainerStatuses[0].RestartCount = 1
	if err := client.CoreV1().Pods("agenthive").Delete(ctx, "proxy", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Pods("agenthive").Create(ctx, updated, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := r.publish(ctx, workers, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if workers["proxy"] == first || workers["proxy"].restartCount != 1 {
		t.Fatal("proxy container restart did not create a fresh worker")
	}
	for _, worker := range workers {
		worker.cancel()
	}
}

func TestProxyWorkerRetriesAfterFailure(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	updates := make(chan proxyUpdate, 1)
	var calls atomic.Int32
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runProxyWorker(ctx, "proxy", updates, logger, func(context.Context, proxyUpdate) error {
		if calls.Add(1) == 1 {
			return errors.New("temporary failure")
		}
		close(done)
		return nil
	})
	updates <- proxyUpdate{snapshot: egressproxyapi.Snapshot{Agents: []egressproxyapi.Agent{}}}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("proxy worker did not retry its failed update")
	}
}

func waitFor(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition did not become true")
}

// Sending fails because the secret was renewed. The list stays the same, so
// the retry must use the credentials of the newest update, after the wait.
func TestProxyWorkerRetriesWithRenewedCredentials(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := make(chan proxyUpdate, 1)
	var attempts atomic.Int32
	accepted := make(chan struct{})
	go runProxyWorker(ctx, "proxy-a", updates, slog.New(slog.NewTextHandler(io.Discard, nil)), func(_ context.Context, update proxyUpdate) error {
		attempts.Add(1)
		if string(update.secret) != "new" {
			return errors.New("401")
		}
		close(accepted)
		return nil
	})
	updates <- proxyUpdate{secret: []byte("old")}
	waitFor(t, func() bool { return attempts.Load() == 1 })
	for range 5 {
		updates <- proxyUpdate{secret: []byte("new")}
	}
	select {
	case <-accepted:
	case <-time.After(3 * time.Second):
		t.Fatal("the renewed secret was never used")
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2: unchanged updates must not skip the wait", got)
	}
}
