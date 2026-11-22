package apiserver

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestRunUpdateAllIsSequentialAndContinuesAfterFailure(t *testing.T) {
	specs := []*instances.StoredSpec{
		{ID: "first", Name: "first", Mode: "persistent"},
		{ID: "failed", Name: "failed", Mode: "persistent"},
		{ID: "last", Name: "last", Mode: "persistent"},
	}
	var called []string
	response := runUpdateAll(context.Background(), specs, false, func(_ context.Context, id string, restart bool) (*instances.Instance, error) {
		if restart {
			t.Fatal("bulk update unexpectedly requested restart")
		}
		called = append(called, id)
		if id == "failed" {
			return nil, errors.New("update failed")
		}
		return &instances.Instance{Spec: instances.StoredSpec{Name: id}}, nil
	})
	if !reflect.DeepEqual(called, []string{"first", "failed", "last"}) {
		t.Fatalf("update order = %v", called)
	}
	if response.Updated != 2 || response.Errors != 1 || len(response.Results) != 3 {
		t.Fatalf("response = %#v", response)
	}
	if response.Results[1].ID != "failed" || response.Results[1].Error != "update failed" {
		t.Fatalf("failed result = %#v", response.Results[1])
	}
}

func TestRunUpdateAllSkippedAgentsInResults(t *testing.T) {
	specs := []*instances.StoredSpec{
		{ID: "ok", Name: "ok", Mode: "persistent"},
		{ID: "task", Name: "task", Mode: "task"},
		{ID: "del", Name: "del", Mode: "persistent", Deleting: true},
		{ID: "prov", Name: "prov", Mode: "persistent", Provisioning: true},
	}
	response := runUpdateAll(context.Background(), specs, false, func(_ context.Context, id string, restart bool) (*instances.Instance, error) {
		return &instances.Instance{Spec: instances.StoredSpec{Name: id}}, nil
	})
	if response.Updated != 1 || response.Skipped != 3 || len(response.Results) != 4 {
		t.Fatalf("response = %#v", response)
	}
	if !response.Results[1].Skipped || response.Results[1].Reason != "task mode" {
		t.Fatalf("task result = %#v", response.Results[1])
	}
	if !response.Results[2].Skipped || response.Results[2].Reason != "deleting" {
		t.Fatalf("del result = %#v", response.Results[2])
	}
	if !response.Results[3].Skipped || response.Results[3].Reason != "provisioning" {
		t.Fatalf("prov result = %#v", response.Results[3])
	}
}

func TestFilterUpdateAllSpecsByOwner(t *testing.T) {
	specs := []*instances.StoredSpec{
		{ID: "alice", Owner: "local:alice"},
		{ID: "bob", Owner: "local:bob"},
	}
	if got := filterUpdateAllSpecs(specs, "admin", "local:admin"); !reflect.DeepEqual(got, specs) {
		t.Fatalf("admins got %#v, want all specs", got)
	}
	got := filterUpdateAllSpecs(specs, "user", "local:alice")
	if len(got) != 1 || got[0].ID != "alice" {
		t.Fatalf("user got %#v, want own instance", got)
	}
}
