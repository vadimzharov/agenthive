package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	corev1 "k8s.io/api/core/v1"
	toolscache "k8s.io/client-go/tools/cache"

	"github.com/go-logr/logr/funcr"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/selection"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agenthivetls"
	"github.com/vadimzharov/agenthive/internal/apiserver"
	"github.com/vadimzharov/agenthive/internal/instances"
)

const childCleanupInterval = 5 * time.Minute

// Leader election timings (issue #1330). The chart keeps replicas at 1, so
// there is normally no second copy to take over. These values protect
// against a slow Kubernetes API: a 60-second lease gives the leader enough
// time to renew even when etcd is slow, and a 40-second renew deadline
// means a single 30-second API outage won't cause the process to exit.
// A clean shutdown (SIGTERM) releases the lock immediately via
// LeaderElectionReleaseOnCancel, so a rolling upgrade doesn't wait.
// After an unclean exit the next start waits up to the LeaseDuration
// (60 s) for the old lock to expire before it can become leader.
var (
	leaderLeaseDuration = 60 * time.Second
	leaderRenewDeadline = 40 * time.Second
	leaderRetryPeriod   = 5 * time.Second

	// How long the running work may take to stop after SIGTERM, before the
	// lock is released anyway. It has to fit into the pod's 30-second
	// termination grace period, together with the web servers' shutdown (10 s).
	managerStopLimit = 15 * time.Second
)

type workspaceReaperRunnable struct{ provisioner *instances.Provisioner }

type chatDeliveryRunnable struct{ server *apiserver.Server }

func (r chatDeliveryRunnable) Start(ctx context.Context) error {
	go r.server.RunChatDeliveries(ctx)
	r.server.RunChatRuns(ctx)
	return nil
}

func (r chatDeliveryRunnable) NeedLeaderElection() bool { return true }

func (r workspaceReaperRunnable) Start(ctx context.Context) error {
	r.provisioner.RunWorkspaceReaper(ctx)
	return nil
}

func (r workspaceReaperRunnable) NeedLeaderElection() bool { return true }

type childCleanupRunnable struct {
	provisioner *instances.Provisioner
	audit       *apiserver.AuditLogger
	client      client.Client
	namespace   string
	interval    time.Duration
	now         func() time.Time
	// restoreActive pauses both cleanups while a restore from a backup
	// is incomplete or connecting agents (#994): restored records keep
	// their old finish times and parents, and would be deleted at once.
	restoreActive func(context.Context) bool
}

func (r childCleanupRunnable) Start(ctx context.Context) error {
	interval := r.interval
	if interval <= 0 {
		interval = childCleanupInterval
	}
	now := r.now
	if now == nil {
		now = time.Now
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if r.restoreActive != nil && r.restoreActive(ctx) {
				continue
			}
			if r.client != nil {
				var hooks v1alpha1.AgentWebhookList
				if err := r.client.List(ctx, &hooks, client.InNamespace(r.namespace)); err != nil {
					log.Printf("webhook cleanup: listing webhooks: %v", err)
				} else {
					for _, hook := range hooks.Items {
						if hook.Spec.Target.Template != nil {
							for _, agentID := range r.provisioner.SweepWebhookAgents(ctx, hook.Name, now().UTC()) {
								current := &v1alpha1.AgentWebhook{}
								if err := r.client.Get(ctx, client.ObjectKeyFromObject(&hook), current); err != nil {
									continue
								}
								changed := false
								for i := len(current.Status.History) - 1; i >= 0; i-- {
									if current.Status.History[i].AgentID == agentID && current.Status.History[i].Result == "started" {
										current.Status.History[i].Result = "failed"
										current.Status.History[i].Reason = "could not start or exceeded time limit"
										changed = true
										break
									}
								}
								if changed {
									if err := r.client.Status().Update(ctx, current); err != nil {
										log.Printf("webhook cleanup: recording timeout for %s: %v", agentID, err)
									}
								}
							}
						}
					}
				}
			}
			for _, result := range r.provisioner.SweepChildInstances(ctx, now().UTC()) {
				if r.audit == nil {
					continue
				}
				status := http.StatusAccepted
				if result.Err != nil {
					status = http.StatusInternalServerError
				}
				rec := apiserver.AuditRecord{Action: "delete", Status: status, ParentID: result.ParentID, Reason: result.Reason}
				rec.Actor.Subject, rec.Actor.Role, rec.Actor.Via = "system:child-ttl", "system", "internal"
				rec.Target.Kind, rec.Target.Name, rec.Target.ID, rec.Target.Owner = "instance", result.Child.Name, result.Child.ID, result.ParentOwner
				r.audit.Log(rec)
			}
		}
	}
}

func (r childCleanupRunnable) NeedLeaderElection() bool { return true }

