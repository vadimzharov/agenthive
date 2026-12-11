package metrics

import (
	"sync"
	"syscall"
	"time"
)

type Service struct {
	mu                sync.RWMutex
	availabilityKnown bool
	Enabled           bool
	Source            string
	Interval          time.Duration
	Store             Store
	Available         bool
	Reason            string
	LastCollection    *Collection
	LastCleanup       *Cleanup
	recent            map[string][]Sample
}

const recentPointLimit = 60

type Collection struct {
	At         time.Time `json:"at"`
	Agents     int       `json:"agents"`
	Containers int       `json:"containers"`
	DurationMs int64     `json:"durationMs"`
}
type Cleanup struct {
	At            time.Time `json:"at"`
	RemovedAgents int       `json:"removedAgents"`
}

func (s *Service) Status(admin bool) map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]interface{}{"enabled": s.Enabled, "source": s.Source, "interval": s.Interval.String(), "retention": "7d"}
	if s.Enabled {
		if s.availabilityKnown {
			out["available"] = s.Available
			if s.Reason != "" {
				out["reason"] = s.Reason
			}
		} else {
			out["collecting"] = true
		}
	}
	if !s.Enabled {
		delete(out, "available")
		delete(out, "reason")
		delete(out, "interval")
		delete(out, "retention")
	}
	if admin && s.Enabled {
		if s.LastCollection != nil {
			out["lastCollection"] = s.LastCollection
		}
		if s.LastCleanup != nil {
			out["lastCleanup"] = s.LastCleanup
		}
		var st syscall.Statfs_t
		if syscall.Statfs(s.Store.Dir, &st) == nil {
			out["storage"] = map[string]uint64{"usedBytes": (st.Blocks - st.Bfree) * uint64(st.Bsize), "sizeBytes": st.Blocks * uint64(st.Bsize)}
		}
	}
	return out
}

func (s *Service) updateAvailability(available bool, reason string) (changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed = !s.availabilityKnown || s.Available != available
	s.availabilityKnown = true
	s.Available = available
	s.Reason = reason
	return
}
func (s *Service) SetAvailability(available bool, reason string) {
	s.updateAvailability(available, reason)
}
func (s *Service) updateCollection(c *Collection) { s.mu.Lock(); s.LastCollection = c; s.mu.Unlock() }
func (s *Service) updateCleanup(c *Cleanup)       { s.mu.Lock(); s.LastCleanup = c; s.mu.Unlock() }
func (s *Service) isAvailable() bool              { s.mu.RLock(); defer s.mu.RUnlock(); return s.Available }

func (s *Service) RecordRecent(id string, samples []Sample, now time.Time) {
	// The Agents table needs only the primary agent container. Keeping one
	// sample per collection tick bounds this cache to 60 points per agent.
	var agent Sample
	found := false
	for _, sample := range samples {
		if sample.Component == "agent" && sample.Container == "agent" && (!found || sample.Time.After(agent.Time)) {
			agent = sample
			found = true
		}
	}
	if !found {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recent == nil {
		s.recent = map[string][]Sample{}
	}
	cutoff := now.Add(-time.Hour)
	kept := s.recent[id][:0]
	for _, sample := range s.recent[id] {
		if !sample.Time.Before(cutoff) {
			kept = append(kept, sample)
		}
	}
	kept = append(kept, agent)
	if len(kept) > recentPointLimit {
		kept = append([]Sample(nil), kept[len(kept)-recentPointLimit:]...)
	}
	s.recent[id] = kept
}

func (s *Service) Recent(id string, since time.Time) []Sample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Sample, 0, len(s.recent[id]))
	for _, sample := range s.recent[id] {
		if !sample.Time.Before(since) {
			out = append(out, sample)
		}
	}
	return out
}

func (s *Service) DropRecent(id string) {
	s.mu.Lock()
	delete(s.recent, id)
	s.mu.Unlock()
}

func (s *Service) pruneRecent(existing map[string]bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := now.Add(-time.Hour)
	for id, samples := range s.recent {
		if !existing[id] {
			delete(s.recent, id)
			continue
		}
		kept := samples[:0]
		for _, sample := range samples {
			if !sample.Time.Before(cutoff) {
				kept = append(kept, sample)
			}
		}
		if len(kept) == 0 {
			delete(s.recent, id)
		} else {
			s.recent[id] = kept
		}
	}
}
