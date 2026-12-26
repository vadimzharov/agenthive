package apiserver

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/metrics"
)

type metricsSummaryPoint struct {
	T             time.Time `json:"t"`
	CPUMillicores int64     `json:"cpuMillicores"`
}

type metricsSummaryRow struct {
	ID                 string                `json:"id"`
	CPULimitMillicores int64                 `json:"cpuLimitMillicores"`
	CPU                []metricsSummaryPoint `json:"cpu"`
	Memory             metricsSummaryMemory  `json:"memory"`
	At                 time.Time             `json:"at"`
}

type metricsSummaryMemory struct {
	WorkingSetBytes int64 `json:"workingSetBytes"`
	LimitBytes      int64 `json:"limitBytes"`
}

func (s *Server) handleMetricsSummary(w http.ResponseWriter, r *http.Request) {
	m := s.metrics
	enabled, available := false, false
	if m != nil {
		enabled = m.Enabled
		status := m.Status(false)
		available, _ = status["available"].(bool)
	}
	rows := []metricsSummaryRow{}
	if enabled && available {
		list, err := s.provisioner.List(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		id := identityFromContext(r.Context())
		role := roleFromContext(r.Context())
		if id.Via == "api-key" && id.APIKeyScope == "instance" {
			children := make([]*instances.Instance, 0)
			for _, inst := range list {
				if inst.Spec.ParentID == id.Instance {
					children = append(children, inst)
				}
			}
			list, role = children, "user"
		}
		list = s.filterInstances(list, id, role)
		cutoff := time.Now().Add(-time.Hour)
		for _, inst := range list {
			samples := m.Recent(inst.Spec.ID, cutoff)
			row := metricsSummaryRow{ID: inst.Spec.ID, CPU: []metricsSummaryPoint{}}
			for _, sample := range samples {
				row.CPULimitMillicores = sample.CPULimit
				row.CPU = append(row.CPU, metricsSummaryPoint{T: sample.Time, CPUMillicores: sample.CPUMillicores})
				if sample.Time.After(row.At) {
					row.At = sample.Time
					row.Memory = metricsSummaryMemory{WorkingSetBytes: sample.MemoryBytes, LimitBytes: sample.MemoryLimit}
				}
			}
			rows = append(rows, row)
		}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"enabled": enabled, "available": available, "rows": rows})
}

func (s *Server) handleMetricsStatus(w http.ResponseWriter, r *http.Request) {
	m := s.metrics
	if m == nil {
		m = &metrics.Service{Source: "metrics-server", Interval: time.Minute}
	}
	writeJSON(w, http.StatusOK, m.Status(roleFromContext(r.Context()) == "admin"))
}

func metricsSampleKey(sample metrics.Sample) string {
	// History stores timestamps at second precision; use the same precision
	// when merging the in-memory last hour so a live sample isn't duplicated.
	return fmt.Sprintf("%d/%s/%s/%s", sample.Time.Unix(), sample.Namespace, sample.Pod, sample.Container)
}

// componentRank returns a sort priority for a metrics component name.
// Lower values sort first: agent/task, buildkit, sandbox, clone-job, then
// anything else by name.
func componentRank(component string) int {
	switch strings.ToLower(component) {
	case "agent", "task":
		return 0
	case "buildkit":
		return 1
	case "sandbox":
		return 2
	case "clone-job", "clone":
		return 3
	default:
		return 4
	}
}

// containerRank returns a sort priority for a container name.
// The "agent" container sorts first; others are sorted by name.
func containerRank(container string) int {
	if container == "agent" {
		return 0
	}
	return 1
}

