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

func TestCustomPodLabelsSettingsHandlers(t *testing.T) {
	settings := instances.NewAgentSettingsStore(fake.NewSimpleClientset(), testNS)
	s := &Server{agentSettings: settings}
	get := httptest.NewRecorder()
	s.handleGetCustomPodLabelsSettings(get, httptest.NewRequest(http.MethodGet, "/api/settings/custom-pod-labels", nil))
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), `"allowCustomPodLabels":false`) {
		t.Fatalf("default GET status=%d body=%s", get.Code, get.Body.String())
	}
	put := httptest.NewRequest(http.MethodPut, "/api/settings/custom-pod-labels", strings.NewReader(`{"allowCustomPodLabels":true}`))
	put = put.WithContext(context.Background())
	updated := httptest.NewRecorder()
	s.handleSetCustomPodLabelsSettings(updated, put)
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), `"allowCustomPodLabels":true`) {
		t.Fatalf("PUT status=%d body=%s", updated.Code, updated.Body.String())
	}
}
