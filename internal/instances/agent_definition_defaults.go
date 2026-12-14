package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"reflect"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const agentDefaultsMigratedKey = "agentDefaults.migratedToDefinitions"
const agentResourceDefaultsMigratedKey = "agentResources.migratedToSettings"

func splitImageTag(image string) (string, string) {
	colon := strings.LastIndex(image, ":")
	if colon <= strings.LastIndex(image, "/") {
		return image, ""
	}
	return image[:colon], image[colon+1:]
}

func (s *AgentSettingsStore) updateBuiltInDefinition(ctx context.Context, t AgentType, mutate func(*v1alpha1.AgentDefinition)) error {
	if s.definitions == nil {
		return fmt.Errorf("agent definitions are unavailable")
	}
	if _, ok := agentseeds.CanonicalSeed(string(t)); !ok {
		return fmt.Errorf("agentType %q is not a built-in definition", t)
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var d v1alpha1.AgentDefinition
		key := types.NamespacedName{Namespace: s.namespace, Name: string(t)}
		if err := s.definitions.Get(ctx, key, &d); err != nil {
			return err
		}
		mutate(&d)
		if err := s.definitions.Update(ctx, &d); err != nil {
			return err
		}
		return updateBuiltInStatus(ctx, s.definitions, &d)
	})
}

func updateBuiltInStatus(ctx context.Context, c client.Client, d *v1alpha1.AgentDefinition) error {
	canonical, ok := agentseeds.CanonicalSeed(d.Name)
	if !ok {
		return nil
	}
	edited, pinned, newer := agentseeds.ComputeStatus(d, canonical)
	if d.Status.Edited == edited && d.Status.VersionPinnedByAdmin == pinned && d.Status.NewerBuiltInAvailable == newer {
		return nil
	}
	d.Status.Edited, d.Status.VersionPinnedByAdmin, d.Status.NewerBuiltInAvailable = edited, pinned, newer
	return c.Status().Update(ctx, d)
}

