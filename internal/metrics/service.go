package metrics

import (
	"syscall"
	"time"
)

type Service struct {
	Enabled        bool
	Source         string
	Interval       time.Duration
	Store          Store
	Available      bool
	Reason         string
	LastCollection *Collection
	LastCleanup    *Cleanup
}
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
	out := map[string]interface{}{"enabled": s.Enabled, "source": s.Source, "available": s.Enabled && s.Available, "reason": s.Reason, "interval": s.Interval.String(), "retention": "7d"}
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
