package apiserver

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuditLoggerWritesValidJSON(t *testing.T) {
	var buf bytes.Buffer
	l := NewAuditLogger(&buf)
	rec := AuditRecord{
		RequestID: "test-req-id",
		Client:    "127.0.0.1:12345",
		Action:    "POST /api/instances",
		Status:    201,
	}
	rec.Actor.Subject = "none:"
	rec.Actor.Role = "admin"
	rec.Actor.Via = "none"
	rec.Target.Kind = "instance"
	rec.Target.Name = "test-inst"

	l.Log(rec)

	line := strings.TrimSpace(buf.String())
	if line == "" {
		t.Fatal("audit line is empty")
	}

	var out map[string]interface{}
	if err := json.Unmarshal([]byte(line), &out); err != nil {
		t.Fatalf("audit line not valid JSON: %v", err)
	}

	if out["audit"] != true {
		t.Error("audit field should be true")
	}
	if out["requestId"] != "test-req-id" {
		t.Errorf("requestId = %v, want \"test-req-id\"", out["requestId"])
	}
	if out["status"].(float64) != 201 {
		t.Errorf("status = %v, want 201", out["status"])
	}
}

func TestAuditCascadeCarriesParentID(t *testing.T) {
	var buf bytes.Buffer
	NewAuditLogger(&buf).Log(AuditRecord{Action: "delete", ParentID: "parent-id"})
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["parentId"] != "parent-id" {
		t.Fatalf("parentId = %v, want parent-id", rec["parentId"])
	}
}

func TestAuditChildAndInstanceKeyMetadataExcludeSecrets(t *testing.T) {
	var buf bytes.Buffer
	rec := AuditRecord{Action: "instance-key:issue", Status: 202, ParentID: "parent-id", Reason: "orphan"}
	rec.Actor.Subject, rec.Actor.Role, rec.Actor.Via, rec.Actor.Instance = "system:child-ttl", "system", "internal", "child-agent"
	rec.Target.Kind, rec.Target.ID, rec.Target.Owner = "api-key", "key-id-only", "local:owner"
	NewAuditLogger(&buf).Log(rec)
	line := buf.String()
	for _, want := range []string{`"subject":"system:child-ttl"`, `"instance":"child-agent"`, `"parentId":"parent-id"`, `"owner":"local:owner"`, `"id":"key-id-only"`, `"reason":"orphan"`} {
		if !strings.Contains(line, want) {
			t.Errorf("audit line missing %s: %s", want, line)
		}
	}
	for _, forbidden := range []string{"secret-value", "sha256-hash", "digest"} {
		if strings.Contains(line, forbidden) {
			t.Errorf("audit line contains forbidden key material %q", forbidden)
		}
	}
}

func TestEmitAuditFields(t *testing.T) {
	rec := AuditRecord{
		RequestID: "abc123",
		Client:    "10.0.0.1:54321",
		Action:    "DELETE /api/instances/x",
		Status:    204,
	}
	rec.Actor.Subject = "none:"
	rec.Actor.Role = "admin"
	rec.Actor.Via = "none"
	rec.Target.Kind = "instance"
	rec.Target.Name = "x"

	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	var out map[string]interface{}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}

	if out["requestId"] != "abc123" {
		t.Errorf("requestId = %v, want \"abc123\"", out["requestId"])
	}
	if out["client"] != "10.0.0.1:54321" {
		t.Errorf("client = %v, want \"10.0.0.1:54321\"", out["client"])
	}
	if out["action"] != "DELETE /api/instances/x" {
		t.Errorf("action = %v, want \"DELETE /api/instances/x\"", out["action"])
	}

	actor, ok := out["actor"].(map[string]interface{})
	if !ok {
		t.Fatal("actor is not an object")
	}
	if actor["subject"] != "none:" {
		t.Errorf("actor.subject = %v, want \"none:\"", actor["subject"])
	}
	if actor["role"] != "admin" {
		t.Errorf("actor.role = %v, want \"admin\"", actor["role"])
	}
	if actor["via"] != "none" {
		t.Errorf("actor.via = %v, want \"none\"", actor["via"])
	}

	target, ok := out["target"].(map[string]interface{})
	if !ok {
		t.Fatal("target is not an object")
	}
	if target["kind"] != "instance" {
		t.Errorf("target.kind = %v, want \"instance\"", target["kind"])
	}
	if target["name"] != "x" {
		t.Errorf("target.name = %v, want \"x\"", target["name"])
	}
}

func TestSensitiveReadFlag(t *testing.T) {
	rec := AuditRecord{
		RequestID: "test",
		Action:    "GET /api/instances/x/shell",
		Status:    101,
		Sensitive: true,
	}

	data, _ := json.Marshal(rec)
	var out map[string]interface{}
	json.Unmarshal(data, &out)

	if out["sensitive"] != true {
		t.Error("sensitive flag should be present and true")
	}

	rec2 := AuditRecord{
		RequestID: "test",
		Action:    "GET /api/instances",
		Status:    200,
		Sensitive: false,
	}
	data2, _ := json.Marshal(rec2)
	var out2 map[string]interface{}
	json.Unmarshal(data2, &out2)

	if _, ok := out2["sensitive"]; ok && out2["sensitive"] != false {
		t.Error("sensitive should be false or omitted for non-sensitive reads")
	}
}

func TestAuditTimestamp(t *testing.T) {
	var buf bytes.Buffer
	l := NewAuditLogger(&buf)
	rec := AuditRecord{
		RequestID: "test",
		Action:    "GET /test",
		Status:    200,
	}

	l.Log(rec)

	line := strings.TrimSpace(buf.String())
	var out map[string]interface{}
	json.Unmarshal([]byte(line), &out)

	ts, ok := out["time"].(string)
	if !ok || ts == "" {
		t.Error("time should be set by Log()")
	}
}

func TestAuditNilWriter(t *testing.T) {
	l := NewAuditLogger(nil)
	rec := AuditRecord{
		RequestID: "test",
		Action:    "GET /test",
		Status:    200,
	}
	// Should not panic
	l.Log(rec)
}

func TestAuditSensitiveNotAuditedAfterHijack(t *testing.T) {
	// After Hijack, onStart is called once with 101.
	// The mutex in makeMiddleware ensures it's only called once even if
	// WriteHeader is also called afterward.
	var callCount int
	onStart := func(status int) {
		callCount++
	}
	sr := &statusResponseWriter{
		ResponseWriter: httptest.NewRecorder(),
		onStart:        onStart,
	}
	// Simulate Hijack calling onStart
	if sr.onStart != nil {
		sr.onStart(101)
	}
	// Simulate WriteHeader also trying to call onStart
	sr.recorded = true
	sr.WriteHeader(200)
	// WriteHeader should not call onStart since recorded is already true
	if callCount != 1 {
		t.Errorf("onStart called %d times, want 1", callCount)
	}
}
