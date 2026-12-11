package apiserver

import (
	"fmt"
	"net/http"
	"time"

	"github.com/vadimzharov/agenthive/internal/metrics"
)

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
	status := m.Status(false)
	writeJSON(w, http.StatusOK, map[string]interface{}{"series": result, "available": status["available"], "reason": status["reason"], "collecting": status["collecting"], "truncated": truncated})
}
