package instances

import (
	"testing"
	"time"
)

func TestTaskRecordsCRRoundTrip(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	exit := 3
	want := []TaskRecord{{ID: "task123", Status: "Running", CreatedAt: &now, RequestedBy: "local:alice", Preview: "write a test", Workdir: "/workspace/tasks/task123", TimeoutSeconds: 3600, PodUID: "pod-uid"}, {ID: "task122", Status: "Failed", CompletedAt: &now, ExitCode: &exit, EndedBy: "handoff", Reason: "task process disappeared"}}
	cr := specToCR(StoredSpec{ID: "instance123", Name: "agent", TaskRecords: want}, "agenthive")
	if cr.Status.ActiveTask == nil || cr.Status.ActiveTask.ID != "task123" {
		t.Fatalf("active task summary = %#v", cr.Status.ActiveTask)
	}
	got := crToSpec(cr).TaskRecords
	if len(got) != len(want) || got[0].ID != want[0].ID || got[0].Status != want[0].Status || got[0].RequestedBy != want[0].RequestedBy || got[0].TimeoutSeconds != want[0].TimeoutSeconds || got[1].ExitCode == nil || *got[1].ExitCode != exit || got[1].EndedBy != "handoff" || got[1].Reason != want[1].Reason {
		t.Fatalf("task records did not round trip: %#v", got)
	}
}

func TestEgressProxyAppliedComesFromStatus(t *testing.T) {
	cr := specToCR(StoredSpec{ID: "instance123", Name: "agent"}, "agenthive")
	cr.Status.EgressProxyApplied = true
	if got := crToSpec(cr).EgressProxyApplied; !got {
		t.Fatal("egress proxy applied status was not copied into StoredSpec")
	}
}
