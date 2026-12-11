package apiserver

import (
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
