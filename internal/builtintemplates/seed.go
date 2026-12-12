// Package builtintemplates embeds and reconciles the built-in agent templates.
package builtintemplates

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/crdseed"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

const BuiltInAnnotation = "agenthive.io/built-in-template"
const HiddenAnnotation = "agenthive.io/template-hidden"

//go:embed seeds/*.yaml
var files embed.FS

type Seed struct{ ID, YAML string }

func Seeds() []Seed {
	entries, err := files.ReadDir("seeds")
	if err != nil {
		return nil
	}
	seeds := make([]Seed, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || path.Ext(entry.Name()) != ".yaml" {
			continue
		}
		data, err := files.ReadFile(path.Join("seeds", entry.Name()))
		if err == nil {
			seeds = append(seeds, Seed{ID: strings.TrimSuffix(entry.Name(), ".yaml"), YAML: string(data)})
		}
	}
	sort.Slice(seeds, func(i, j int) bool { return seeds[i].ID < seeds[j].ID })
	return seeds
}

func IsBuiltIn(t *v1alpha1.AgentTemplate) bool {
	return t != nil && t.Annotations[BuiltInAnnotation] == "true"
}
func IsHidden(t *v1alpha1.AgentTemplate) bool {
	return t != nil && t.Annotations[HiddenAnnotation] == "true"
}

// ResetTemplateSpec returns the embedded spec and its seed baseline for an ID.
func ResetTemplateSpec(id string) (v1alpha1.AgentTemplateSpec, string, bool) {
	for _, seed := range Seeds() {
		if seed.ID != id {
			continue
		}
		var desired v1alpha1.AgentTemplate
		if yaml.Unmarshal([]byte(seed.YAML), &desired) != nil {
			return v1alpha1.AgentTemplateSpec{}, "", false
		}
		return desired.Spec, specHash(&desired), true
	}
	return v1alpha1.AgentTemplateSpec{}, "", false
}

func IsEdited(t *v1alpha1.AgentTemplate) bool {
	if !IsBuiltIn(t) {
		return false
	}
	baseline := t.Annotations[crdseed.SeededSpecHashAnnotation]
	return baseline != "" && baseline != specHash(t)
}

func specHash(t *v1alpha1.AgentTemplate) string {
	var instance any
	if err := json.Unmarshal(t.Spec.Instance.Raw, &instance); err != nil {
		instance = string(t.Spec.Instance.Raw)
	}
	return hash(string(mustJSON(struct {
		Name        string                            `json:"name"`
		Owner       string                            `json:"owner"`
		Shared      bool                              `json:"shared"`
		Description string                            `json:"description"`
		Instance    any                               `json:"instance"`
		Parameters  []v1alpha1.AgentTemplateParameter `json:"parameters,omitempty"`
	}{t.Spec.Name, t.Spec.Owner, t.Spec.Shared, t.Spec.Description, instance, t.Spec.Parameters})))
}

func SeedTemplates(ctx context.Context, c client.Client, namespace string) error {
	for _, seed := range Seeds() {
		var desired v1alpha1.AgentTemplate
		if err := yaml.Unmarshal([]byte(seed.YAML), &desired); err != nil {
			return fmt.Errorf("parsing %s: %w", seed.ID, err)
		}
		desired.Namespace = namespace
		if err := crdseed.SeedOne(ctx, c, &desired, hash(seed.YAML), crdseed.Accessors[*v1alpha1.AgentTemplate]{
			SpecHash:                   func(t *v1alpha1.AgentTemplate) (string, error) { return specHash(t), nil },
			SpecValue:                  func(t *v1alpha1.AgentTemplate) any { return t.Spec },
			SetSpec:                    func(t, src *v1alpha1.AgentTemplate) { t.Spec = src.Spec },
			SeedHash:                   func(t *v1alpha1.AgentTemplate) string { return t.Status.SeededHash },
			SetSeedHash:                func(t *v1alpha1.AgentTemplate, v string) { t.Status.SeededHash = v },
			Newer:                      func(t *v1alpha1.AgentTemplate) bool { return t.Status.NewerBuiltInAvailable },
			SetNewer:                   func(t *v1alpha1.AgentTemplate, v bool) { t.Status.NewerBuiltInAvailable = v },
			IncrementBuiltInGeneration: func(t *v1alpha1.AgentTemplate) { t.Status.BuiltInGeneration++ },
		}); err != nil {
			return fmt.Errorf("seeding %s: %w", seed.ID, err)
		}
		key := client.ObjectKey{Namespace: namespace, Name: desired.Name}
		var live v1alpha1.AgentTemplate
		if err := c.Get(ctx, key, &live); err != nil {
			return err
		}
		if live.Annotations == nil {
			live.Annotations = map[string]string{}
		}
		changed := live.Annotations[BuiltInAnnotation] != "true"
		live.Annotations[BuiltInAnnotation] = "true"
		if changed {
			if err := c.Update(ctx, &live); err != nil {
				return err
			}
		}
	}
	return nil
}
func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }
func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
