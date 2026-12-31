// Package teams stores AgentHive Team resources.
package teams

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var ErrNotInTeam = errors.New("agent is not in a team")

// Store reads teams through reader and uses writer for changes. Supplying a
// direct API reader for reader avoids stale membership checks when needed.
type Store struct {
	reader    client.Reader
	writer    client.Client
	namespace string
}

func NewStore(c client.Client, namespace string) *Store {
	return &Store{reader: c, writer: c, namespace: namespace}
}

// NewStoreWithReader permits callers to use an uncached reader for validation.
func NewStoreWithReader(writer client.Client, reader client.Reader, namespace string) *Store {
	if reader == nil {
		reader = writer
	}
	return &Store{reader: reader, writer: writer, namespace: namespace}
}

const objectPrefix = "team-"

func ObjectName(id string) string { return objectPrefix + id }

// IDFromObjectName returns the API ID from a persisted Team object name.
func IDFromObjectName(name string) string { return strings.TrimPrefix(name, objectPrefix) }

func ownerLockName(owner string) string {
	sum := sha256.Sum256([]byte(owner))
	return "agenthive-team-lock-" + hex.EncodeToString(sum[:])[:12]
}

// WithOwnerLock serializes changes to one owner's teams across replicas.
func (s *Store) WithOwnerLock(ctx context.Context, owner string, fn func() error) error {
	name := ownerLockName(owner)
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		lock := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: s.namespace}}
		err := s.writer.Create(ctx, lock)
		if err == nil {
			defer func() {
				_ = s.writer.Delete(context.WithoutCancel(ctx), lock, &client.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &lock.UID}})
			}()
			return fn()
		}
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("creating team owner lock: %w", err)
		}
		existing := &corev1.ConfigMap{}
		if err := s.reader.Get(ctx, types.NamespacedName{Namespace: s.namespace, Name: name}, existing); err != nil {
			if !apierrors.IsNotFound(err) {
				return fmt.Errorf("reading team owner lock: %w", err)
			}
		} else if !existing.CreationTimestamp.IsZero() && time.Since(existing.CreationTimestamp.Time) >= time.Minute {
			if err := s.writer.Delete(ctx, existing, &client.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &existing.UID}}); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
				return fmt.Errorf("removing stale team owner lock: %w", err)
			}
		}
		tick := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			tick.Stop()
			return ctx.Err()
		case <-deadline.C:
			tick.Stop()
			return ErrOwnerLocked
		case <-tick.C:
		}
	}
}

var ErrOwnerLocked = errors.New("team changes for this owner are locked; try again")

func (s *Store) ForAgent(ctx context.Context, agentID string) (*v1alpha1.Team, error) {
	list := &v1alpha1.TeamList{}
	if err := s.reader.List(ctx, list, client.InNamespace(s.namespace)); err != nil {
		return nil, fmt.Errorf("listing teams: %w", err)
	}
	for i := range list.Items {
		for _, agent := range list.Items[i].Spec.Agents {
			if agent.AgentID == agentID {
				return list.Items[i].DeepCopy(), nil
			}
		}
	}
	return nil, ErrNotInTeam
}

func (s *Store) List(ctx context.Context) ([]v1alpha1.Team, error) {
	list := &v1alpha1.TeamList{}
	if err := s.reader.List(ctx, list, client.InNamespace(s.namespace)); err != nil {
		return nil, fmt.Errorf("listing teams: %w", err)
	}
	sort.Slice(list.Items, func(i, j int) bool {
		if list.Items[i].Spec.Owner != list.Items[j].Spec.Owner {
			return list.Items[i].Spec.Owner < list.Items[j].Spec.Owner
		}
		return strings.ToLower(list.Items[i].Spec.Name) < strings.ToLower(list.Items[j].Spec.Name)
	})
	return list.Items, nil
}

func (s *Store) Get(ctx context.Context, id string) (*v1alpha1.Team, error) {
	team := &v1alpha1.Team{}
	if err := s.reader.Get(ctx, types.NamespacedName{Namespace: s.namespace, Name: ObjectName(id)}, team); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("getting team %q: %w", id, err)
	}
	return team, nil
}

func (s *Store) Put(ctx context.Context, team *v1alpha1.Team) error {
	if team == nil || team.Name == "" || team.Spec.Owner == "" {
		return errors.New("team name and owner are required")
	}
	if team.Namespace == "" {
		team.Namespace = s.namespace
	}
	if err := s.writer.Create(ctx, team); err != nil {
		return fmt.Errorf("creating team: %w", err)
	}
	return nil
}

func (s *Store) Update(ctx context.Context, team *v1alpha1.Team) error {
	if team == nil || team.Name == "" || team.Spec.Owner == "" {
		return errors.New("team name and owner are required")
	}
	if err := s.writer.Update(ctx, team); err != nil {
		return fmt.Errorf("updating team: %w", err)
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, id string) error {
	team, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.writer.Delete(ctx, team); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting team %q: %w", id, err)
	}
	return nil
}

var ErrNotFound = errors.New("team not found")
