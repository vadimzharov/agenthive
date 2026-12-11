package imagebuilds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const ImageRecipesConfigMapName = "agenthive-image-recipes"

var (
	ErrNotFound      = errors.New("image recipe not found")
	ErrAlreadyExists = errors.New("image recipe already exists")
)

type Store struct {
	client    kubernetes.Interface
	namespace string
}

func (s *Store) Namespace() string { return s.namespace }

func NewStore(client kubernetes.Interface, namespace string) *Store {
	return &Store{client: client, namespace: namespace}
}

func seedByName(name string) (Recipe, bool) {
	for _, seed := range Seeds() {
		if seed.Name == name {
			return seed, true
		}
	}
	return Recipe{}, false
}

func decorate(recipe Recipe) Recipe {
	seed, builtIn := seedByName(recipe.Name)
	recipe.BuiltIn = builtIn
	recipe.Edited = builtIn && (recipe.Dockerfile != seed.Dockerfile || recipe.Description != seed.Description)
	return recipe
}

func (s *Store) Seed(ctx context.Context) error {
	cms := s.client.CoreV1().ConfigMaps(s.namespace)
	cm, err := cms.Get(ctx, ImageRecipesConfigMapName, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	data := make(map[string]string, len(Seeds()))
	for _, seed := range Seeds() {
		encoded, marshalErr := json.Marshal(seed)
		if marshalErr != nil {
			return marshalErr
		}
		data[seed.Name] = string(encoded)
	}
	if apierrors.IsNotFound(err) {
		_, err = cms.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: ImageRecipesConfigMapName, Namespace: s.namespace}, Data: data}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return s.Seed(ctx)
		}
		return err
	}
	if cm.Data == nil {
		cm.Data = make(map[string]string, len(data))
	}
	changed := false
	for name, recipe := range data {
		if _, exists := cm.Data[name]; !exists {
			cm.Data[name] = recipe
			changed = true
		}
	}
	if !changed {
		return nil
	}
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

func (s *Store) List(ctx context.Context) ([]Recipe, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, ImageRecipesConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return []Recipe{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]Recipe, 0, len(cm.Data))
	for key, raw := range cm.Data {
		var recipe Recipe
		if err := json.Unmarshal([]byte(raw), &recipe); err != nil {
			return nil, fmt.Errorf("decoding image recipe %q: %w", key, err)
		}
		if recipe.Name != key {
			return nil, fmt.Errorf("image recipe key %q does not match its name", key)
		}
		out = append(out, decorate(recipe))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Store) Get(ctx context.Context, name string) (Recipe, error) {
	cm, err := s.client.CoreV1().ConfigMaps(s.namespace).Get(ctx, ImageRecipesConfigMapName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return Recipe{}, ErrNotFound
	}
	if err != nil {
		return Recipe{}, err
	}
	raw, ok := cm.Data[name]
	if !ok {
		return Recipe{}, ErrNotFound
	}
	var recipe Recipe
	if err := json.Unmarshal([]byte(raw), &recipe); err != nil {
		return Recipe{}, fmt.Errorf("decoding image recipe %q: %w", name, err)
	}
	return decorate(recipe), nil
}

func (s *Store) Create(ctx context.Context, recipe Recipe) error {
	if err := ValidateRecipe(recipe); err != nil {
		return err
	}
	return s.mutate(ctx, func(data map[string]string) error {
		if _, exists := data[recipe.Name]; exists {
			return ErrAlreadyExists
		}
		return encodeRecipe(data, recipe)
	})
}

func (s *Store) Update(ctx context.Context, recipe Recipe) error {
	if err := ValidateRecipe(recipe); err != nil {
		return err
	}
	return s.mutate(ctx, func(data map[string]string) error {
		if _, exists := data[recipe.Name]; !exists {
			return ErrNotFound
		}
		return encodeRecipe(data, recipe)
	})
}

func (s *Store) Delete(ctx context.Context, name string) error {
	return s.mutate(ctx, func(data map[string]string) error {
		if _, exists := data[name]; !exists {
			return ErrNotFound
		}
		delete(data, name)
		return nil
	})
}

func (s *Store) Reset(ctx context.Context, name string) error {
	seed, ok := seedByName(name)
	if !ok {
		return ErrNotFound
	}
	return s.mutate(ctx, func(data map[string]string) error {
		if _, exists := data[name]; !exists {
			return ErrNotFound
		}
		return encodeRecipe(data, seed)
	})
}

func (s *Store) mutate(ctx context.Context, change func(map[string]string) error) error {
	cms := s.client.CoreV1().ConfigMaps(s.namespace)
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		cm, err := cms.Get(ctx, ImageRecipesConfigMapName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: ImageRecipesConfigMapName, Namespace: s.namespace}, Data: map[string]string{}}
			if err := change(cm.Data); err != nil {
				return err
			}
			_, err = cms.Create(ctx, cm, metav1.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		if err := change(cm.Data); err != nil {
			return err
		}
		_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}

func encodeRecipe(data map[string]string, recipe Recipe) error {
	encoded, err := json.Marshal(recipe)
	if err != nil {
		return err
	}
	data[recipe.Name] = string(encoded)
	return nil
}
