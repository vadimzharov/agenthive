package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/metrics"
)

func TestMetricsSummaryVisibility(t *testing.T) {
	ts := newTestServer(t)
	specs := []instances.StoredSpec{
		{Name: "alice", ID: "bcdfghjklmnp", Namespace: "hive-a", AgentType: instances.AgentClaude, Owner: "local:alice"},
		{Name: "bob", ID: "qrstvwxz2456", Namespace: "hive-b", AgentType: instances.AgentClaude, Owner: "local:bob"},
	}
	for i, spec := range specs {
		if err := ts.store.Reserve(context.Background(), spec, "summary-test-"+string(rune('0'+i))); err != nil {
			t.Fatal(err)
		}
	}
	m := &metrics.Service{Enabled: true, Available: true}
	m.SetAvailability(true, "")
	now := time.Now()
	for _, spec := range specs {
		m.RecordRecent(spec.ID, []metrics.Sample{{Time: now, Component: "agent", Container: "agent", CPUMillicores: 20, MemoryBytes: 40, MemoryLimit: 100}}, now)
	}
	ts.SetMetricsService(m)
	call := func(subject, role string) []metricsSummaryRow {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/metrics/summary", nil).WithContext(withIdentity(context.Background(), Identity{Subject: subject}, role))
		rec := httptest.NewRecorder()
		ts.handleMetricsSummary(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("summary status=%d body=%s", rec.Code, rec.Body.String())
		}
		var response struct {
			Rows []metricsSummaryRow `json:"rows"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Rows
	}
	if got := call("local:alice", "user"); len(got) != 1 || got[0].ID != specs[0].ID {
		t.Fatalf("alice rows = %#v", got)
	}
	if got := call("local:bob", "user"); len(got) != 1 || got[0].ID != specs[1].ID {
		t.Fatalf("bob rows = %#v", got)
	}
	if got := call("local:admin", "admin"); len(got) != 2 {
		t.Fatalf("admin rows = %#v", got)
	}
}

func TestMetricsSummaryDisabled(t *testing.T) {
	ts := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/metrics/summary", nil).WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice"}, "user"))
	rec := httptest.NewRecorder()
	ts.handleMetricsSummary(rec, req)
	var response struct {
		Enabled, Available bool
		Rows               []metricsSummaryRow
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || response.Enabled || response.Available || len(response.Rows) != 0 {
		t.Fatalf("disabled summary status=%d response=%+v", rec.Code, response)
	}
}

func TestInstanceMetricsDeduplicatesStoredAndRecentTick(t *testing.T) {
	ts := newTestServer(t)
	spec := instances.StoredSpec{Name: "alice", ID: "bcdfghjklmnp", Namespace: "hive-a", AgentType: instances.AgentClaude, Owner: "local:alice"}
	if err := ts.store.Reserve(context.Background(), spec, "metrics-dedupe-test"); err != nil {
		t.Fatal(err)
	}
	tick := time.Now().Truncate(time.Second)
	sample := metrics.Sample{Time: tick, Pod: "agent-pod", Component: "agent", Container: "agent", CPUMillicores: 42}
	m := &metrics.Service{Enabled: true, Available: true, Store: metrics.Store{Dir: t.TempDir()}}
	if err := m.Store.Append(spec.ID, []metrics.Sample{sample}); err != nil {
		t.Fatal(err)
	}
	m.RecordRecent(spec.ID, []metrics.Sample{sample}, tick)
	ts.SetMetricsService(m)
	req := httptest.NewRequest(http.MethodGet, "/api/instances/"+spec.ID+"/metrics?range=1h", nil).WithContext(withIdentity(context.Background(), Identity{Subject: spec.Owner}, "user"))
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	ts.handleInstanceMetrics(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var response struct {
		Series []struct {
			Points []json.RawMessage `json:"points"`
		} `json:"series"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Series) != 1 || len(response.Series[0].Points) != 1 {
		t.Fatalf("series points = %#v, want one stored/recent point", response.Series)
	}
}
