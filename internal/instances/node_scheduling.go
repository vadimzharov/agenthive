package instances

import (
	"context"
	"fmt"
)

// validateCreateNodeScheduling checks nodeSelector and tolerations on a
// CreateRequest. Rejects non-empty values when the setting is off, and
// validates the values themselves.
func (p *Provisioner) validateCreateNodeScheduling(ctx context.Context, req CreateRequest) error {
	allowed, err := p.agentSettings.GetAllowNodeScheduling(ctx)
	if err != nil {
		return err
	}
	if !allowed {
		if len(req.NodeSelector) > 0 || len(req.Tolerations) > 0 {
			return fmt.Errorf("nodeSelector and tolerations are not allowed (disabled in Settings)")
		}
		return nil
	}
	return validateNodeScheduling(req.NodeSelector, req.Tolerations)
}

// validateUpdateNodeScheduling checks nodeSelector and tolerations on an
// UpdateRequest. Rejects non-empty values when the setting is off.
func (p *Provisioner) validateUpdateNodeScheduling(ctx context.Context, req UpdateRequest) error {
	allowed, err := p.agentSettings.GetAllowNodeScheduling(ctx)
	if err != nil {
		return err
	}
	if !allowed {
		// Reject if the request tries to set non-empty values.
		if req.NodeSelector != nil && len(*req.NodeSelector) > 0 {
			return fmt.Errorf("nodeSelector and tolerations are not allowed (disabled in Settings)")
		}
		if req.Tolerations != nil && len(req.Tolerations) > 0 {
			return fmt.Errorf("nodeSelector and tolerations are not allowed (disabled in Settings)")
		}
		return nil
	}
	// When allowed, validate the values being set.
	ns := map[string]string(nil)
	if req.NodeSelector != nil {
		ns = *req.NodeSelector
	}
	return validateNodeScheduling(ns, req.Tolerations)
}

// effectiveNodeScheduling returns the node selector and tolerations that
// should actually be rendered: stored values when the setting is on,
// empty when it's off. Used by both buildValues and fingerprint.
func (p *Provisioner) effectiveNodeScheduling(ctx context.Context, spec StoredSpec) (map[string]string, []Toleration, error) {
	allowed, err := p.agentSettings.GetAllowNodeScheduling(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving node scheduling setting: %w", err)
	}
	if !allowed {
		return nil, nil, nil
	}
	return spec.NodeSelector, spec.Tolerations, nil
}

// effectiveNodeSelector returns the node selector for rendering: stored
// values when the setting is on, nil when off.
