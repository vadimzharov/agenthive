package imagebuilds

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

type Service struct {
	client  kubernetes.Interface
	history *HistoryStore
	mu      sync.Mutex
}

func NewService(client kubernetes.Interface, namespace string) *Service {
	return &Service{client: client, history: NewHistoryStore(client, namespace)}
}

func (s *Service) History() *HistoryStore { return s.history }

func (s *Service) Start(ctx context.Context, in JobInput, user string) (BuildRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.BuildTarget == "" {
		return BuildRecord{}, fmt.Errorf("build target is not configured")
	}
	if err := EnsureBuildNamespace(ctx, s.client); err != nil {
		return BuildRecord{}, err
	}
	active, err := s.history.List(ctx)
	if err != nil {
		return BuildRecord{}, err
	}
	for _, item := range active {
		if item.Recipe == in.Recipe.Name && (item.Status == BuildPending || item.Status == BuildRunning) {
			return BuildRecord{}, ErrBuildActive
		}
	}
	now := time.Now().UTC()
	id := NewBuildRecordID(now)
	jobName := "image-build-" + strings.ToLower(id)
	in.Now = now
	in.Build = BuildRecord{ID: id, Recipe: in.Recipe.Name, Tag: in.Build.Tag, Status: BuildPending, StartedBy: user, StartedAt: now.Format(time.RFC3339Nano), JobName: jobName, DefinitionID: in.Build.DefinitionID, CLIVersion: in.Build.CLIVersion}
	job, cm, secret, err := BuildJobObjects(in)
	if err != nil {
		return BuildRecord{}, err
	}
	createdCM := false
	createdSecret := false
	createdJob := false
	rollback := func(cause error) (BuildRecord, error) {
		if createdJob {
			_ = s.client.BatchV1().Jobs(BuildNamespace).Delete(ctx, job.Name, metav1.DeleteOptions{})
		}
		if createdSecret {
			_ = s.client.CoreV1().Secrets(BuildNamespace).Delete(ctx, secret.Name, metav1.DeleteOptions{})
		}
		if createdCM {
			_ = s.client.CoreV1().ConfigMaps(BuildNamespace).Delete(ctx, cm.Name, metav1.DeleteOptions{})
		}
		in.Build.Status = BuildFailed
		in.Build.Error = cause.Error()
		in.Build.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		_ = s.history.Create(ctx, in.Build)
		return in.Build, cause
	}
	if err = ensureBuildSubIDConfig(ctx, s.client); err != nil {
		return rollback(err)
	}
	if _, err = s.client.CoreV1().ConfigMaps(BuildNamespace).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
		return rollback(err)
	}
	createdCM = true
	if _, err = s.client.CoreV1().Secrets(BuildNamespace).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		return rollback(err)
	}
	createdSecret = true
	if _, err = s.client.BatchV1().Jobs(BuildNamespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		return rollback(err)
	}
	createdJob = true
	if err = s.history.Create(ctx, in.Build); err != nil {
		return rollback(err)
	}
	return in.Build, nil
}

var ErrBuildActive = fmt.Errorf("a build for this recipe is already Pending or Running")
var ErrBuildFinished = fmt.Errorf("image build has already finished")

func (s *Service) List(ctx context.Context) ([]BuildRecord, error) { return s.history.List(ctx) }

func (s *Service) RunReconciler(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			items, err := s.history.List(ctx)
			if err != nil {
				log.Printf("list image builds for reconciliation: %v", err)
				continue
			}
			for _, item := range items {
				if item.Status == BuildPending || item.Status == BuildRunning {
					if err := s.Reconcile(ctx, item.ID); err != nil {
						log.Printf("reconcile image build %s: %v", item.ID, err)
					}
				}
			}
		}
	}
}
func (s *Service) Get(ctx context.Context, id string) (BuildRecord, error) {
	if err := s.Reconcile(ctx, id); err != nil && err != ErrBuildNotFound {
		return BuildRecord{}, err
	}
	return s.history.Get(ctx, id)
}

func (s *Service) Reconcile(ctx context.Context, id string) error {
	r, err := s.history.Get(ctx, id)
	if err != nil {
		return err
	}
	if terminalBuildStatus(r.Status) {
		return nil
	}
	j, err := s.client.BatchV1().Jobs(BuildNamespace).Get(ctx, r.JobName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		r.Status = BuildFailed
		r.Error = "build job disappeared"
		return s.finish(ctx, r)
	}
	if err != nil {
		return err
	}
	if j.Status.Succeeded > 0 {
		pods, e := s.client.CoreV1().Pods(BuildNamespace).List(ctx, metav1.ListOptions{LabelSelector: BuildIDLabel + "=" + id})
		if e != nil {
			return e
		}
		for _, p := range pods.Items {
			for _, c := range p.Status.ContainerStatuses {
				if c.Name == "buildkit" && c.State.Terminated != nil {
					ref := strings.TrimSpace(c.State.Terminated.Message)
					if strings.Contains(ref, "@sha256:") {
						r.Reference = ref
					}
					break
				}
			}
		}
		r.Status = BuildSucceeded
		return s.finish(ctx, r)
	}
	if j.Status.Failed > 0 {
		r.Status = BuildFailed
		r.Error = "build job failed"
		pods, e := s.client.CoreV1().Pods(BuildNamespace).List(ctx, metav1.ListOptions{LabelSelector: BuildIDLabel + "=" + id})
		if e == nil {
			for _, p := range pods.Items {
				for _, c := range p.Status.ContainerStatuses {
					if c.Name == "buildkit" && c.State.Terminated != nil {
						r.Error = truncateBuildError(c.State.Terminated.Message)
					}
				}
			}
		}
		return s.finish(ctx, r)
	}
	if j.Status.Active > 0 {
		r.Status = BuildRunning
		return s.history.Update(ctx, r)
	}
	return nil
}

func (s *Service) finish(ctx context.Context, r BuildRecord) error {
	r.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.history.Update(ctx, r); err != nil {
		return err
	}
	_ = s.client.CoreV1().ConfigMaps(BuildNamespace).Delete(ctx, r.JobName+"-dockerfile", metav1.DeleteOptions{})
	_ = s.client.CoreV1().Secrets(BuildNamespace).Delete(ctx, r.JobName+"-registry", metav1.DeleteOptions{})
	return nil
}

func (s *Service) Cancel(ctx context.Context, id, user string) (BuildRecord, error) {
	r, err := s.history.Get(ctx, id)
	if err != nil {
		return r, err
	}
	if terminalBuildStatus(r.Status) {
		return r, ErrBuildFinished
	}
	prop := metav1.DeletePropagationForeground
	if err = s.client.BatchV1().Jobs(BuildNamespace).Delete(ctx, r.JobName, metav1.DeleteOptions{PropagationPolicy: &prop}); err != nil && !apierrors.IsNotFound(err) {
		return r, err
	}
	r.Status = BuildCancelled
	r.CancelledBy = user
	r.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err = s.history.Update(ctx, r); err != nil {
		return r, err
	}
	_ = s.client.CoreV1().ConfigMaps(BuildNamespace).Delete(ctx, r.JobName+"-dockerfile", metav1.DeleteOptions{})
	_ = s.client.CoreV1().Secrets(BuildNamespace).Delete(ctx, r.JobName+"-registry", metav1.DeleteOptions{})
	return r, nil
}

func truncateBuildError(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 2048 {
		return v[:2048]
	}
	return v
}

var _ *batchv1.Job
var _ *corev1.Pod
