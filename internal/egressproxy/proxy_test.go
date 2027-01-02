package egressproxy

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProxyRejectsUnsupportedRequests(t *testing.T) {
	h := (&Proxy{ClusterDomain: "cluster.local"}).Handler()
	for _, tc := range []struct {
		method, target string
		status         int
		body           string
	}{
		{"GET", "/", 400, "absolute http://"},
		{"GET", "https://example.com/a", 400, "use CONNECT"},
		{"GET", "ftp://example.com/a", 400, "only http://"},
		{"CONNECT", "127.0.0.1:443", 403, "refused addresses"},
	} {
		r := httptest.NewRequest(tc.method, tc.target, nil)
		if tc.method == "CONNECT" {
			r.Host = tc.target
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.body) {
			t.Errorf("%s %s => %d %q, want %d containing %q", tc.method, tc.target, w.Code, w.Body.String(), tc.status, tc.body)
		}
	}
	old := httptest.NewRequest("GET", "http://example.com", nil)
	old.ProtoMajor = 1
	old.ProtoMinor = 0
	w := httptest.NewRecorder()
	h.ServeHTTP(w, old)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "HTTP/1.1") {
		t.Fatalf("HTTP/1.0 response = %d %q", w.Code, w.Body.String())
	}
}

func TestProxyLogOmitsHTTPPathQueryAndBody(t *testing.T) {
	var output bytes.Buffer
	h := (&Proxy{LogWriter: &output}).Handler()
	r := httptest.NewRequest("POST", "http://localhost/private-path?token=query-secret", strings.NewReader("body-secret"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	for _, secret := range []string{"private-path", "query-secret", "body-secret"} {
		if strings.Contains(output.String(), secret) {
			t.Fatalf("log leaked %q: %s", secret, output.String())
		}
	}
	if !strings.Contains(output.String(), `"event":"refused"`) {
		t.Fatalf("missing refusal log: %s", output.String())
	}
}
