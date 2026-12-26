package apiserver

import (
	"math/rand"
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

func TestSortMetricsSeries(t *testing.T) {
	want := []metricsSeriesKey{
		{Component: "agent", Container: "agent", Namespace: "hive-a", Pod: "opencode-01-0"},
		{Component: "agent", Container: "agent", Namespace: "hive-a", Pod: "opencode-01-1"},
		{Component: "agent", Container: "browser", Namespace: "hive-a", Pod: "opencode-01-0"},
		{Component: "task", Container: "agent", Namespace: "hive-a", Pod: "task-1"},
		{Component: "buildkit", Container: "buildkitd", Namespace: "hive-a-build", Pod: "buildkitd-0"},
		{Component: "Sandbox", Container: "Sandbox", Namespace: "hive-a-sandbox"},
		{Component: "clone-job", Container: "clone", Namespace: "hive-a", Pod: "clone-1"},
		{Component: "another", Container: "main", Namespace: "hive-a", Pod: "x"},
		{Component: "other", Container: "main", Namespace: "hive-a", Pod: "x"},
		{Component: "other", Container: "main", Namespace: "hive-b", Pod: "a"},
	}
	for round := range 50 {
		series := make([]*metricsSeries, 0, len(want))
		for _, i := range rand.Perm(len(want)) {
			series = append(series, &metricsSeries{metricsSeriesKey: want[i]})
		}
		sortMetricsSeries(series)
		for i, s := range series {
			if s.metricsSeriesKey != want[i] {
				t.Fatalf("round %d, position %d: got %+v, want %+v", round, i, s.metricsSeriesKey, want[i])
			}
		}
	}
}
