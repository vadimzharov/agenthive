package instances

import (
	"context"
	"fmt"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func persistentClaimsNeedMigration(ctx context.Context, p *Provisioner, spec StoredSpec) (bool, error) {
	if p.k8s == nil || firstNonEmpty(spec.Mode, "persistent") != "persistent" {
		return false, nil
	}
	sts, err := p.k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return len(sts.Spec.VolumeClaimTemplates) > 0, nil
}

func persistentVolumeGrowthPending(ctx context.Context, p *Provisioner, spec StoredSpec) (bool, error) {
	if p.k8s == nil || firstNonEmpty(spec.Mode, "persistent") != "persistent" {
		return false, nil
	}
	for role, size := range map[string]string{"config": spec.StorageConfigSize, "data": spec.StorageDataSize, "workspace": spec.StorageWorkspaceSize} {
		if size == "" {
			continue
		}
		want, err := resource.ParseQuantity(size)
		if err != nil {
			continue
		}
		pvc, err := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace).Get(ctx, volumeClaimName(spec, role), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("checking %s volume for resize: %w", role, err)
		}
		live, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
		if !ok {
			live = pvc.Status.Capacity[corev1.ResourceStorage]
		}
		if want.Cmp(live) > 0 {
			return true, nil
		}
	}
	return false, nil
}

func migratedClaimNames(spec StoredSpec, sts *appsv1.StatefulSet) map[string]string {
	names := map[string]string{}
	for _, role := range []string{"config", "data", "workspace"} {
		if name := spec.VolumeClaimNames[role]; name != "" {
			names[role] = name
			continue
		}
		if role == "workspace" && len(spec.cloneRepos()) > 0 {
			names[role] = volumeClaimName(spec, role)
			continue
		}
		if role == "config" && spec.RestoredConfigFrom != "" {
			names[role] = volumeClaimName(spec, role)
			continue
		}
		claim := role + "-" + sts.Name + "-0"
		for _, tmpl := range sts.Spec.VolumeClaimTemplates {
			if tmpl.Name == role {
				claim = tmpl.Name + "-" + sts.Name + "-0"
				break
			}
		}
		names[role] = claim
	}
	return names
}

func (p *Provisioner) migratePersistentVolumes(ctx context.Context, cr *v1alpha1.AgentInstance, spec *StoredSpec) error {
	sts, err := p.k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, spec.workloadName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking StatefulSet for volume migration: %w", err)
	}
	if len(sts.Spec.VolumeClaimTemplates) == 0 {
		return nil
	}
	claims := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace)
	resolved := migratedClaimNames(*spec, sts)
	changed := false
	// During an in-place chart re-render the old StatefulSet can be recreated
	// before its controller has materialized claim-template PVCs. If a
	// standalone claim from the immediately preceding chart exists, retain
	// that live volume instead of persisting a template-derived name that
	// cannot be adopted. Existing legacy claim-template PVCs remain preferred.
	for role, name := range resolved {
		_, getErr := claims.Get(ctx, name, metav1.GetOptions{})
		if !apierrors.IsNotFound(getErr) {
			if getErr != nil {
				return fmt.Errorf("finding %s volume claim %q for migration: %w", role, name, getErr)
			}
			continue
		}
		standalone := spec.releaseName() + "-" + role
		if standalone == name {
			continue
		}
		if _, fallbackErr := claims.Get(ctx, standalone, metav1.GetOptions{}); fallbackErr == nil {
			resolved[role] = standalone
		} else if !apierrors.IsNotFound(fallbackErr) {
			return fmt.Errorf("finding standalone %s volume claim %q for migration: %w", role, standalone, fallbackErr)
		}
	}
	for role, name := range resolved {
		if spec.VolumeClaimNames[role] == "" {
			if spec.VolumeClaimNames == nil {
				spec.VolumeClaimNames = map[string]string{}
			}
			spec.VolumeClaimNames[role] = name
			changed = true
		}
	}
	// Preserve manually expanded claims before the first adoption write,
	// including a retry where names were persisted by an earlier attempt.
	oldSizes := [3]string{spec.StorageConfigSize, spec.StorageDataSize, spec.StorageWorkspaceSize}
	if err := p.preserveLiveVolumeRequests(ctx, spec); err != nil {
		return err
	}
	sizesChanged := oldSizes != [3]string{spec.StorageConfigSize, spec.StorageDataSize, spec.StorageWorkspaceSize}
	if changed || sizesChanged {
		if err := p.store.SaveSpec(ctx, *spec, cr.Annotations[requestAnnotation]); err != nil {
			return fmt.Errorf("storing migrated volume claim names: %w", err)
		}
	}
	for role, name := range spec.VolumeClaimNames {
		pvc, err := claims.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("finding %s volume claim %q for migration: %w", role, name, err)
		}
		updated := pvc.DeepCopy()
		if updated.Labels == nil {
			updated.Labels = map[string]string{}
		}
		updated.Labels["app.kubernetes.io/managed-by"] = "Helm"
		updated.Labels[instanceIDLabel] = spec.ID
		if updated.Annotations == nil {
			updated.Annotations = map[string]string{}
		}
		updated.Annotations["meta.helm.sh/release-name"] = spec.releaseName()
		updated.Annotations["meta.helm.sh/release-namespace"] = spec.Namespace
		updated.Annotations["helm.sh/resource-policy"] = "keep"
		for key := range updated.Annotations {
			if key == "helm.sh/hook" || len(key) > len("helm.sh/hook-") && key[:len("helm.sh/hook-")] == "helm.sh/hook-" {
				delete(updated.Annotations, key)
			}
		}
		if _, err := claims.Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("adopting %s volume claim %q: %w", role, name, err)
		}
	}
	current, err := p.k8s.AppsV1().StatefulSets(spec.Namespace).Get(ctx, sts.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(current.Spec.VolumeClaimTemplates) == 0 {
		return nil
	}
	policy := metav1.DeletePropagationOrphan
	if err := p.k8s.AppsV1().StatefulSets(spec.Namespace).Delete(ctx, sts.Name, metav1.DeleteOptions{PropagationPolicy: &policy}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("orphaning StatefulSet for volume migration: %w", err)
	}
	return nil
}
