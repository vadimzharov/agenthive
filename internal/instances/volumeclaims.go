package instances

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ensureHelmAdoptablePVC creates a claim before Helm's pre-install hooks run,
// then lets the chart adopt it as an ordinary release resource.
func (p *Provisioner) ensureHelmAdoptablePVC(ctx context.Context, spec StoredSpec, role string, size string) error {
	name := volumeClaimName(spec, role)
	claims := p.k8s.CoreV1().PersistentVolumeClaims(spec.Namespace)
	existing, err := claims.Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		if existing.Labels["app.kubernetes.io/managed-by"] == "Helm" && existing.Annotations["meta.helm.sh/release-name"] == spec.releaseName() && existing.Annotations["meta.helm.sh/release-namespace"] == spec.Namespace {
			return nil
		}
		return fmt.Errorf("PVC %q exists without Helm adoption metadata; leaving it alone", name)
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("checking PVC %q: %w", name, err)
	}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{
		Name: name, Namespace: spec.Namespace,
		Labels:      map[string]string{"app.kubernetes.io/managed-by": "Helm"},
		Annotations: map[string]string{"meta.helm.sh/release-name": spec.releaseName(), "meta.helm.sh/release-namespace": spec.Namespace, "helm.sh/resource-policy": "keep"},
	}, Spec: corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: quantity(size)}}}}
	if spec.StorageClassName != "" {
		class := spec.StorageClassName
		pvc.Spec.StorageClassName = &class
	}
	if _, err := claims.Create(ctx, pvc, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("creating PVC %q: %w", name, err)
	}
	return nil
}
