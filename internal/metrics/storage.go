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
	Time          time.Time `json:"t"`
	Pod           string    `json:"pod"`
	Component     string    `json:"component"`
	Container     string    `json:"container"`
	CPUMillicores int64     `json:"cpuMillicores"`
	MemoryBytes   int64     `json:"memoryBytes"`
	CPURequest    int64     `json:"cpuRequest,omitempty"`
	CPULimit      int64     `json:"cpuLimit,omitempty"`
	MemoryRequest int64     `json:"memoryRequest,omitempty"`
	MemoryLimit   int64     `json:"memoryLimit,omitempty"`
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
	for _, sample := range samples {
		if err := enc.Encode(sample); err != nil {
			return err
		}
	}
	return nil
}

func (s Store) Read(id string, since time.Time, maxBytes int64) ([]Sample, error) {
	if !idPattern.MatchString(id) {
		return nil, fmt.Errorf("invalid instance ID")
	}
	dir := filepath.Join(s.Dir, id)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Sample
	var parsed int64
	for _, e := range entries {
		if e.IsDir() || !dayPattern.MatchString(e.Name()) {
			continue
		}
		day, err := time.Parse("2006-01-02.jsonl", e.Name())
		if err != nil || day.Before(time.Date(since.UTC().Year(), since.UTC().Month(), since.UTC().Day(), 0, 0, 0, 0, time.UTC)) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		parsed += info.Size()
		if parsed > maxBytes {
			return nil, fmt.Errorf("metrics read exceeds parse limit")
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 4096), 1<<20)
		for sc.Scan() {
			var v Sample
			if json.Unmarshal(sc.Bytes(), &v) != nil {
				continue
			}
			if !v.Time.Before(since) {
				out = append(out, v)
			}
		}
		scanErr := sc.Err()
		f.Close()
		if scanErr != nil {
			return nil, scanErr
		}
	}
	return out, nil
}
