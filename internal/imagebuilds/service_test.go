package imagebuilds

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func serviceFixture(t *testing.T) (*Service, JobInput) {
	t.Helper()
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: BuildNamespace, Labels: map[string]string{"app.kubernetes.io/managed-by": "agenthive"}}})
	svc := NewService(client, "agenthive")
	in := JobInput{Recipe: Recipe{Name: "recipe", Description: "test", Repository: "tools", Dockerfile: "FROM base", BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin}}, BuildTarget: "registry.example/team", BaseImage: "base:latest", DockerConfigJSON: `{"auths":{"registry.example":{}}}`, Build: BuildRecord{Tag: "recipe-test"}}
	return svc, in
}

func TestServiceStartCreatesObjectsAndRejectsActiveDuplicate(t *testing.T) {
	svc, in := serviceFixture(t)
	first, err := svc.Start(context.Background(), in, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != BuildPending || first.StartedBy != "admin" {
		t.Fatalf("record = %#v", first)
	}
	if _, err = svc.client.BatchV1().Jobs(BuildNamespace).Get(context.Background(), first.JobName, metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.client.CoreV1().ConfigMaps(BuildNamespace).Get(context.Background(), first.JobName+"-dockerfile", metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.client.CoreV1().Secrets(BuildNamespace).Get(context.Background(), first.JobName+"-registry", metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	subIDs, err := svc.client.CoreV1().ConfigMaps(BuildNamespace).Get(context.Background(), BuildSubIDConfigMap, metav1.GetOptions{})
	if err != nil || subIDs.Data["subuid"] != "user:1:999\nuser:1001:64535\n" || subIDs.Data["subgid"] != subIDs.Data["subuid"] {
		t.Fatalf("subordinate ID mappings = %#v err=%v", subIDs, err)
	}
	if _, err = svc.Start(context.Background(), in, "admin"); err != ErrBuildActive {
		t.Fatalf("second start error = %v", err)
	}
}

func TestServiceStartWithoutTargetFails(t *testing.T) {
	svc, in := serviceFixture(t)
	in.BuildTarget = ""
	if _, err := svc.Start(context.Background(), in, "admin"); err == nil || err.Error() != "build target is not configured" {
		t.Fatalf("error = %v", err)
	}
}

func TestServiceStartFailureRollsBackAndRecordsFailed(t *testing.T) {
	svc, in := serviceFixture(t)
	svc.client.(*fake.Clientset).PrependReactor("create", "jobs", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, fmt.Errorf("injected job create failure")
	})
	record, err := svc.Start(context.Background(), in, "admin")
	if err == nil || record.Status != BuildFailed {
		t.Fatalf("record=%#v err=%v", record, err)
	}
	if _, err = svc.client.CoreV1().ConfigMaps(BuildNamespace).Get(context.Background(), record.JobName+"-dockerfile", metav1.GetOptions{}); err == nil {
		t.Fatal("Dockerfile ConfigMap was not rolled back")
	}
	if _, err = svc.client.CoreV1().Secrets(BuildNamespace).Get(context.Background(), record.JobName+"-registry", metav1.GetOptions{}); err == nil {
		t.Fatal("registry Secret was not rolled back")
	}
	stored, err := svc.history.Get(context.Background(), record.ID)
	if err != nil || stored.Status != BuildFailed {
		t.Fatalf("failed history=%#v err=%v", stored, err)
	}
}

func TestServiceReconcileRunningSucceededAndCleanup(t *testing.T) {
	svc, in := serviceFixture(t)
	r, err := svc.Start(context.Background(), in, "admin")
	if err != nil {
		t.Fatal(err)
	}
	job, err := svc.client.BatchV1().Jobs(BuildNamespace).Get(context.Background(), r.JobName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	job.Status.Active = 1
	_, _ = svc.client.BatchV1().Jobs(BuildNamespace).Update(context.Background(), job, metav1.UpdateOptions{})
	if err = svc.Reconcile(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	r, err = svc.history.Get(context.Background(), r.ID)
	if err != nil || r.Status != BuildRunning {
		t.Fatalf("running record %#v err=%v", r, err)
	}
	job.Status.Active = 0
	job.Status.Succeeded = 1
	_, _ = svc.client.BatchV1().Jobs(BuildNamespace).Update(context.Background(), job, metav1.UpdateOptions{})
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "build-pod", Namespace: BuildNamespace, Labels: map[string]string{BuildIDLabel: r.ID}}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "buildkit", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Message: "registry.example/team/tools:tag@sha256:abcdef"}}}}}}
	_, _ = svc.client.CoreV1().Pods(BuildNamespace).Create(context.Background(), pod, metav1.CreateOptions{})
	if err = svc.Reconcile(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	r, err = svc.history.Get(context.Background(), r.ID)
	if err != nil || r.Status != BuildSucceeded || r.Reference != "registry.example/team/tools:tag@sha256:abcdef" {
		t.Fatalf("success record %#v err=%v", r, err)
	}
	if _, err = svc.client.CoreV1().Secrets(BuildNamespace).Get(context.Background(), r.JobName+"-registry", metav1.GetOptions{}); err == nil {
		t.Fatal("registry secret survived finished build")
	}
	if _, err = svc.client.CoreV1().ConfigMaps(BuildNamespace).Get(context.Background(), r.JobName+"-dockerfile", metav1.GetOptions{}); err == nil {
		t.Fatal("Dockerfile ConfigMap survived finished build")
	}
}

