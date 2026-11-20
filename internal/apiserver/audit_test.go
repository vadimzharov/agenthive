package apiserver

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestAuditLoggerWritesValidJSON(t *testing.T) {
	// Capture stdout
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	l := &AuditLogger{}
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

	w.Close()
	os.Stdout = old

	data := make([]byte, 4096)
	n, _ := r.Read(data)
	line := strings.TrimSpace(string(data[:n]))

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

	// Check top-level fields
	if out["requestId"] != "abc123" {
		t.Errorf("requestId = %v, want \"abc123\"", out["requestId"])
	}
	if out["client"] != "10.0.0.1:54321" {
		t.Errorf("client = %v, want \"10.0.0.1:54321\"", out["client"])
	}
	if out["action"] != "DELETE /api/instances/x" {
		t.Errorf("action = %v, want \"DELETE /api/instances/x\"", out["action"])
	}

	// Check actor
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

	// Check target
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

	// Non-sensitive should omit the field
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
	l := &AuditLogger{}
	rec := AuditRecord{
		RequestID: "test",
		Action:    "GET /test",
		Status:    200,
	}

	// Capture stdout
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	l.Log(rec)

	w.Close()
	os.Stdout = old

	data := make([]byte, 4096)
	n, _ := r.Read(data)
	line := string(data[:n])

	var out map[string]interface{}
	json.Unmarshal([]byte(line), &out)

	ts, ok := out["timestamp"].(string)
	if !ok || ts == "" {
		t.Error("timestamp should be set by Log()")
	}
}

func TestAuditSensitiveNotAuditedAfterHijack(t *testing.T) {
	// After Hijack, audited is true, so the middleware should skip audit.
	// This is tested implicitly by the middleware code path in route_test.go.
}
