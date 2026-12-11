package metrics

import (
	"testing"
	"time"
)

func TestRecentIsBoundedToAgentContainer(t *testing.T) {
	service := &Service{}
	base := time.Unix(100, 0)
	for i := 0; i < 75; i++ {
		at := base.Add(time.Duration(i) * time.Minute)
		service.RecordRecent("agent-id", []Sample{
			{Time: at, Component: "agent", Container: "agent", CPUMillicores: int64(i)},
			{Time: at, Component: "buildkit", Container: "buildkitd"},
		}, at)
	}
	got := service.Recent("agent-id", base)
	if len(got) != recentPointLimit {
		t.Fatalf("recent points = %d, want %d", len(got), recentPointLimit)
	}
	if got[0].CPUMillicores != 15 || got[len(got)-1].CPUMillicores != 74 {
		t.Fatalf("retained range = %d..%d, want 15..74", got[0].CPUMillicores, got[len(got)-1].CPUMillicores)
	}
}
