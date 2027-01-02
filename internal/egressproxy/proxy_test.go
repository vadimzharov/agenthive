package egressproxy

import (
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
}
