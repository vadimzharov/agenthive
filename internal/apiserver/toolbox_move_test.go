package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestRunMoveToolboxImageRereadsAndContinues(t *testing.T) {
	ids := []string{"first", "bad", "last", "stopped", "task", "provisioning", "deleting", "not-deployed", "off", "same", "already-following"}
	target := instances.HarnessToolImage{ID: "new-id", Name: "New", Repository: "tools", Tag: "v2"}
	readIDs, updateIDs, restarted := []string{}, []string{}, []string{}
	specs := map[string]*instances.StoredSpec{
		"first": {ID: "first", Name: "First", Owner: "local:alice"}, "bad": {ID: "bad", Name: "Bad"},
		"last": {ID: "last", Name: "Last"}, "stopped": {ID: "stopped", Name: "Stopped", Stopped: true},
		"task":              {ID: "task", Name: "Task", Mode: "task"},
		"provisioning":      {ID: "provisioning", Name: "Provisioning", Provisioning: true},
		"deleting":          {ID: "deleting", Name: "Deleting", Deleting: true},
		"not-deployed":      {ID: "not-deployed", Name: "Not deployed", Restored: "not-deployed"},
		"off":               {ID: "off", Name: "Off", ToolboxDisabled: true},
		"same":              {ID: "same", Name: "Same", ToolsImageRepository: "tools", ToolsImageTag: "v2"},
		"already-following": {ID: "already-following", Name: "Already following", FollowedToolboxImageID: "new-id", ToolsImageRepository: "tools", ToolsImageTag: "v2"},
	}
	response := runMoveToolboxImage(context.Background(), ids, target, true,
		func(_ context.Context, id string) (*instances.StoredSpec, error) {
			readIDs = append(readIDs, id)
			if id == "missing" {
				return nil, instances.ErrNotFound
			}
			return specs[id], nil
		},
		func(_ context.Context, spec *instances.StoredSpec, image instances.HarnessToolImage) (*instances.Instance, error) {
			updateIDs = append(updateIDs, spec.ID)
			if spec.ID == "bad" {
				return nil, errors.New("bad target tools")
			}
			return &instances.Instance{Spec: instances.StoredSpec{ID: spec.ID, Name: spec.Name}}, nil
		},
		func(_ context.Context, id string) (*instances.Instance, error) {
			restarted = append(restarted, id)
			return &instances.Instance{}, nil
		})
	if !reflect.DeepEqual(readIDs, ids) {
		t.Fatalf("read order = %v", readIDs)
	}
	if !reflect.DeepEqual(updateIDs, []string{"first", "bad", "last", "stopped", "same"}) {
		t.Fatalf("update order = %v", updateIDs)
	}
	if !reflect.DeepEqual(restarted, []string{"first", "last", "same"}) {
		t.Fatalf("restart order = %v", restarted)
	}
	if response.Updated != 4 || response.Skipped != 6 || response.Errors != 1 {
		t.Fatalf("response = %#v", response)
	}
	if !response.Results[3].Updated || response.Results[3].Restarted {
		t.Fatalf("stopped result = %#v", response.Results[3])
	}
	if response.Results[0].Owner != "local:alice" {
		t.Fatalf("owner in audit result = %q", response.Results[0].Owner)
	}
}

func TestRunMoveToolboxImageRestartFailureKeepsUpdated(t *testing.T) {
	spec := &instances.StoredSpec{ID: "agent", Name: "Agent"}
	response := runMoveToolboxImage(context.Background(), []string{"agent"}, instances.HarnessToolImage{ID: "target", Repository: "tools", Tag: "v2"}, true,
		func(context.Context, string) (*instances.StoredSpec, error) { return spec, nil },
		func(context.Context, *instances.StoredSpec, instances.HarnessToolImage) (*instances.Instance, error) {
			return &instances.Instance{Spec: *spec}, nil
		},
		func(context.Context, string) (*instances.Instance, error) { return nil, errors.New("restart failed") })
	if response.Updated != 1 || response.Errors != 1 || !response.Results[0].Updated || response.Results[0].Restarted || response.Results[0].Error != "restart failed" {
		t.Fatalf("response = %#v", response)
	}
	if toolboxUpdateErrorStatus(errors.New("missing required tool")) != http.StatusBadRequest || toolboxRestartErrorStatus(errors.New("restart failed")) != http.StatusInternalServerError {
		t.Fatal("move audit status does not match single update/restart behavior")
	}
}

func TestRunMoveToolboxImageUnknownIDIsError(t *testing.T) {
	response := runMoveToolboxImage(context.Background(), []string{"missing"}, instances.HarnessToolImage{}, false,
		func(context.Context, string) (*instances.StoredSpec, error) { return nil, instances.ErrNotFound },
		func(context.Context, *instances.StoredSpec, instances.HarnessToolImage) (*instances.Instance, error) {
			t.Fatal("update called")
			return nil, nil
		},
		func(context.Context, string) (*instances.Instance, error) { t.Fatal("restart called"); return nil, nil })
	if response.Errors != 1 || response.Results[0].ID != "missing" {
		t.Fatalf("response = %#v", response)
	}
}

func TestRunMoveToolboxImageMovesAgentWithoutStoredImageToDefault(t *testing.T) {
	spec := &instances.StoredSpec{ID: "defaulted", Name: "Defaulted"}
	response := runMoveToolboxImage(context.Background(), []string{spec.ID}, instances.HarnessToolImage{ID: "target", Repository: "tools", Tag: "v2"}, false,
		func(context.Context, string) (*instances.StoredSpec, error) { return spec, nil },
		func(context.Context, *instances.StoredSpec, instances.HarnessToolImage) (*instances.Instance, error) {
			return &instances.Instance{Spec: *spec}, nil
		},
		func(context.Context, string) (*instances.Instance, error) { t.Fatal("restart called"); return nil, nil })
	if response.Updated != 1 || response.Results[0].Skipped {
		t.Fatalf("response = %#v", response)
	}
}

func TestMoveToolboxImageRejectsEmptyIDsAndUnknownImage(t *testing.T) {
	s := newCatalogTestServer(t).Server
	for _, tc := range []struct {
		body string
		name string
	}{
		{`{"ids":[],"image":"Developer"}`, "empty ids"},
		{`{"ids":["agent"],"image":"missing"}`, "unknown image"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/api/instances/move-toolbox-image", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handleMoveToolboxImage(w, r)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400: %s", tc.name, w.Code, w.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s response: %v", tc.name, err)
		}
	}
}
