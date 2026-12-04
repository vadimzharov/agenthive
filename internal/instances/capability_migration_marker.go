package instances

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
)

const (
	CapabilityMigrationMarkerName = "agenthive-capability-migration"
	CapabilityMigrationMarkerKey  = "capabilities-map"
	CapabilityMigrationMarkerV1   = "v1"
)

// WriteCapabilityMigrationMarker records completion after a leader has
// completed a full migration sweep.
func (s *Store) WriteCapabilityMigrationMarker(ctx context.Context, buildVersion string) error {
	cms := s.client.CoreV1().ConfigMaps(s.namespace)
	cm, err := cms.Get(ctx, CapabilityMigrationMarkerName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = cms.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: CapabilityMigrationMarkerName},
			Data:       map[string]string{CapabilityMigrationMarkerKey: CapabilityMigrationMarkerV1, "buildVersion": buildVersion},
		}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return s.WriteCapabilityMigrationMarker(ctx, buildVersion)
		}
		if err != nil {
			return fmt.Errorf("creating capability migration marker: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading capability migration marker: %w", err)
	}
	cm = cm.DeepCopy()
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	cm.Data[CapabilityMigrationMarkerKey] = CapabilityMigrationMarkerV1
	cm.Data["buildVersion"] = buildVersion
	if _, err := cms.Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("updating capability migration marker: %w", err)
	}
	return nil
}

// HasCapabilityMigrationMarker reports whether the expected transition
// marker is present. Later schema-removal releases use this startup gate.
func HasCapabilityMigrationMarker(ctx context.Context, client coreclient.ConfigMapInterface) (bool, error) {
	cm, err := client.Get(ctx, CapabilityMigrationMarkerName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading capability migration marker: %w", err)
	}
	return cm.Data[CapabilityMigrationMarkerKey] == CapabilityMigrationMarkerV1, nil
}

// CapabilityMigrationMarkerValid reports whether the transition marker is present.
func (s *Store) CapabilityMigrationMarkerValid(ctx context.Context) (bool, error) {
	return HasCapabilityMigrationMarker(ctx, s.client.CoreV1().ConfigMaps(s.namespace))
}

// WriteEmptyCapabilityMigrationMarker creates the marker only for an empty store.
func (s *Store) WriteEmptyCapabilityMigrationMarker(ctx context.Context, buildVersion string) error {
	specs, err := s.List(ctx)
	if err != nil {
		return err
	}
	if len(specs) != 0 {
		return nil
	}
	ok, err := s.CapabilityMigrationMarkerValid(ctx)
	if err != nil || ok {
		return err
	}
	return s.WriteCapabilityMigrationMarker(ctx, buildVersion)
}
