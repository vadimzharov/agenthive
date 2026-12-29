package apiserver

import (
	"context"
	"encoding/json"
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
	_, hasAccess := spec.Capabilities["agenthive-access"]
	_, hasChat := spec.Capabilities["chat"]
	var settings struct {
		Children struct {
			Source    string   `json:"source"`
			Templates []string `json:"templates"`
		} `json:"children"`
	}
	_ = json.Unmarshal(spec.Capabilities["agenthive-access"], &settings)
	return InstanceKeyResolution{Owner: spec.Owner, Exists: true, Enabled: hasAccess || hasChat, HasAccess: hasAccess, HasChat: hasChat, ParentID: spec.ParentID, ChildrenSource: settings.Children.Source, ChildTemplates: settings.Children.Templates}, nil
}
