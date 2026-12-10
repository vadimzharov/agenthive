package instances

import (
	"context"
	"fmt"
	"log"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	OpencodeSeedMigrationMarkerName = "agenthive-opencode-seed-migration"
	OpencodeSeedMigrationMarkerKey  = "opencode-seed"
	OpencodeSeedMigrationMarkerV1   = "v1"
)

// MigrateOpencodeSeeds upgrades stored OpenCode configs to the exact legacy
// effective output before render-time merging is removed. Bad records are
// logged by ID and skipped so one invalid record cannot prevent startup.
func (s *Store) MigrateOpencodeSeeds(ctx context.Context, buildVersion string) error {
	ok, err := s.OpencodeSeedMigrationMarkerValid(ctx)
	if err != nil || ok {
		return err
	}
	specs, err := s.ListSpecs(ctx)
	if err != nil {
		return fmt.Errorf("listing records for OpenCode seed migration: %w", err)
	}
	for _, spec := range specs {
		// This one-time migration covers records written before #164, when only the built-in OpenCode ID used this config.
		if spec.AgentType != AgentOpenCode {
			continue
		}
		for attempt := 0; attempt < 5; attempt++ {
			current, getErr := s.GetByID(ctx, spec.ID)
			if getErr != nil {
				return fmt.Errorf("reading record %s for OpenCode seed migration: %w", spec.ID, getErr)
			}
			seed, mergeErr := legacyEffectiveOpencodeConfig(*current)
			if mergeErr != nil {
				log.Printf("opencode seed migration: skipping record %s: legacy config merge failed", spec.ID)
				break
			}
			if seed == current.OpencodeConfigJSON {
				break
			}
			current.OpencodeConfigJSON = seed
			if saveErr := s.SaveSpec(ctx, *current, ""); saveErr != nil {
				if apierrors.IsConflict(saveErr) && attempt < 4 {
					continue
				}
				return fmt.Errorf("saving OpenCode seed for record %s: %w", spec.ID, saveErr)
			}
			break
		}
	}
	return s.WriteOpencodeSeedMigrationMarker(ctx, buildVersion)
}

func legacyEffectiveOpencodeConfig(spec StoredSpec) (string, error) {
	return buildOpencodeConfigJSON(spec)
}

func (s *Store) OpencodeSeedMigrationMarkerValid(ctx context.Context) (bool, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, OpencodeSeedMigrationMarkerName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading OpenCode seed migration marker: %w", err)
	}
	return cm.Data[OpencodeSeedMigrationMarkerKey] == OpencodeSeedMigrationMarkerV1, nil
}

func (s *Store) WriteOpencodeSeedMigrationMarker(ctx context.Context, buildVersion string) error {
	cms := s.client.CoreV1().ConfigMaps(s.namespace)
	cm, err := cms.Get(ctx, OpencodeSeedMigrationMarkerName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = cms.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: OpencodeSeedMigrationMarkerName},
			Data:       map[string]string{OpencodeSeedMigrationMarkerKey: OpencodeSeedMigrationMarkerV1, "buildVersion": buildVersion},
		}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return s.WriteOpencodeSeedMigrationMarker(ctx, buildVersion)
		}
		if err != nil {
			return fmt.Errorf("creating OpenCode seed migration marker: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading OpenCode seed migration marker: %w", err)
	}
	cm = cm.DeepCopy()
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	cm.Data[OpencodeSeedMigrationMarkerKey] = OpencodeSeedMigrationMarkerV1
	cm.Data["buildVersion"] = buildVersion
	if _, err := cms.Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("updating OpenCode seed migration marker: %w", err)
	}
	return nil
}
