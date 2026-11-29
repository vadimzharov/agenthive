package instances

import (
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
