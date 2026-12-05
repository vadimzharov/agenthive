package apiserver

import (
	"context"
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
