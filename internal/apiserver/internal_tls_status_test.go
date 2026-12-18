package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInternalTLSStatusNeverReturnsCertificateMaterial(t *testing.T) {
	s := &Server{}
	s.SetInternalTLSStatus(func(context.Context) map[string]interface{} {
		return map[string]interface{}{"mode": "cert-manager", "ready": false, "reason": "not ready", "phase": "overlap", "activeSource": "builtin", "activeSecret": "agenthive-internal-tls-active", "activeCAFingerprint": "fingerprint", "oldCAFingerprint": "old", "newCAFingerprint": "new", "startedAt": "", "publishedAt": "", "retireAt": ""}
	})
	r := httptest.NewRecorder()
	s.handleGetInternalTLSStatus(r, httptest.NewRequest("GET", "/api/settings/internal-tls-status", nil))
	if r.Code != 200 {
		t.Fatalf("status = %d", r.Code)
	}
	body := r.Body.String()
	for _, forbidden := range []string{"tls.crt", "tls.key", "ca.key", "BEGIN CERTIFICATE", "PRIVATE KEY"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("status leaked %q: %s", forbidden, body)
		}
	}
	for _, required := range []string{"activeSecret", "oldCAFingerprint", "publishedAt"} {
		if !strings.Contains(body, required) {
			t.Fatalf("status missing %q: %s", required, body)
		}
	}
}

func TestInternalTLSRotationRouteEmitsAuditRecord(t *testing.T) {
	var output bytes.Buffer
	s := newAuthTestServer()
	s.auditLogger = NewAuditLogger(&output)
	s.SetInternalTLSRotation(func(context.Context) (map[string]interface{}, string, error) {
		return map[string]interface{}{"phase": "overlap"}, "", nil
	})
	s.routes()
	r := httptest.NewRecorder()
	s.mux.ServeHTTP(r, httptest.NewRequest("POST", "/api/settings/internal-tls/rotate", nil))
	if r.Code != 202 {
		t.Fatalf("status=%d body=%s", r.Code, r.Body.String())
	}
	var record AuditRecord
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
		t.Fatalf("decode audit record: %v", err)
	}
	if record.Action != "POST /api/settings/internal-tls/rotate" || record.Status != 202 {
		t.Fatalf("audit record action=%q status=%d", record.Action, record.Status)
	}
}

func TestInternalTLSRotationHandlerReportsStableConflicts(t *testing.T) {
	for _, conflict := range []struct{ reason, message string }{
		{"switch_in_progress", "CA rotation is unavailable: a CA switch is already in progress"},
		{"cert_manager", "CA rotation is unavailable: cert-manager manages the in-cluster certificate"},
	} {
		t.Run(conflict.reason, func(t *testing.T) {
			s := &Server{}
			s.SetInternalTLSRotation(func(context.Context) (map[string]interface{}, string, error) { return nil, conflict.reason, nil })
			r := httptest.NewRecorder()
			s.handleRotateInternalTLS(r, httptest.NewRequest("POST", "/api/settings/internal-tls/rotate", nil))
			if r.Code != 409 || !strings.Contains(r.Body.String(), `"reason":"`+conflict.reason+`"`) || !strings.Contains(r.Body.String(), `"error":"`+conflict.message+`"`) {
				t.Fatalf("status=%d body=%s", r.Code, r.Body.String())
			}
		})
	}
	s := &Server{}
	s.SetInternalTLSRotation(func(context.Context) (map[string]interface{}, string, error) {
		return map[string]interface{}{"phase": "overlap"}, "", nil
	})
	r := httptest.NewRecorder()
	s.handleRotateInternalTLS(r, httptest.NewRequest("POST", "/api/settings/internal-tls/rotate", nil))
	if r.Code != 202 {
		t.Fatalf("success status = %d, body=%s", r.Code, r.Body.String())
	}
}

func TestInternalTLSRetireRouteEmitsAuditRecord(t *testing.T) {
	var output bytes.Buffer
	s := newAuthTestServer()
	s.auditLogger = NewAuditLogger(&output)
	s.SetInternalTLSRetire(func(context.Context) (map[string]interface{}, string, error) {
		return map[string]interface{}{"phase": "stable"}, "", nil
	})
	s.routes()
	r := httptest.NewRecorder()
	s.mux.ServeHTTP(r, httptest.NewRequest("POST", "/api/settings/internal-tls/retire", nil))
	if r.Code != 202 {
		t.Fatalf("status=%d body=%s", r.Code, r.Body.String())
	}
	var record AuditRecord
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
		t.Fatalf("decode audit record: %v", err)
	}
	if record.Action != "POST /api/settings/internal-tls/retire" || record.Status != 202 {
		t.Fatalf("audit record action=%q status=%d", record.Action, record.Status)
	}
}

func TestInternalTLSRetireHandlerReportsConflicts(t *testing.T) {
	for _, conflict := range []struct{ reason, message string }{
		{"not_retiring", "CA retirement is unavailable: no CA switch is waiting to retire the old CA"},
		{"cert_manager", "CA retirement is unavailable: cert-manager manages the in-cluster certificate"},
	} {
		t.Run(conflict.reason, func(t *testing.T) {
			s := &Server{}
			s.SetInternalTLSRetire(func(context.Context) (map[string]interface{}, string, error) { return nil, conflict.reason, nil })
			r := httptest.NewRecorder()
			s.handleRetireInternalTLS(r, httptest.NewRequest("POST", "/api/settings/internal-tls/retire", nil))
			if r.Code != 409 || !strings.Contains(r.Body.String(), `"reason":"`+conflict.reason+`"`) || !strings.Contains(r.Body.String(), `"error":"`+conflict.message+`"`) {
				t.Fatalf("status=%d body=%s", r.Code, r.Body.String())
			}
		})
	}
	s := &Server{}
	s.SetInternalTLSRetire(func(context.Context) (map[string]interface{}, string, error) {
		return map[string]interface{}{"phase": "stable"}, "", nil
	})
	r := httptest.NewRecorder()
	s.handleRetireInternalTLS(r, httptest.NewRequest("POST", "/api/settings/internal-tls/retire", nil))
	if r.Code != 202 {
		t.Fatalf("success status = %d, body=%s", r.Code, r.Body.String())
	}
}