func TestServiceCancelDeletesJobAndRejectsFinished(t *testing.T) {
	svc, in := serviceFixture(t)
	r, err := svc.Start(context.Background(), in, "admin")
	if err != nil {
		t.Fatal(err)
	}
	r, err = svc.Cancel(context.Background(), r.ID, "admin")
	if err != nil || r.Status != BuildCancelled || r.CancelledBy != "admin" {
		t.Fatalf("cancel %#v err=%v", r, err)
	}
	if _, err = svc.client.BatchV1().Jobs(BuildNamespace).Get(context.Background(), r.JobName, metav1.GetOptions{}); err == nil {
		t.Fatal("job remains after cancel")
	}
	if _, err = svc.Cancel(context.Background(), r.ID, "admin"); err != ErrBuildFinished {
		t.Fatalf("finished cancel error = %v", err)
	}
}

func TestServiceReconcileVanishedJobFails(t *testing.T) {
	svc, in := serviceFixture(t)
	r, err := svc.Start(context.Background(), in, "admin")
	if err != nil {
		t.Fatal(err)
	}
	_ = svc.client.BatchV1().Jobs(BuildNamespace).Delete(context.Background(), r.JobName, metav1.DeleteOptions{})
	if err = svc.Reconcile(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	r, err = svc.history.Get(context.Background(), r.ID)
	if err != nil || r.Status != BuildFailed || r.Error != "build job disappeared" {
		t.Fatalf("record %#v err=%v", r, err)
	}
}

func TestServiceFailedSummaryTruncated(t *testing.T) {
	svc, in := serviceFixture(t)
	r, err := svc.Start(context.Background(), in, "admin")
	if err != nil {
		t.Fatal(err)
	}
	job, _ := svc.client.BatchV1().Jobs(BuildNamespace).Get(context.Background(), r.JobName, metav1.GetOptions{})
	job.Status.Failed = 1
	_, _ = svc.client.BatchV1().Jobs(BuildNamespace).Update(context.Background(), job, metav1.UpdateOptions{})
	_, _ = svc.client.CoreV1().Pods(BuildNamespace).Create(context.Background(), &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "failed", Namespace: BuildNamespace, Labels: map[string]string{BuildIDLabel: r.ID}}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "buildkit", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Message: strings.Repeat("build failed: disk full ", 200)}}}}}}, metav1.CreateOptions{})
	if err = svc.Reconcile(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	r, _ = svc.history.Get(context.Background(), r.ID)
	if r.Status != BuildFailed || len(r.Error) > 2048 || !strings.HasPrefix(r.Error, "build failed: disk full") {
		t.Fatalf("failed summary status=%s len=%d", r.Status, len(r.Error))
	}
}

func TestServiceRecordTimeIsRecent(t *testing.T) {
	svc, in := serviceFixture(t)
	r, err := svc.Start(context.Background(), in, "admin")
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, r.StartedAt)
	if err != nil || time.Since(at) > time.Minute {
		t.Fatalf("startedAt %q err=%v", r.StartedAt, err)
	}
}

func TestServiceTrimsHistoryPastFiftyBuilds(t *testing.T) {
	svc, in := serviceFixture(t)
	for i := 0; i < MaxBuildHistory+1; i++ {
		candidate := in
		candidate.Recipe.Name = fmt.Sprintf("recipe-%d", i)
		candidate.Recipe.Repository = fmt.Sprintf("tools-%d", i)
		candidate.Build.Tag = fmt.Sprintf("tag-%d", i)
		if _, err := svc.Start(context.Background(), candidate, "admin"); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	items, err := svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != MaxBuildHistory {
		t.Fatalf("history length=%d want %d", len(items), MaxBuildHistory)
	}
}

var _ *batchv1.Job

func TestServiceStartConcurrentBuildsReturns409(t *testing.T) {
	svc, in := serviceFixture(t)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.Start(context.Background(), in, "admin")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	var err1, err2 error
	for e := range results {
		if err1 == nil {
			err1 = e
		} else {
			err2 = e
		}
	}
	oneOk := err1 == nil
	oneActive := err2 == ErrBuildActive
	if !(oneOk && oneActive) && !(err2 == nil && err1 == ErrBuildActive) {
		t.Fatalf("expected one nil and one ErrBuildActive, got err1=%v err2=%v", err1, err2)
	}
}

func TestServiceStartEnsuresBuildNamespace(t *testing.T) {
	client := fake.NewSimpleClientset()
	svc := NewService(client, "agenthive")
	in := JobInput{Recipe: Recipe{Name: "r", Description: "t", Repository: "tools", Dockerfile: "FROM base", BaseToolbox: BaseToolbox{Source: BaseToolboxBuiltin}}, BuildTarget: "registry.example/team", BaseImage: "base:latest", DockerConfigJSON: `{"auths":{"registry.example":{}}}`, Build: BuildRecord{Tag: "test"}}
	_, err := svc.Start(context.Background(), in, "admin")
	if err != nil {
		t.Fatal(err)
	}
	ns, err := client.CoreV1().Namespaces().Get(context.Background(), BuildNamespace, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("namespace not created: %v", err)
	}
	if ns.Labels["app.kubernetes.io/managed-by"] != "agenthive" {
		t.Fatalf("namespace missing managed label: %#v", ns.Labels)
	}
	config, err := client.CoreV1().ConfigMaps(BuildNamespace).Get(context.Background(), BuildSubIDConfigMap, metav1.GetOptions{})
	if err != nil || config.Data["subuid"] != "user:1:999\nuser:1001:64535\n" || config.Data["subgid"] != config.Data["subuid"] {
		t.Fatalf("subordinate ID ConfigMap = %#v err=%v", config, err)
	}
}
