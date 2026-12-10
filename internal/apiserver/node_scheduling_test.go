package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
	"k8s.io/client-go/kubernetes/fake"
)

func TestNodeSchedulingSettingsHandlers(t *testing.T) {
	settings := instances.NewAgentSettingsStore(fake.NewSimpleClientset(), testNS)
	s := &Server{agentSettings: settings}
	put := httptest.NewRequest(http.MethodPut, "/api/settings/node-scheduling", strings.NewReader(`{"allowNodeScheduling":true}`))
	put = put.WithContext(context.Background())
	rec := httptest.NewRecorder()
	s.handleSetNodeSchedulingSettings(rec, put)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		AllowNodeScheduling bool `json:"allowNodeScheduling"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.AllowNodeScheduling {
		t.Fatal("PUT response did not enable node scheduling")
	}
	get := httptest.NewRequest(http.MethodGet, "/api/settings/node-scheduling", nil)
	out := httptest.NewRecorder()
	s.handleGetNodeSchedulingSettings(out, get)
	if out.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", out.Code, out.Body.String())
	}
	if err := json.Unmarshal(out.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.AllowNodeScheduling {
		t.Fatal("GET did not return saved value")
	}
}
