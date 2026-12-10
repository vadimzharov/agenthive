package instances

import (
	"context"
	"fmt"
	"log"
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
	if data[agentDefaultsMigratedKey] == "true" {
		return nil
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
		for _, field := range []struct {
			key    string
			target corev1.ResourceName
			limits bool
		}{
			{string(t) + ".resources.requestsCpu", corev1.ResourceCPU, false},
			{string(t) + ".resources.requestsMemory", corev1.ResourceMemory, false},
			{string(t) + ".resources.limitsMemory", corev1.ResourceMemory, true},
		} {
			v := data[field.key]
			if v == "" {
				continue
			}
			var old resource.Quantity
			if field.limits {
				old = live.Spec.Resources.Limits[field.target]
			} else {
				old = live.Spec.Resources.Requests[field.target]
			}
			q, e := resource.ParseQuantity(v)
			if e != nil {
				log.Printf("agent defaults migration: ignoring invalid legacy value for %s: %v", field.key, e)
				continue
			}
			if q.Cmp(old) == 0 {
				continue
			}
			if err := s.updateBuiltInDefinition(ctx, t, func(d *v1alpha1.AgentDefinition) {
				if field.limits {
					if d.Spec.Resources.Limits == nil {
						d.Spec.Resources.Limits = corev1.ResourceList{}
					}
					d.Spec.Resources.Limits[field.target] = q
				} else {
					if d.Spec.Resources.Requests == nil {
						d.Spec.Resources.Requests = corev1.ResourceList{}
					}
					d.Spec.Resources.Requests[field.target] = q
				}
			}); err != nil {
				return err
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
		_, err = s.client.CoreV1().ConfigMaps(s.namespace).Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}
