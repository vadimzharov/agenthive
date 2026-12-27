package instances

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// TestMeasureTaskWorkerQueues is opt-in because it deliberately spends about
// 100 ms in every fake pod check. It exercises the real reconciliation methods
// under the controller worker limits without creating cluster resources.
func TestMeasureTaskWorkerQueues(t *testing.T) {
	if os.Getenv("AGENTHIVE_RUN_WORKER_MEASUREMENT") != "1" {
		t.Skip("set AGENTHIVE_RUN_WORKER_MEASUREMENT=1 to run the controller queue measurement")
	}
	for _, count := range []int{25, 50, 100} {
		for _, mode := range []struct {
			name     string
			workers  int
			separate bool
		}{{"origin/main shared pool", 4, false}, {"PR dedicated run pool", agentRunWorkers, true}} {
			t.Run(fmt.Sprintf("%s/agents-%d", mode.name, count), func(t *testing.T) {
				measureTaskWorkerQueue(t, count, mode.workers, mode.separate)
			})
		}
	}
}

type measuringTaskExec struct {
	continuationTaskExec
	mu    sync.Mutex
	state string
}

func (e *measuringTaskExec) Run(ctx context.Context, target ShellTarget, command []string, stdin io.Reader) (string, error) {
	if len(command) == 2 && command[0] == "cat" && strings.HasSuffix(command[1], "/ended-by") {
		return "", nil
	}
	if len(command) > 2 && strings.Contains(command[2], "autoContinue.stopReason") {
		time.Sleep(100 * time.Millisecond)
		e.mu.Lock()
		state := e.state
		e.mu.Unlock()
		return state, nil
	}
	return e.continuationTaskExec.Run(ctx, target, command, stdin)
}

type measuredTaskAgent struct {
	p       *Provisioner
	ctx     context.Context
	id      string
	request reconcile.Request
	exec    *measuringTaskExec
}

func prepareMeasuredTaskAgent(t *testing.T, withTask bool) measuredTaskAgent {
	t.Helper()
	store, ctx, id := runningTaskStore(t)
	cr, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureFinalizer(ctx, cr); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, id, func(status *v1alpha1.AgentInstanceStatus) {
		created := metav1.Now()
		status.CreatedAt = &created
		status.ObservedRequest = cr.Annotations[requestAnnotation]
		status.ObservedGeneration = cr.Generation
	}); err != nil {
		t.Fatal(err)
	}
	spec, err := store.GetByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: spec.podName(), Namespace: spec.Namespace, UID: "measurement-pod"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent"}}}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	if _, err := store.client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	exec := &measuringTaskExec{continuationTaskExec: continuationTaskExec{files: map[string]string{}}, state: "RUN 10 1 1\n"}
	p := &Provisioner{store: store, k8s: store.client, taskExecutor: exec}
	req := reconcile.Request{NamespacedName: types.NamespacedName{Namespace: store.namespace, Name: id}}
	if withTask {
		if _, err := store.CreateTaskRequest(ctx, id, TaskRequest{Instructions: "measure worker queue"}, "local:test"); err != nil {
			t.Fatal(err)
		}
		if _, err := (&agentRunReconciler{p: p}).Reconcile(ctx, req); err != nil {
			t.Fatalf("start measured task: %v", err)
		}
	}
	return measuredTaskAgent{p: p, ctx: ctx, id: id, request: req, exec: exec}
}

func measureTaskWorkerQueue(t *testing.T, count, workers int, separate bool) {
	t.Helper()
	agents := make([]measuredTaskAgent, count)
	for i := range agents {
		agents[i] = prepareMeasuredTaskAgent(t, true)
		agents[i].exec.mu.Lock()
		agents[i].exec.state = "EXIT 0\n"
		agents[i].exec.mu.Unlock()
	}
	editAgent := prepareMeasuredTaskAgent(t, false)

	startedAt := time.Now()
	latencies := make([]time.Duration, count)
	var latMu sync.Mutex
	editStarted := make(chan time.Time, 1)
	editDone := make(chan error, 1)
	jobs := make(chan int, count+1)
	results := make(chan error, count)
	edit := func() {
		editStarted <- time.Now()
		_, err := (&instanceReconciler{p: editAgent.p}).Reconcile(editAgent.ctx, editAgent.request)
		editDone <- err
	}
	runOne := func(i int) error {
		a := agents[i]
		var err error
		if separate {
			_, err = (&agentRunReconciler{p: a.p}).Reconcile(a.ctx, a.request)
		} else {
			cr, getErr := a.p.store.GetCR(a.ctx, a.id)
			if getErr != nil {
				return getErr
			}
			_, _, err = (&instanceReconciler{p: a.p}).reconcileTasks(a.ctx, cr)
		}
		latMu.Lock()
		latencies[i] = time.Since(startedAt)
		latMu.Unlock()
		return err
	}

	var wg sync.WaitGroup
	if separate {
		go edit()
		editAt := <-editStarted
		editWait := editAt.Sub(startedAt)
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for index := range jobs {
					if err := runOne(index); err != nil {
						results <- err
					}
				}
			}()
		}
		for i := range agents {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
		close(results)
		for err := range results {
			t.Error(err)
		}
		if err := <-editDone; err != nil {
			t.Errorf("edit reconcile: %v", err)
		}
		logTaskWorkerMetrics(t, count, latencies, time.Since(startedAt), editWait)
		return
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				if index < 0 {
					edit()
					continue
				}
				if err := runOne(index); err != nil {
					results <- err
				}
			}
		}()
	}
	for i := range agents {
		jobs <- i
	}
	jobs <- -1
	close(jobs)
	editAt := <-editStarted
	editWait := editAt.Sub(startedAt)
	wg.Wait()
	close(results)
	for err := range results {
		t.Error(err)
	}
	if err := <-editDone; err != nil {
		t.Errorf("edit reconcile: %v", err)
	}
	logTaskWorkerMetrics(t, count, latencies, time.Since(startedAt), editWait)
}

func logTaskWorkerMetrics(t *testing.T, count int, latencies []time.Duration, elapsed, editWait time.Duration) {
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	median := latencies[len(latencies)/2]
	t.Logf("agents=%d end-latency median=%s worst=%s edit-worker-wait=%s checks/sec=%.1f", count, median, latencies[len(latencies)-1], editWait, float64(count)/elapsed.Seconds())
}
