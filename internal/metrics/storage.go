// Package metrics collects and serves optional per-agent resource history.
package metrics

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

type Sample struct {
	Time          time.Time
	Pod           string
	Namespace     string
	PodCount      int
	Component     string
	Container     string
	CPUMillicores int64
	MemoryBytes   int64
	CPURequest    int64
	CPULimit      int64
	MemoryRequest int64
	MemoryLimit   int64
}

// MarshalJSON keeps the append-only history compact: unix seconds and short
// keys avoid repeating verbose field names on every container sample.
func (s Sample) MarshalJSON() ([]byte, error) {
	type wire struct {
		T int64  `json:"t"`
		P string `json:"p,omitempty"`
		O string `json:"o,omitempty"`
		C string `json:"c,omitempty"`
		U int64  `json:"u"`
		M int64  `json:"m"`
		R int64  `json:"r,omitempty"`
		L int64  `json:"l,omitempty"`
		Q int64  `json:"q,omitempty"`
		X int64  `json:"x,omitempty"`
		N string `json:"n,omitempty"`
		B int    `json:"b,omitempty"`
	}
	return json.Marshal(wire{s.Time.Unix(), s.Pod, s.Component, s.Container, s.CPUMillicores, s.MemoryBytes, s.CPURequest, s.CPULimit, s.MemoryRequest, s.MemoryLimit, s.Namespace, s.PodCount})
}

func (s *Sample) UnmarshalJSON(data []byte) error {
	type wire struct {
		T int64  `json:"t"`
		P string `json:"p"`
		O string `json:"o"`
		C string `json:"c"`
		U int64  `json:"u"`
		M int64  `json:"m"`
		R int64  `json:"r"`
		L int64  `json:"l"`
		Q int64  `json:"q"`
		X int64  `json:"x"`
		N string `json:"n"`
		B int    `json:"b"`
	}
	var w wire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	*s = Sample{Time: time.Unix(w.T, 0), Pod: w.P, Component: w.O, Container: w.C, CPUMillicores: w.U, MemoryBytes: w.M, CPURequest: w.R, CPULimit: w.L, MemoryRequest: w.Q, MemoryLimit: w.X, Namespace: w.N, PodCount: w.B}
	return nil
}

type storedContainer struct {
	Name          string `json:"c"`
	CPU           int64  `json:"u"`
	Memory        int64  `json:"m"`
	CPURequest    int64  `json:"r,omitempty"`
	CPULimit      int64  `json:"l,omitempty"`
	MemoryRequest int64  `json:"q,omitempty"`
	MemoryLimit   int64  `json:"x,omitempty"`
}
type storedTick struct {
	Time       int64             `json:"t"`
	Pod        string            `json:"p,omitempty"`
	Component  string            `json:"o,omitempty"`
	Namespace  string            `json:"n,omitempty"`
	PodCount   int               `json:"b,omitempty"`
	Containers []storedContainer `json:"c"`
}

type Store struct{ Dir string }

var idPattern = regexp.MustCompile(`^[bcdfghjklmnpqrstvwxz2456789]{12}$`)
var dayPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\.jsonl$`)

func (s Store) Append(id string, samples []Sample) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("invalid instance ID")
	}
	if len(samples) == 0 {
		return nil
	}
	dir := filepath.Join(s.Dir, id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, samples[0].Time.UTC().Format("2006-01-02")+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	ticks := make(map[string]*storedTick)
	for _, sample := range samples {
		key := fmt.Sprintf("%d/%s/%s", sample.Time.Unix(), sample.Pod, sample.Component)
		tick := ticks[key]
		if tick == nil {
			tick = &storedTick{Time: sample.Time.Unix(), Pod: sample.Pod, Component: sample.Component, Namespace: sample.Namespace, PodCount: sample.PodCount}
			ticks[key] = tick
		}
		tick.Containers = append(tick.Containers, storedContainer{sample.Container, sample.CPUMillicores, sample.MemoryBytes, sample.CPURequest, sample.CPULimit, sample.MemoryRequest, sample.MemoryLimit})
	}
	for _, tick := range ticks {
		if err := enc.Encode(tick); err != nil {
			return err
		}
	}
	return nil
}

func (s Store) Read(id string, since time.Time, maxBytes int64) ([]Sample, bool, error) {
	if !idPattern.MatchString(id) {
		return nil, false, fmt.Errorf("invalid instance ID")
	}
	dir := filepath.Join(s.Dir, id)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var out []Sample
	var parsed int64
	truncated := false
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.IsDir() || !dayPattern.MatchString(e.Name()) {
			continue
		}
		day, err := time.Parse("2006-01-02.jsonl", e.Name())
		if err != nil || day.Before(time.Date(since.UTC().Year(), since.UTC().Month(), since.UTC().Day(), 0, 0, 0, 0, time.UTC)) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, false, err
		}
		if parsed+info.Size() > maxBytes {
			truncated = true
			continue
		}
		parsed += info.Size()
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, false, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 4096), 1<<20)
		for sc.Scan() {
			var tick storedTick
			if json.Unmarshal(sc.Bytes(), &tick) == nil && tick.Containers != nil {
				ts := time.Unix(tick.Time, 0)
				if !ts.Before(since) {
					for _, c := range tick.Containers {
						out = append(out, Sample{Time: ts, Pod: tick.Pod, Component: tick.Component, Container: c.Name, CPUMillicores: c.CPU, MemoryBytes: c.Memory, CPURequest: c.CPURequest, CPULimit: c.CPULimit, MemoryRequest: c.MemoryRequest, MemoryLimit: c.MemoryLimit, Namespace: tick.Namespace, PodCount: tick.PodCount})
					}
				}
				continue
			}
			// Accept earlier compact per-container records during an in-place upgrade.
			var v Sample
			if json.Unmarshal(sc.Bytes(), &v) == nil && !v.Time.Before(since) {
				out = append(out, v)
			}
		}
		scanErr := sc.Err()
		f.Close()
		if scanErr != nil {
			return nil, false, scanErr
		}
	}
	return out, truncated, nil
}
