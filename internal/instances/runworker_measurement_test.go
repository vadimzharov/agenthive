package instances

import (
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"
)

type simulatedCheck struct {
	index int
	start time.Duration
	end   time.Duration
}

// TestRunWorkerCapacityMeasurement is opt-in because every fake exec waits
// 100 ms. It models the old shared four-worker queue and the split queues.
func TestRunWorkerCapacityMeasurement(t *testing.T) {
	if os.Getenv("AGENTHIVE_RUN_WORKER_MEASURE") != "1" {
		t.Skip("set AGENTHIVE_RUN_WORKER_MEASURE=1 to run the simulated capacity measurement")
	}
	fmt.Println("agents,layout,median_end_late,worst_end_late,create_edit_wait,checks_per_second")
	for _, agents := range []int{25, 50, 100} {
		shared := simulateRunChecks(agents, 4, true)
		fmt.Printf("%d,shared,%s,%s,%s,%.1f\n", agents, shared.median, shared.worst, shared.crudWait, shared.rate)
		split := simulateRunChecks(agents, 8, false)
		fmt.Printf("%d,split,%s,%s,%s,%.1f\n", agents, split.median, split.worst, split.crudWait, split.rate)
	}
}

type simulatedMeasurement struct {
	median, worst, crudWait time.Duration
	rate                    float64
}

func simulateRunChecks(agents, workers int, shared bool) simulatedMeasurement {
	started := time.Now()
	jobs := make(chan int, agents+1)
	results := make(chan simulatedCheck, agents+1)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				start := time.Since(started)
				time.Sleep(100 * time.Millisecond) // fake task exec
				results <- simulatedCheck{index: index, start: start, end: time.Since(started)}
			}
		}()
	}
	for i := range agents {
		jobs <- i
	}
	if shared {
		jobs <- -1 // create/edit competes behind all run checks
	}
	close(jobs)
	go func() { wg.Wait(); close(results) }()
	ends := make([]time.Duration, agents)
	var crudWait, makespan time.Duration
	for result := range results {
		if result.index == -1 {
			crudWait = result.start
		} else {
			ends[result.index] = result.end
		}
		if result.end > makespan {
			makespan = result.end
		}
	}
	if !shared {
		crudWait = 0 // its independent four-worker queue is idle at submission
	}
	// End latency is measured from a simultaneous run end to completion of
	// the next normal check for that run.
	slices.Sort(ends)
	return simulatedMeasurement{
		median:   ends[len(ends)/2],
		worst:    ends[len(ends)-1],
		crudWait: crudWait,
		rate:     float64(agents) / makespan.Seconds(),
	}
}