func (s *Server) handleInstanceMetrics(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	period, err := metrics.ValidateRange(r.URL.Query().Get("range"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	m := s.metrics
	if m == nil || !m.Enabled {
		writeJSON(w, http.StatusOK, map[string]interface{}{"series": []interface{}{}, "available": false, "reason": "metrics are disabled"})
		return
	}
	samples, truncated, err := m.Store.Read(spec.ID, time.Now().Add(-period), 32<<20)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	cutoff := time.Now().Add(-period)
	seen := make(map[string]bool, len(samples))
	for _, sample := range samples {
		seen[metricsSampleKey(sample)] = true
	}
	for _, sample := range m.Recent(spec.ID, cutoff) {
		key := metricsSampleKey(sample)
		if !seen[key] {
			samples = append(samples, sample)
			seen[key] = true
		}
	}
	type key struct {
		Component string `json:"component"`
		Pod       string `json:"pod"`
		Container string `json:"container"`
		Namespace string `json:"namespace,omitempty"`
	}
	type point struct {
		T        time.Time `json:"t"`
		CPU      int64     `json:"cpuMillicores"`
		Memory   int64     `json:"memoryBytes"`
		PodCount *int      `json:"podCount,omitempty"`
	}
	type series struct {
		key
		Points   []point          `json:"points"`
		Requests map[string]int64 `json:"requests"`
		Limits   map[string]int64 `json:"limits"`
	}
	groups := map[key]*series{}
	for _, sample := range samples {
		k := key{sample.Component, sample.Pod, sample.Container, sample.Namespace}
		g := groups[k]
		if g == nil {
			g = &series{key: k}
			groups[k] = g
		}
		// Resource configuration can change while history is retained. Report
		// the latest observed requests and limits for this series.
		if len(g.Points) == 0 || !sample.Time.Before(g.Points[len(g.Points)-1].T) {
			g.Requests = map[string]int64{"cpuMillicores": sample.CPURequest, "memoryBytes": sample.MemoryRequest}
			g.Limits = map[string]int64{"cpuMillicores": sample.CPULimit, "memoryBytes": sample.MemoryLimit}
		}
		var podCount *int
		if sample.Component == "Sandbox" {
			count := sample.PodCount
			podCount = &count
		}
		g.Points = append(g.Points, point{sample.Time, sample.CPUMillicores, sample.MemoryBytes, podCount})
	}
	result := make([]*series, 0, len(groups))
	for _, g := range groups {
		if len(g.Points) > 500 {
			raw := make([]metrics.Sample, len(g.Points))
			for i, p := range g.Points {
				count := 0
				if p.PodCount != nil {
					count = *p.PodCount
				}
				raw[i] = metrics.Sample{Time: p.T, CPUMillicores: p.CPU, MemoryBytes: p.Memory, PodCount: count}
			}
			bucketed := metrics.MaxBuckets(raw, 500)
			g.Points = g.Points[:0]
			for _, p := range bucketed {
				var podCount *int
				if g.Component == "Sandbox" {
					count := p.PodCount
					podCount = &count
				}
				g.Points = append(g.Points, point{p.Time, p.CPUMillicores, p.MemoryBytes, podCount})
			}
		}
		result = append(result, g)
	}
	// Sort series so repeated requests return a stable order regardless of
	// Go map iteration: agent/task first, then buildkit, sandbox, clone-job,
	// then anything else by name; within a component the agent container
	// comes first, then others by name; ties break on namespace then pod.
	sort.Slice(result, func(i, j int) bool {
		ri, rj := componentRank(result[i].Component), componentRank(result[j].Component)
		if ri != rj {
			return ri < rj
		}
		if result[i].Component != result[j].Component {
			return result[i].Component < result[j].Component
		}
		ci, cj := containerRank(result[i].Container), containerRank(result[j].Container)
		if ci != cj {
			return ci < cj
		}
		if result[i].Container != result[j].Container {
			return result[i].Container < result[j].Container
		}
		if result[i].Namespace != result[j].Namespace {
			return result[i].Namespace < result[j].Namespace
		}
		return result[i].Pod < result[j].Pod
	})
	status := m.Status(false)
	writeJSON(w, http.StatusOK, map[string]interface{}{"series": result, "available": status["available"], "reason": status["reason"], "collecting": status["collecting"], "truncated": truncated})
}
