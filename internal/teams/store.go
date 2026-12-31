// Package teams stores AgentHive Team resources.
package teams

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

func ObjectName(id string) string { return "team-" + id }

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

var ErrNotFound = errors.New("team not found")