// instanceLabelled selects objects carrying the agenthive.io/instance-id
// label.
var instanceLabelled = func() labels.Selector {
	req, err := labels.NewRequirement("agenthive.io/instance-id", selection.Exists, nil)
	if err != nil {
		panic(err)
	}
	return labels.NewSelector().Add(*req)
}()

// newControllerManager builds the controller-runtime manager for the
// AgentInstance controller: watches only AgentHive's own namespace,
// leader-elected through a Lease there, no metrics or probe listeners.
func newControllerManager(restConfig *rest.Config, namespace string) (ctrl.Manager, error) {
	ctrl.SetLogger(funcr.New(func(prefix, args string) {
		log.Printf("controller-runtime: %s %s", prefix, args)
	}, funcr.Options{Verbosity: 0}))

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	mgr, err := ctrl.NewManager(restConfig, ctrl.Options{
		Scheme:                        scheme,
		Metrics:                       metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress:        "0",
		LeaderElection:                true,
		LeaderElectionID:              "agenthive-controller",
		LeaderElectionNamespace:       namespace,
		LeaderElectionReleaseOnCancel: true,
		LeaseDuration:                 &leaderLeaseDuration,
		RenewDeadline:                 &leaderRenewDeadline,
		RetryPeriod:                   &leaderRetryPeriod,
		GracefulShutdownTimeout:       &managerStopLimit,
		// AgentInstances live in AgentHive's namespace. The agents'
		// StatefulSets and task Jobs live in their own namespaces; only
		// the ones carrying the instance-ID label are cached (#141).
		Cache: cache.Options{
			DefaultNamespaces: map[string]cache.Config{namespace: {}},
			ByObject: map[client.Object]cache.ByObject{
				&appsv1.StatefulSet{}: {Label: instanceLabelled, Namespaces: map[string]cache.Config{cache.AllNamespaces: {}}},
				&batchv1.Job{}:        {Label: instanceLabelled, Namespaces: map[string]cache.Config{cache.AllNamespaces: {}}},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("creating the controller manager: %w", err)
	}
	return mgr, nil
}

type liveStateCacheRunnable struct {
	c      cache.Cache
	reader *instances.CachedLiveStateReader
}

func (r liveStateCacheRunnable) Start(ctx context.Context) error {
	started := make(chan error, 1)
	go func() {
		started <- r.c.Start(ctx)
	}()
	go func() {
		if !r.c.WaitForCacheSync(ctx) {
			r.reader.MarkSynced(false)
			return
		}
		select {
		case <-started:
			r.reader.MarkSynced(false)
		case <-ctx.Done():
			r.reader.MarkSynced(false)
		default:
			r.reader.MarkSynced(true)
			select {
			case <-started:
				r.reader.MarkSynced(false)
			case <-ctx.Done():
				r.reader.MarkSynced(false)
			}
		}
	}()
	return nil
}
func (r liveStateCacheRunnable) NeedLeaderElection() bool { return false }

type lastRestartRunnable struct {
	liveCache cache.Cache
	recorder  *instances.LastRestartRecorder
}

func (r lastRestartRunnable) Start(ctx context.Context) error {
	informer, err := r.liveCache.GetInformer(ctx, &corev1.Pod{})
	if err != nil {
		return fmt.Errorf("getting pod informer for last restart: %w", err)
	}
	if _, err := informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc:    r.recorder.HandlePodEvent,
		UpdateFunc: func(_, current any) { r.recorder.HandlePodEvent(current) },
		DeleteFunc: r.recorder.HandlePodEvent,
	}); err != nil {
		return fmt.Errorf("adding last restart pod handler: %w", err)
	}
	r.recorder.Run(ctx)
	return nil
}

func (r lastRestartRunnable) NeedLeaderElection() bool { return true }

func addLiveStateCache(mgr ctrl.Manager, provisioner *instances.Provisioner) (cache.Cache, error) {
	c, err := instances.NewLiveStateCache(mgr.GetConfig())
	if err != nil {
		return nil, fmt.Errorf("creating live-state cache: %w", err)
	}
	r := instances.NewCachedLiveStateReader(provisioner.KubernetesClient(), c)
	provisioner.SetLiveStateReader(r)
	if err := mgr.Add(liveStateCacheRunnable{c: c, reader: r}); err != nil {
		return nil, fmt.Errorf("adding live-state cache: %w", err)
	}
	if err := mgr.Add(lastRestartRunnable{liveCache: c, recorder: provisioner.NewLastRestartRecorder()}); err != nil {
		return nil, fmt.Errorf("adding last restart recorder: %w", err)
	}
	return c, nil
}

type internalTLSRunnable struct{ controller agenthivetls.Controller }

func (r internalTLSRunnable) Start(ctx context.Context) error { r.controller.Start(ctx); return nil }
func (r internalTLSRunnable) NeedLeaderElection() bool        { return true }
