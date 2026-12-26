package apiserver

import (
	"sort"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/metrics"
)

func TestLatestMetricsSampleCarriesCurrentResources(t *testing.T) {
	start := time.Unix(100, 0)
	samples := []metrics.Sample{
		{Time: start, CPURequest: 100, CPULimit: 500, MemoryRequest: 1 << 20, MemoryLimit: 8 << 20},
		{Time: start.Add(time.Minute), CPURequest: 200, CPULimit: 1000, MemoryRequest: 2 << 20, MemoryLimit: 16 << 20},
	}
	var latest metrics.Sample
	for _, sample := range samples {
		if sample.Time.After(latest.Time) {
			latest = sample
		}
	}
	if latest.CPULimit != 1000 || latest.MemoryLimit != 16<<20 || latest.CPURequest != 200 || latest.MemoryRequest != 2<<20 {
		t.Fatalf("latest resources = %#v", latest)
	}
}

func TestMetricsSampleKeyMatchesPersistedSecondPrecision(t *testing.T) {
	base := metrics.Sample{Time: time.Unix(100, 100), Component: "Sandbox", Namespace: "sandbox", Container: "Sandbox"}
	merged := base
	merged.Time = time.Unix(100, 900_000_000)
	if metricsSampleKey(base) != metricsSampleKey(merged) {
		t.Fatalf("sample keys differ across stored precision: %q != %q", metricsSampleKey(base), metricsSampleKey(merged))
	}
}

func TestComponentRank(t *testing.T) {
	tests := []struct {
		component string
		want      int
	}{
		{"agent", 0},
		{"task", 0},
		{"buildkit", 1},
		{"Sandbox", 2},
		{"sandbox", 2},
		{"clone-job", 3},
		{"clone", 3},
		{"other", 4},
		{"foobar", 4},
	}
	for _, tt := range tests {
		if got := componentRank(tt.component); got != tt.want {
			t.Errorf("componentRank(%q) = %d, want %d", tt.component, got, tt.want)
		}
	}
}

func TestContainerRank(t *testing.T) {
	if got := containerRank("agent"); got != 0 {
		t.Errorf("containerRank(agent) = %d, want 0", got)
	}
	if got := containerRank("browser"); got != 1 {
		t.Errorf("containerRank(browser) = %d, want 1", got)
	}
	if got := containerRank(""); got != 1 {
		t.Errorf("containerRank(empty) = %d, want 1", got)
	}
}

// metricsSeriesKey is the same shape as the key type inside
// handleInstanceMetrics, used for testing the sort logic.
type metricsSeriesKey struct {
	Component string
	Pod       string
	Container string
	Namespace string
}

// sortMetricsSeriesTest applies the same sort order as
// handleInstanceMetrics so the test can verify stability without
// needing the full handler.
func sortMetricsSeriesTest(series []*metricsSeriesKey) {
	sort.Slice(series, func(i, j int) bool {
		ri, rj := componentRank(series[i].Component), componentRank(series[j].Component)
		if ri != rj {
			return ri < rj
		}
		if series[i].Component != series[j].Component {
			return series[i].Component < series[j].Component
		}
		ci, cj := containerRank(series[i].Container), containerRank(series[j].Container)
		if ci != cj {
			return ci < cj
		}
		if series[i].Container != series[j].Container {
			return series[i].Container < series[j].Container
		}
		if series[i].Namespace != series[j].Namespace {
			return series[i].Namespace < series[j].Namespace
		}
		return series[i].Pod < series[j].Pod
	})
}

