package metrics

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
)

const InstanceIDLabel = "agenthive.io/instance-id"
const CapabilityLabel = "agenthive.io/capability"

// MetricsSource supplies one cluster-wide snapshot per call.
type MetricsSource interface {
	ListPods(context.Context, time.Time) ([]PodUsage, error)
}
type PodUsage struct {
	InstanceID, Component string
	Namespace, Name       string
	Labels                map[string]string
	Containers            []ContainerUsage
	Sandbox               *SandboxUsage
}
type SandboxUsage struct {
	CPUMillicores, MemoryBytes int64
	PodCount                   int
	Namespaces                 []string
	CPULimit, MemoryLimit      int64
}
type ContainerUsage struct {
	Name, Pod                                        string
	CPUMillicores, MemoryBytes                       int64
	CPURequest, CPULimit, MemoryRequest, MemoryLimit int64
}
type Attribution struct{ InstanceID, Component string }

func Attribute(pod *corev1.Pod, namespaceLabels map[string]string) (Attribution, bool) {
	if pod == nil || pod.Namespace == "" {
		return Attribution{}, false
	}
	if namespaceLabels[CapabilityLabel] == "k8s-sandbox" {
		return Attribution{}, false
	}
	id := pod.Labels[InstanceIDLabel]
	if id == "" {
		id = namespaceLabels[InstanceIDLabel]
	}
	if id == "" {
		return Attribution{}, false
	}
	component := pod.Labels["agenthive.io/component"]
	if component == "" {
		component = pod.Labels["app.kubernetes.io/component"]
	}
	if component == "" {
		name := strings.ToLower(pod.Name)
		app := strings.ToLower(pod.Labels["app"])
		ownerName := ""
		for _, owner := range pod.OwnerReferences {
			switch owner.Kind {
			case "StatefulSet":
				component = "agent"
			case "Job":
				ownerName = strings.ToLower(owner.Name)
				switch {
				case strings.HasSuffix(ownerName, "-clone-repo"):
					component = "clone-job"
				case strings.HasSuffix(ownerName, "-task"):
					component = "task"
				default:
					component = "other"
				}
			case "ReplicaSet", "Deployment":
				ownerName = strings.ToLower(owner.Name)
				if strings.Contains(ownerName, "buildkitd") || strings.Contains(app, "buildkitd") {
					component = "buildkit"
				} else {
					component = "other"
				}
			}
			if component != "" {
				break
			}
		}
		if component == "" {
			switch {
			case strings.Contains(name, "buildkit") || strings.Contains(app, "buildkit"):
				component = "buildkit"
			case strings.Contains(name, "clone") || strings.Contains(app, "clone"):
				component = "clone-job"
			case strings.Contains(name, "task") || strings.Contains(app, "task"):
				component = "task"
			case pod.Labels["agenthive.io/role"] == "agent" || strings.HasPrefix(name, "opencode-") || strings.HasPrefix(name, "claude-") || strings.HasPrefix(name, "codex-"):
				component = "agent"
			default:
				component = "other"
			}
		}
	}
	return Attribution{id, component}, true
}

// MaxBuckets retains the largest value in each time bucket, preserving spikes.
func MaxBuckets(in []Sample, target int) []Sample {
	if target < 1 || len(in) <= target {
		return append([]Sample(nil), in...)
	}
	ordered := append([]Sample(nil), in...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Time.Before(ordered[j].Time) })
	first, last := ordered[0].Time, ordered[len(ordered)-1].Time
	span := last.Sub(first)
	if span <= 0 {
		return ordered[:1]
	}
	buckets := make(map[int]Sample)
	for _, s := range ordered {
		b := int(float64(s.Time.Sub(first)) / float64(span) * float64(target-1))
		old, ok := buckets[b]
		if !ok || s.CPUMillicores > old.CPUMillicores || s.MemoryBytes > old.MemoryBytes {
			if ok {
				if s.CPUMillicores < old.CPUMillicores {
					s.CPUMillicores = old.CPUMillicores
				}
				if s.MemoryBytes < old.MemoryBytes {
					s.MemoryBytes = old.MemoryBytes
				}
			}
			buckets[b] = s
		}
	}
	keys := make([]int, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	out := make([]Sample, 0, len(keys))
	for _, k := range keys {
		out = append(out, buckets[k])
	}
	return out
}

// Cleanup only operates after a synced cache and a successful agent list.
func (s Store) Cleanup(cacheSynced, listSucceeded bool, existing map[string]bool, now time.Time) (int, error) {
	if !cacheSynced || !listSucceeded {
		return 0, nil
	}
	entries, err := os.ReadDir(s.Dir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	removed := 0
	utc := now.UTC()
	retentionCutoff := time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -7)
	for _, entry := range entries {
		if !entry.IsDir() || !idPattern.MatchString(entry.Name()) {
			continue
		}
		path := filepath.Join(s.Dir, entry.Name())
		if !existing[entry.Name()] {
			if err := os.RemoveAll(path); err != nil {
				return removed, err
			}
			log.Printf("metrics: removed history of deleted agent %s", entry.Name())
			removed++
			continue
		}
		files, err := os.ReadDir(path)
		if err != nil {
			return removed, err
		}
		for _, file := range files {
			if file.IsDir() || !dayPattern.MatchString(file.Name()) {
				continue
			}
			day, err := time.Parse("2006-01-02.jsonl", file.Name())
			if err == nil && day.Before(retentionCutoff) {
				if err := os.Remove(filepath.Join(path, file.Name())); err != nil {
					return removed, err
				}
				log.Printf("metrics: removed expired day file for agent %s: %s", entry.Name(), file.Name())
			}
		}
	}
	return removed, nil
}

func ValidateRange(v string) (time.Duration, error) {
	switch v {
	case "1h":
		return time.Hour, nil
	case "6h":
		return 6 * time.Hour, nil
	case "24h":
		return 24 * time.Hour, nil
	case "7d":
		return 7 * 24 * time.Hour, nil
	default:
		return 0, fmt.Errorf("range must be 1h, 6h, 24h, or 7d")
	}
}
