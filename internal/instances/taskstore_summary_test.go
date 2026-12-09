package instances

import (
	"errors"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// st.Tasks is newest first; the queue is FIFO.
func TestSetActiveTaskSummaryCountsQueued(t *testing.T) {
	st := &v1alpha1.AgentInstanceStatus{Tasks: []v1alpha1.AgentTaskRecord{
		{ID: "q2", Status: "Queued"},
		{ID: "q1", Status: "Queued"},
		{ID: "run", Status: "Running", Preview: "p"},
		{ID: "old", Status: "Succeeded"},
	}}
	setActiveTaskSummary(st)
	if st.ActiveTask == nil || st.ActiveTask.ID != "run" || st.ActiveTask.QueuedCount != 2 {
		t.Fatalf("summary = %#v, want run with 2 queued", st.ActiveTask)
	}
}

func TestSetActiveTaskSummaryQueuedOnlyShowsNextToRun(t *testing.T) {
	st := &v1alpha1.AgentInstanceStatus{Tasks: []v1alpha1.AgentTaskRecord{
		{ID: "q2", Status: "Queued"},
		{ID: "q1", Status: "Queued"},
		{ID: "old", Status: "Cancelled"},
	}}
	setActiveTaskSummary(st)
	if st.ActiveTask == nil || st.ActiveTask.ID != "q1" || st.ActiveTask.QueuedCount != 2 {
		t.Fatalf("summary = %#v, want q1 (oldest queued) with 2 queued", st.ActiveTask)
	}
}

func TestSetActiveTaskSummaryNone(t *testing.T) {
	st := &v1alpha1.AgentInstanceStatus{Tasks: []v1alpha1.AgentTaskRecord{{ID: "old", Status: "Succeeded"}}}
	setActiveTaskSummary(st)
	if st.ActiveTask != nil {
		t.Fatalf("summary = %#v, want nil", st.ActiveTask)
	}
}

func TestTaskRecordSessionLineageSurvivesCRRoundTrip(t *testing.T) {
	const sessionID = "11111111-2222-4333-8444-555555555555"
	status := []string{"Succeeded", "Succeeded", "Succeeded"}
	parents := []string{"", "0123456789abcdef", "fedcba9876543210"}
	ids := []string{"0123456789abcdef", "fedcba9876543210", "0011223344556677"}
	for i := range ids {
		got := taskRecordFromCR(v1alpha1.AgentTaskRecord{ID: ids[i], Status: status[i], SessionID: sessionID, ContinuedFrom: parents[i]})
		if got.SessionID != sessionID || got.Continuable != (sessionID != "") || got.ContinuedFrom != parents[i] {
			t.Fatalf("task %s lineage = (%t, %q), want (%t, %q)", ids[i], got.Continuable, got.ContinuedFrom, sessionID != "", parents[i])
		}
	}
}

func TestClaudeContinuationChainInheritsSessionAndWorkdir(t *testing.T) {
	parent := TaskRecord{ID: "0123456789abcdef", Status: "Succeeded", SessionID: "11111111-2222-4333-8444-555555555555", Workdir: "/workspace/tasks/original"}
	for _, id := range []string{"fedcba9876543210", "0011223344556677"} {
		req, err := continuationRequest(TaskRequest{Instructions: "continue"}, AgentClaude, parent)
		if err != nil {
			t.Fatalf("continuing %s: %v", parent.ID, err)
		}
		if req.sessionID != parent.SessionID || req.continuedFrom != parent.ID || req.Workdir != parent.Workdir {
			t.Fatalf("continuation request = %#v, want parent session/workdir/lineage", req)
		}
		parent = TaskRecord{ID: id, Status: "Succeeded", SessionID: req.sessionID, ContinuedFrom: req.continuedFrom, Workdir: req.Workdir}
	}
	if parent.ContinuedFrom != "fedcba9876543210" || parent.SessionID == "" {
		t.Fatalf("third task lineage = %#v", parent)
	}
	if _, err := continuationRequest(TaskRequest{}, AgentClaude, TaskRecord{ID: "old", Status: "Succeeded"}); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("legacy task continuation err = %v, want 409 sentinel", err)
	}
	if _, err := continuationRequest(TaskRequest{}, AgentClaude, TaskRecord{ID: "running", Status: "Running", SessionID: "sid"}); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("nonterminal task continuation err = %v, want 409 sentinel", err)
	}
}
