package egressproxy

import (
	"bytes"
	"context"
	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestProxyRejectsUnsupportedRequests(t *testing.T) {
	h := (&Proxy{ClusterDomain: "cluster.local", LogWriter: io.Discard, Registry: testRegistry()}).Handler()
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
	old := httptest.NewRequest("GET", "http://localhost", nil)
	old.ProtoMajor = 1
	old.ProtoMinor = 0
	w := httptest.NewRecorder()
	h.ServeHTTP(w, old)
	if w.Code != 403 {
		t.Fatalf("HTTP/1.0 request was not handled: %d %q", w.Code, w.Body.String())
	}
}

func TestIPv6AbsoluteURLWithoutPortParses(t *testing.T) {
	u, err := url.Parse("http://[2001:db8::1]/")
	if err != nil {
		t.Fatal(err)
	}
	target, err := parseURLTarget(u, "cluster.local")
	if err != nil {
		t.Fatal(err)
	}
	if target.Host != "2001:db8::1" || target.Port != 80 {
		t.Fatalf("target=%+v", target)
	}
}

func TestNewProxyRequiresRegistry(t *testing.T) {
	if _, err := NewProxy(Dialer{}, "cluster.local", nil, io.Discard); err == nil {
		t.Fatal("proxy constructed without registry")
	}
}

func TestProxyLogOmitsHTTPPathQueryAndBody(t *testing.T) {
	var output bytes.Buffer
	h := (&Proxy{LogWriter: &output, Registry: testRegistry()}).Handler()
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

func TestProxyLogsResolvedAddressForHTTP(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer origin.Close()
	address := strings.TrimPrefix(origin.URL, "http://")
	var output bytes.Buffer
	p := &Proxy{LogWriter: &output, Registry: testRegistry(), Dialer: Dialer{Resolver: &fakeResolver{answers: []netip.Addr{netip.MustParseAddr("8.8.8.8")}}, dialIP: func(ctx context.Context, _ netip.Addr, _ uint16) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}}}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "http://example.com/private-path?token=query-secret", nil)
	p.Handler().ServeHTTP(w, r)
	log := output.String()
	if !strings.Contains(log, `"event":"open"`) || !strings.Contains(log, `"event":"close"`) || !strings.Contains(log, `"address":"8.8.8.8"`) {
		t.Fatalf("missing resolved address lifecycle logs: %s", log)
	}
	if strings.Contains(log, "private-path") || strings.Contains(log, "query-secret") {
		t.Fatalf("log leaked request target: %s", log)
	}
}

func testRegistry() *Registry {
	r := NewRegistry()
	r.agents[netip.MustParseAddr("192.0.2.1")] = egressproxyapi.Agent{IP: netip.MustParseAddr("192.0.2.1"), AgentID: "test", Part: egressproxyapi.PartAgent}
	r.agents[netip.MustParseAddr("127.0.0.1")] = egressproxyapi.Agent{IP: netip.MustParseAddr("127.0.0.1"), AgentID: "test", Part: egressproxyapi.PartAgent}
	r.ready = true
	return r
}

func TestProxyHandlerRequiresRegistry(t *testing.T) {
	w := httptest.NewRecorder()
	(&Proxy{}).Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://example.com/", nil))
	if w.Code != 500 {
		t.Fatalf("status=%d", w.Code)
	}
}

func TestRefusedTargetsAreLoggedWithHostAndPort(t *testing.T) {
	for target, want := range map[string]struct {
		host string
		port uint16
	}{
		"kubernetes.default.svc:443":      {"kubernetes.default.svc", 443},
		"[fd00::1]:443":                   {"fd00::1", 443},
		"example.com:25":                  {"example.com", 25},
		"example.com:70000":               {"example.com", 0},
		"example.com":                     {"example.com", 0},
		strings.Repeat("a", 300) + ":443": {strings.Repeat("a", 253), 443},
	} {
		if host, port := splitForLog(target); host != want.host || port != want.port {
			t.Errorf("splitForLog(%q) = %q, %d; want %q, %d", target, host, port, want.host, want.port)
		}
	}
}
