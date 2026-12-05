package apiserver

import (
	"context"
	"errors"

	"github.com/vadimzharov/agenthive/internal/instances"
)

type provisionerInstanceKeyResolver struct{ provisioner *instances.Provisioner }

func (r provisionerInstanceKeyResolver) ResolveInstanceKey(ctx context.Context, id string) (InstanceKeyResolution, error) {
	spec, err := r.provisioner.GetStoredSpecByID(ctx, id)
	if errors.Is(err, instances.ErrNotFound) {
		return InstanceKeyResolution{Exists: false}, nil
	}
	if err != nil {
		return InstanceKeyResolution{}, err
	}
	_, enabled := spec.Capabilities["agenthive-access"]
	return InstanceKeyResolution{Owner: spec.Owner, Exists: true, Enabled: enabled, ParentID: spec.ParentID}, nil
}