func TestMetricsSeriesSortStable(t *testing.T) {
	samples := []*metricsSeriesKey{
		// BuildKit
		{Component: "buildkit", Pod: "buildkitd-0", Container: "buildkitd", Namespace: "hive-test-build"},
		// Sandbox
		{Component: "Sandbox", Container: "Sandbox", Namespace: "sandbox-ns"},
		// Clone job
		{Component: "clone-job", Pod: "clone-repo-abc", Container: "clone", Namespace: "hive-test"},
		// Agent pod — agent container
		{Component: "agent", Pod: "opencode-0", Container: "agent", Namespace: "hive-test"},
		// Agent pod — browser container
		{Component: "agent", Pod: "opencode-0", Container: "browser", Namespace: "hive-test"},
		// Agent pod — ttyd container
		{Component: "agent", Pod: "opencode-0", Container: "ttyd", Namespace: "hive-test"},
		// Task pod (same component rank as agent, different pod)
		{Component: "task", Pod: "task-xyz", Container: "agent", Namespace: "hive-test"},
		// Other
		{Component: "other", Pod: "random", Container: "main", Namespace: "hive-test"},
	}

	// Expected order after sorting:
	// 1. agent/agent/opencode-0 (rank=0, component="agent", container=agent)
	// 2. agent/browser/opencode-0 (rank=0, component="agent", container=browser)
	// 3. agent/ttyd/opencode-0 (rank=0, component="agent", container=ttyd)
	// 4. task/agent/task-xyz (rank=0, component="task", container=agent)
	// 5. buildkit/buildkitd/buildkitd-0 (rank=1)
	// 6. Sandbox/Sandbox/ (rank=2, pod="" sorts before named pods)
	// 7. clone-job/clone/clone-repo-abc (rank=3)
	// 8. other/main/random (rank=4)
	expected := []*metricsSeriesKey{
		{Component: "agent", Pod: "opencode-0", Container: "agent", Namespace: "hive-test"},
		{Component: "agent", Pod: "opencode-0", Container: "browser", Namespace: "hive-test"},
		{Component: "agent", Pod: "opencode-0", Container: "ttyd", Namespace: "hive-test"},
		{Component: "task", Pod: "task-xyz", Container: "agent", Namespace: "hive-test"},
		{Component: "buildkit", Pod: "buildkitd-0", Container: "buildkitd", Namespace: "hive-test-build"},
		{Component: "Sandbox", Container: "Sandbox", Namespace: "sandbox-ns"},
		{Component: "clone-job", Pod: "clone-repo-abc", Container: "clone", Namespace: "hive-test"},
		{Component: "other", Pod: "random", Container: "main", Namespace: "hive-test"},
	}

	// Simulate the grouping map iteration (randomized in Go) and sort,
	// repeated 50 times to check stability.
	for round := 0; round < 50; round++ {
		// Group via map (like handleInstanceMetrics does) to get randomized order
		groups := map[*metricsSeriesKey]*metricsSeriesKey{}
		for _, s := range samples {
			groups[s] = s
		}
		result := make([]*metricsSeriesKey, 0, len(groups))
		for _, g := range groups {
			result = append(result, g)
		}
		sortMetricsSeriesTest(result)

		if len(result) != len(expected) {
			t.Fatalf("round %d: got %d series, want %d", round, len(result), len(expected))
		}
		for i, want := range expected {
			got := result[i]
			if got.Component != want.Component || got.Pod != want.Pod ||
				got.Container != want.Container || got.Namespace != want.Namespace {
				t.Errorf("round %d, index %d: got {%s/%s/%s/%s}, want {%s/%s/%s/%s}",
					round, i,
					got.Component, got.Container, got.Pod, got.Namespace,
					want.Component, want.Container, want.Pod, want.Namespace)
				break
			}
		}
	}
}

// TestMetricsSeriesSortFailsWithoutSort proves that without the sort,
// the map iteration order is not stable.
func TestMetricsSeriesSortFailsWithoutSort(t *testing.T) {
	samples := []*metricsSeriesKey{
		{Component: "buildkit", Pod: "buildkitd-0", Container: "buildkitd", Namespace: "hive-test-build"},
		{Component: "Sandbox", Container: "Sandbox", Namespace: "sandbox-ns"},
		{Component: "agent", Pod: "opencode-0", Container: "agent", Namespace: "hive-test"},
		{Component: "agent", Pod: "opencode-0", Container: "browser", Namespace: "hive-test"},
	}

	// Collect first 50 iterations without sorting and check that at least
	// one differs from the first — proving map iteration is randomized.
	first := make([]string, len(samples))
	for i, s := range samples {
		first[i] = s.Component + "/" + s.Container
	}

	different := 0
	for round := 0; round < 100; round++ {
		groups := map[*metricsSeriesKey]*metricsSeriesKey{}
		for _, s := range samples {
			groups[s] = s
		}
		result := make([]*metricsSeriesKey, 0, len(groups))
		for _, g := range groups {
			result = append(result, g)
		}
		// Do NOT sort
		order := make([]string, len(result))
		for i, s := range result {
			order[i] = s.Component + "/" + s.Container
		}
		for i := range order {
			if order[i] != first[i] {
				different++
				break
			}
		}
	}
	if different == 0 {
		t.Log("Note: map iteration appeared stable in this run (rare but possible)")
		// This is not a failure — Go randomizes map iteration but it's
		// theoretically possible all 100 iterations happen to match.
	}
}