// MigrateLegacyAgentDefaults moves the deprecated per-agent ConfigMap keys
// into their seeded definitions. The marker and key removal are one final
// ConfigMap update, after every definition write has succeeded.
func (s *AgentSettingsStore) MigrateLegacyAgentDefaults(ctx context.Context) error {
	if s.definitions == nil {
		return fmt.Errorf("agent definitions are unavailable")
	}
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return err
	}
	if data[agentDefaultsMigratedKey] == "true" && data[agentResourceDefaultsMigratedKey] == "true" {
		return nil
	}
	definitionSettings, err := s.GetAgentDefinitionSettings(ctx)
	if err != nil {
		return err
	}
	// Preserve the old ConfigMap resource keys in the shared setting before
	// touching any definition, so an interrupted migration is repeatable.
	for _, seed := range agentseeds.Seeds() {
		id := seed.ID
		values := definitionSettings[id].Resources
		for _, field := range []struct {
			key    string
			target *string
		}{
			{id + ".resources.requestsCpu", &values.RequestsCPU},
			{id + ".resources.requestsMemory", &values.RequestsMemory},
			{id + ".resources.limitsMemory", &values.LimitsMemory},
		} {
			if valuestr := data[field.key]; valuestr != "" && *field.target == "" {
				if _, e := resource.ParseQuantity(valuestr); e == nil {
					*field.target = valuestr
				} else {
					log.Printf("agent defaults migration: ignoring invalid legacy value for %s", field.key)
				}
			}
		}
		definitionSettings[id] = AgentDefinitionSettings{Resources: values, Image: definitionSettings[id].Image}
	}
	if err := s.updateConfigMapDataWithError(ctx, func(cm map[string]string) error {
		raw, e := json.Marshal(definitionSettings)
		if e != nil {
			return e
		}
		cm[agentDefinitionSettingsKey] = string(raw)
		return nil
	}); err != nil {
		return err
	}
	for _, seed := range agentseeds.Seeds() {
		t := AgentType(seed.ID)
		var live v1alpha1.AgentDefinition
		if err := s.definitions.Get(ctx, types.NamespacedName{Namespace: s.namespace, Name: string(t)}, &live); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return err
		}
		// Only move a built-in spec.resources block when every other spec
		// field still matches the embedded seed. Definitions with other edits
		// remain untouched for the administrator to review manually.
		if canonical, ok := agentseeds.CanonicalSeed(string(t)); ok {
			withoutResources := live.Spec
			withoutResources.Resources = canonical.Spec.Resources
			if reflect.DeepEqual(withoutResources, canonical.Spec) && !reflect.DeepEqual(live.Spec.Resources, canonical.Spec.Resources) {
				values := definitionSettings[string(t)].Resources
				setResourceValue := func(target *string, list corev1.ResourceList, name corev1.ResourceName) {
					if *target == "" {
						if q, ok := list[name]; ok {
							*target = q.String()
						}
					}
				}
				setResourceValue(&values.RequestsCPU, live.Spec.Resources.Requests, corev1.ResourceCPU)
				setResourceValue(&values.RequestsMemory, live.Spec.Resources.Requests, corev1.ResourceMemory)
				setResourceValue(&values.LimitsCPU, live.Spec.Resources.Limits, corev1.ResourceCPU)
				setResourceValue(&values.LimitsMemory, live.Spec.Resources.Limits, corev1.ResourceMemory)
				definitionSettings[string(t)] = AgentDefinitionSettings{Resources: values, Image: definitionSettings[string(t)].Image}
				if err := s.updateConfigMapDataWithError(ctx, func(cm map[string]string) error {
					raw, e := json.Marshal(definitionSettings)
					if e != nil {
						return e
					}
					cm[agentDefinitionSettingsKey] = string(raw)
					return nil
				}); err != nil {
					return err
				}
				if err := s.updateBuiltInDefinition(ctx, t, func(d *v1alpha1.AgentDefinition) { d.Spec.Resources = canonical.Spec.Resources }); err != nil {
					return err
				}
				log.Printf("agent resource migration: migrated definition %s", t)
			} else if !reflect.DeepEqual(live.Spec.Resources, canonical.Spec.Resources) {
				log.Printf("agent resource migration: skipped definition %s with other edits; copy its resource values to Settings → Agent resources, then Reset to built-in", t)
			} else {
				log.Printf("agent resource migration: skipped definition %s with unchanged resources", t)
			}
		}
		repo, rok := data[string(t)+".repository"]
		tag, tok := data[string(t)+".tag"]
		if (rok && repo != "") || (tok && tag != "") {
			current := live.Spec.Install.Image
			if live.Spec.Install.NPM != nil {
				current = live.Spec.Install.BaseImage
			}
			currentRepo, currentTag := splitImageTag(current)
			newRepo, newTag := currentRepo, currentTag
			if rok && repo != "" {
				newRepo = repo
			}
			if tok && tag != "" {
				newTag = tag
			}
			newImage := newRepo
			if newTag != "" {
				newImage += ":" + newTag
			}
			if newImage != current {
				if err := s.updateBuiltInDefinition(ctx, t, func(d *v1alpha1.AgentDefinition) {
					if d.Spec.Install.NPM != nil {
						d.Spec.Install.BaseImage = newImage
					} else {
						d.Spec.Install.Image = newImage
					}
				}); err != nil {
					return err
				}
			}
		}
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, agentSettingsConfigMapName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: s.namespace}, Data: map[string]string{}}
			cm.Data[agentDefaultsMigratedKey] = "true"
			_, createErr := s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{})
			return createErr
		}
		if err != nil {
			return err
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		for _, seed := range agentseeds.Seeds() {
			t := AgentType(seed.ID)
			for _, suffix := range []string{"repository", "tag", "resources.requestsCpu", "resources.requestsMemory", "resources.limitsMemory"} {
				delete(cm.Data, string(t)+"."+suffix)
			}
		}
		cm.Data[agentDefaultsMigratedKey] = "true"
		cm.Data[agentResourceDefaultsMigratedKey] = "true"
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}
