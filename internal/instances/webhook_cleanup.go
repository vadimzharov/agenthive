package instances

import (
	"context"
	"log"
	"sort"
	"time"
)

const maxFinishedWebhookAgents = 20

// SweepWebhookAgents removes expired or excess finished agents for one webhook.
// The store query is label-selected so unrelated instances are never scanned.
func (p *Provisioner) SweepWebhookAgents(ctx context.Context, webhookID string, now time.Time) {
	specs, err := p.store.ListWebhookSpecs(ctx, webhookID)
	if err != nil {
		log.Printf("webhook cleanup: listing agents for %s: %v", webhookID, err)
		return
	}
	finished := make([]StoredSpec, 0, len(specs))
	for _, spec := range specs {
		if spec.Deleting || (spec.TaskStatus != "Succeeded" && spec.TaskStatus != "Failed") || spec.TaskCompletedAt == nil {
			continue
		}
		finished = append(finished, spec)
	}
	sort.Slice(finished, func(i, j int) bool { return finished[i].TaskCompletedAt.Before(*finished[j].TaskCompletedAt) })
	remove := func(spec StoredSpec, reason string) {
		if spec.DeletionProtection {
			return
		}
		if _, err := p.Delete(ctx, spec, false); err != nil {
			log.Printf("webhook cleanup: deleting %s (%s): %v", spec.Name, spec.ID, err)
			return
		}
		log.Printf("webhook cleanup: removed %s (%s), webhook %s (%s)", spec.Name, spec.ID, webhookID, reason)
	}
	remaining := make([]StoredSpec, 0, len(finished))
	for _, spec := range finished {
		ttl, err := time.ParseDuration(spec.WebhookDeleteAfter)
		if err != nil || ttl <= 0 {
			ttl = 24 * time.Hour
		}
		if !spec.TaskCompletedAt.Add(ttl).After(now) {
			if spec.DeletionProtection {
				log.Printf("webhook cleanup: protected finished agent %s (%s) is past retention for webhook %s", spec.Name, spec.ID, webhookID)
				remaining = append(remaining, spec)
				continue
			}
			remove(spec, "retention deadline")
			continue
		}
		remaining = append(remaining, spec)
	}
	if len(remaining) <= maxFinishedWebhookAgents {
		return
	}
	excess := len(remaining) - maxFinishedWebhookAgents
	for _, spec := range remaining {
		if excess <= 0 {
			break
		}
		if spec.DeletionProtection {
			log.Printf("webhook cleanup: protected finished agent %s (%s) remains beyond retention cap for webhook %s", spec.Name, spec.ID, webhookID)
			continue
		}
		remove(spec, "finished-agent cap")
		excess--
	}
}
