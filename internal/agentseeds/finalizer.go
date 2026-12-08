package agentseeds

import (
	"context"
	"slices"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const inUseFinalizer = "agenthive.io/in-use"

// SetupFinalizer tracks AgentInstance references and protects definitions
// deleted outside the API until their last instance is gone.
func SetupFinalizer(mgr ctrl.Manager, namespace string) error {
	c := &definitionFinalizer{Client: mgr.GetClient(), Namespace: namespace}
	return ctrl.NewControllerManagedBy(mgr).Named("agentdefinition-finalizer").
		For(&v1alpha1.AgentDefinition{}).
		Watches(&v1alpha1.AgentInstance{}, handler.EnqueueRequestsFromMapFunc(c.instanceToDefinition)).
		Complete(c)
}

type definitionFinalizer struct {
	client.Client
	Namespace string
}

func (c *definitionFinalizer) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	var d v1alpha1.AgentDefinition
	if err := c.Get(ctx, req.NamespacedName, &d); err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	var list v1alpha1.AgentInstanceList
	if err := c.List(ctx, &list, client.InNamespace(c.Namespace)); err != nil {
		return reconcile.Result{}, err
	}
	inUse := false
	for i := range list.Items {
		if list.Items[i].Spec.AgentType == d.Name {
			inUse = true
			break
		}
	}
	has := slices.Contains(d.Finalizers, inUseFinalizer)
	if inUse == has {
		return reconcile.Result{}, nil
	}
	if inUse {
		d.Finalizers = append(d.Finalizers, inUseFinalizer)
	} else {
		d.Finalizers = slices.DeleteFunc(d.Finalizers, func(f string) bool { return f == inUseFinalizer })
	}
	return reconcile.Result{}, c.Update(ctx, &d)
}

func (c *definitionFinalizer) instanceToDefinition(_ context.Context, obj client.Object) []reconcile.Request {
	inst, ok := obj.(*v1alpha1.AgentInstance)
	if !ok || inst.Spec.AgentType == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: c.Namespace, Name: inst.Spec.AgentType}}}
}
