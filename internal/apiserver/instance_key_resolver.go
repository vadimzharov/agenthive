package apiserver

import (
	"context"
	"errors"

	"github.com/vadimzharov/agenthive/internal/instances"
)

type provisionerInstanceKeyResolver struct{ provisioner *instances.Provisioner }

// Phase 1 deliberately fails closed: lineage and capability state arrive in
// phase 2, while owner resolution already follows the current stored instance.
func (r provisionerInstanceKeyResolver) ResolveInstanceKey(ctx context.Context, id string) (InstanceKeyResolution, error) {
	spec, err := r.provisioner.GetStoredSpecByID(ctx, id)
	if errors.Is(err, instances.ErrNotFound) {
		return InstanceKeyResolution{Exists: false}, nil
	}
	if err != nil {
		return InstanceKeyResolution{}, err
	}
	return InstanceKeyResolution{Owner: spec.Owner, Exists: true, Enabled: false, ParentID: ""}, nil
}
