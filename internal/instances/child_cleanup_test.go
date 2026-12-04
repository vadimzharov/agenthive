package instances

import (
	"errors"
	"testing"
	"time"
)

func TestSweepChildSpecsSelectionAndFailures(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	completed := now.Add(-24 * time.Hour)
	parent := StoredSpec{ID: "parent", Owner: "local:owner"}
	makeTask := func(id, status string, at time.Time) StoredSpec {
		return StoredSpec{ID: id, Name: id, Mode: "task", ParentID: parent.ID, TaskStatus: status, TaskCompletedAt: &at}
	}
	specs := []StoredSpec{
		parent,
		makeTask("boundary", "Succeeded", completed),
		makeTask("recent", "Succeeded", completed.Add(time.Nanosecond)),
		makeTask("succeeded", "Succeeded", completed.Add(-time.Second)),
		makeTask("failed", "Failed", completed.Add(-time.Second)),
		makeTask("running", "Running", completed.Add(-time.Hour)),
		{ID: "persistent", Mode: "persistent", ParentID: parent.ID},
		{ID: "protected", Mode: "task", ParentID: parent.ID, DeletionProtection: true},
		{ID: "orphan", Mode: "persistent", ParentID: "missing"},
		{ID: "orphan-protected", Mode: "task", ParentID: "missing", DeletionProtection: true},
	}
	var removed []string
	results := sweepChildSpecs(specs, now, 24*time.Hour, func(string) bool { return true }, func(spec StoredSpec, _, _ string) error {
		removed = append(removed, spec.ID)
		if spec.ID == "succeeded" {
			return errors.New("temporary delete failure")
		}
		return nil
	})
	want := []string{"boundary", "succeeded", "failed", "orphan"}
	if len(removed) != len(want) {
		t.Fatalf("removed = %v, want %v", removed, want)
	}
	for i := range want {
		if removed[i] != want[i] {
			t.Fatalf("removed = %v, want %v", removed, want)
		}
	}
	if len(results) != 4 || results[0].ParentOwner != parent.Owner || results[1].Err == nil || results[3].Reason != "orphan" {
		t.Fatalf("results = %#v, want owner and isolated failure", results)
	}
}

func TestSweepChildSpecsRemovesUnprotectedOrphans(t *testing.T) {
	specs := []StoredSpec{
		{ID: "task-orphan", Mode: "task", ParentID: "gone"},
		{ID: "persistent-orphan", Mode: "persistent", ParentID: "gone"},
		{ID: "protected-orphan", Mode: "task", ParentID: "gone", DeletionProtection: true},
		{ID: "root", Mode: "task"},
	}
	var removed []string
	results := sweepChildSpecs(specs, time.Now(), time.Hour, func(string) bool { return true }, func(spec StoredSpec, _, _ string) error {
		removed = append(removed, spec.ID)
		return nil
	})
	if len(removed) != 2 || removed[0] != "task-orphan" || removed[1] != "persistent-orphan" || len(results) != 2 || results[0].Reason != "orphan" || results[1].Reason != "orphan" {
		t.Fatalf("removed=%v results=%#v", removed, results)
	}
}

func TestFinishedChildTTLDefaultsOnInvalidSetting(t *testing.T) {
	for _, raw := range []string{"", "invalid", "0s", "-1h"} {
		if got := parseFinishedChildTTL(raw); got != 24*time.Hour {
			t.Errorf("parseFinishedChildTTL(%q) = %v, want 24h", raw, got)
		}
	}
	if got := parseFinishedChildTTL("2h"); got != 2*time.Hour {
		t.Errorf("parseFinishedChildTTL(2h) = %v, want 2h", got)
	}
}

func TestSweepChildSpecsKeepsUnconfirmedOrphansAndSkipsDeleting(t *testing.T) {
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	specs := []StoredSpec{
		// The parent's record exists but didn't decode, so it's missing
		// from the list: its child must not be deleted as an orphan.
		{ID: "live-parent-child", Mode: "persistent", ParentID: "undecodable"},
		{ID: "gone-parent-child", Mode: "persistent", ParentID: "gone"},
		{ID: "already-deleting", Mode: "task", ParentID: "gone", Deleting: true},
		{ID: "parent"},
		{ID: "finished-deleting", Mode: "task", ParentID: "parent", TaskStatus: "Succeeded", TaskCompletedAt: &old, Deleting: true},
	}
	var removed []string
	sweepChildSpecs(specs, now, time.Hour, func(id string) bool { return id == "gone" }, func(spec StoredSpec, _, _ string) error {
		removed = append(removed, spec.ID)
		return nil
	})
	if len(removed) != 1 || removed[0] != "gone-parent-child" {
		t.Fatalf("removed = %v, want only gone-parent-child", removed)
	}
}
