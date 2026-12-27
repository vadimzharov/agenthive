package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestInstanceEndpointsReturnResolvedDeliveryMode(t *testing.T) {
	s := newCatalogTestServer(t)
	ctx := context.Background()
	for _, spec := range []instances.StoredSpec{
		{Name: "image-agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "none:", AgentType: instances.AgentOpenCode, Mode: "persistent", ToolsDeliveryMode: "image-volume", ToolboxDisabled: true},
		{Name: "legacy-agent", ID: "bcdfghjklmnq", Namespace: "hive-bcdfghjklmnq", Owner: "none:", AgentType: instances.AgentOpenCode, Mode: "persistent"},
	} {
		if err := s.store.Reserve(ctx, spec, "request"); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		path string
		id   string
		want string
	}{
		{path: "/api/instances", id: "bcdfghjklmnp", want: "image-volume"},
		{path: "/api/instances", id: "bcdfghjklmnq", want: "copy"},
		{path: "/api/instances/bcdfghjklmnp", id: "bcdfghjklmnp", want: "image-volume"},
		{path: "/api/instances/bcdfghjklmnq", id: "bcdfghjklmnq", want: "copy"},
	} {
		t.Run(tc.path+"/"+tc.id, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			s.Server.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d: %s", tc.path, rec.Code, rec.Body.String())
			}
			var got string
			if tc.path == "/api/instances" {
				var list []instances.Instance
				if err := json.NewDecoder(rec.Body).Decode(&list); err != nil {
					t.Fatal(err)
				}
				for _, item := range list {
					if item.Spec.ID == tc.id {
						got = item.ToolsDeliveryMode
					}
				}
			} else {
				var item instances.Instance
				if err := json.NewDecoder(rec.Body).Decode(&item); err != nil {
					t.Fatal(err)
				}
				got = item.ToolsDeliveryMode
			}
			if got != tc.want {
				t.Fatalf("toolsDeliveryMode = %q, want %q", got, tc.want)
			}
		})
	}
}
