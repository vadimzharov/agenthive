package capabilityseeds

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const inUseFinalizer = "agenthive.io/in-use"

// FinalizerController adds the in-use finalizer to AgentCapability objects
// and blocks deletion while any AgentInstance has the capability attached.
type FinalizerController struct {
	client.Client
	Namespace string
}

// SetupFinalizer registers the in-use finalizer controller.
func SetupFinalizer(mgr ctrl.Manager, namespace string) error {
	c := &FinalizerController{Client: mgr.GetClient(), Namespace: namespace}
	return ctrl.NewControllerManagedBy(mgr).
		Named("agentcapability-finalizer").
		For(&v1alpha1.AgentCapability{}, builder.WithPredicates(predicate.Funcs{
			CreateFunc: func(event.CreateEvent) bool { return true },
			UpdateFunc: func(e event.UpdateEvent) bool {
				return !slices.Equal(e.ObjectOld.GetFinalizers(), e.ObjectNew.GetFinalizers()) ||
					(e.ObjectOld.GetDeletionTimestamp() == nil) != (e.ObjectNew.GetDeletionTimestamp() == nil)
			},
			DeleteFunc:  func(event.DeleteEvent) bool { return true },
			GenericFunc: func(event.GenericEvent) bool { return false },
		})).
		// Watch AgentInstance changes to re-reconcile referenced capabilities.
		Watches(&v1alpha1.AgentInstance{}, handler.EnqueueRequestsFromMapFunc(c.instanceToCapabilities)).
		Complete(c)
}

func (c *FinalizerController) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	var cap v1alpha1.AgentCapability
	if err := c.Get(ctx, req.NamespacedName, &cap); err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}

	// Add finalizer on create.
	if !slices.Contains(cap.Finalizers, inUseFinalizer) {
		cap.Finalizers = append(cap.Finalizers, inUseFinalizer)
		return reconcile.Result{}, c.Update(ctx, &cap)
	}

	// Handle deletion.
	if cap.DeletionTimestamp != nil {
		agents, err := c.findUsingAgents(ctx, cap.Name)
		if err != nil {
			return reconcile.Result{}, err
		}
		if len(agents) > 0 {
			// Refuse deletion: agents still reference this capability.
			return reconcile.Result{}, fmt.Errorf("cannot delete capability %q: still in use by agents: %s", cap.Name, strings.Join(agents, ", "))
		}
		// Safe to remove finalizer.
		cap.Finalizers = slices.DeleteFunc(cap.Finalizers, func(f string) bool { return f == inUseFinalizer })
		return reconcile.Result{}, c.Update(ctx, &cap)
	}

	return reconcile.Result{}, nil
}

func (c *FinalizerController) findUsingAgents(ctx context.Context, capabilityName string) ([]string, error) {
	var list v1alpha1.AgentInstanceList
	if err := c.List(ctx, &list, client.InNamespace(c.Namespace)); err != nil {
		return nil, err
	}
	var agents []string
	for i := range list.Items {
		inst := &list.Items[i]
		if inst.Spec.Capabilities != nil {
			if _, ok := inst.Spec.Capabilities[capabilityName]; ok {
				agents = append(agents, inst.Spec.Name)
			}
		}
	}
	return agents, nil
}

func (c *FinalizerController) instanceToCapabilities(ctx context.Context, obj client.Object) []reconcile.Request {
	inst, ok := obj.(*v1alpha1.AgentInstance)
	if !ok || inst.Spec.Capabilities == nil {
		return nil
	}
	var requests []reconcile.Request
	for id := range inst.Spec.Capabilities {
		requests = append(requests, reconcile.Request{
			NamespacedName: client.ObjectKey{Namespace: c.Namespace, Name: id},
		})
	}
	return requests
}

// Unused imports
var _ = apierrors.IsNotFound
var _ = types.NamespacedName{}
