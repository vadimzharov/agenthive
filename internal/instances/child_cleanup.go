package instances

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"
)

const defaultFinishedChildTTL = 24 * time.Hour

// ChildCleanupResult describes one cleanup request for audit logging.
type ChildCleanupResult struct {
	Child       StoredSpec
	ParentID    string
	ParentOwner string
	Reason      string
	Err         error
}

// SweepChildInstances applies the finishedChildTTL policy and removes
// unprotected orphan children. Fleet settings are read on every invocation.
func (p *Provisioner) SweepChildInstances(ctx context.Context, now time.Time) []ChildCleanupResult {
	ttl := defaultFinishedChildTTL
	if p.agentSettings != nil {
		settings, err := p.agentSettings.GetExtensionFleetSettings(ctx, "agenthive-access")
		if err != nil {
			log.Printf("child cleanup: reading fleet settings: %v", err)
		} else {
			raw := settings["finishedChildTTL"]
			ttl = parseFinishedChildTTL(raw)
			if raw != "" {
				parsed, parseErr := time.ParseDuration(raw)
				if parseErr != nil || parsed <= 0 {
					log.Printf("child cleanup: invalid finishedChildTTL %q; using 24h", raw)
				}
			}
		}
	}
	specs, err := p.store.List(ctx)
	if err != nil {
		log.Printf("child cleanup: listing instances: %v", err)
		return nil
	}
	// List skips records that don't decode, so a parent missing from it is
	// not proof the parent is gone: confirm with a direct read before
	// treating its children as orphans.
	parentGone := func(id string) bool {
		_, err := p.store.GetCR(ctx, id)
		return errors.Is(err, ErrNotFound)
	}
	return sweepChildSpecs(specs, now, ttl, parentGone, func(spec StoredSpec, reason string, parentOwner string) error {
		_, err := p.Delete(ctx, spec, false)
		return err
	})
}

func parseFinishedChildTTL(raw string) time.Duration {
	parsed, err := time.ParseDuration(raw)
	if err != nil || parsed <= 0 {
		return defaultFinishedChildTTL
	}
	return parsed
}

func sweepChildSpecs(specs []StoredSpec, now time.Time, ttl time.Duration, parentGone func(string) bool, remove func(StoredSpec, string, string) error) []ChildCleanupResult {
	if ttl <= 0 {
		ttl = defaultFinishedChildTTL
	}
	byID := make(map[string]StoredSpec, len(specs))
	for _, spec := range specs {
		byID[spec.ID] = spec
	}
	results := make([]ChildCleanupResult, 0)
	cutoff := now.Add(-ttl)
	for _, child := range specs {
		// Already being deleted: requesting it again every tick would only
		// repeat the audit record.
		if child.ParentID == "" || child.Deleting {
			continue
		}
		parent, parentExists := byID[child.ParentID]
		parentOwner := child.Owner
		if parentExists {
			parentOwner = parent.Owner
		}
		reason := ""
		if !parentExists {
			if !parentGone(child.ParentID) {
				continue
			}
			reason = "orphan"
		} else if child.DeletionProtection {
			continue
		} else if child.Mode == "task" && (child.TaskStatus == "Succeeded" || child.TaskStatus == "Failed") && child.TaskCompletedAt != nil && !child.TaskCompletedAt.After(cutoff) {
			reason = "finished-task"
		} else {
			continue
		}
		if child.DeletionProtection {
			log.Printf("child cleanup: protected orphan %s (%s) retained", child.Name, child.ID)
			continue
		}
		if parentExists && child.Mode == "persistent" {
			continue
		}
		result := ChildCleanupResult{Child: child, ParentID: child.ParentID, ParentOwner: parentOwner, Reason: reason}
		if err := remove(child, reason, parentOwner); err != nil {
			result.Err = fmt.Errorf("deleting child %s (%s): %w", child.Name, child.ID, err)
			log.Printf("child cleanup: %v", result.Err)
		}
		results = append(results, result)
	}
	return results
}
