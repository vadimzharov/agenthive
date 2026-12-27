package apiserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSurfaceSignedValuesArePurposeBound(t *testing.T) {
	key := []byte("surface-test-signing-key-which-is-long-enough")
	now := time.Now().Add(time.Hour).Unix()
	values := []any{
		surfaceStateClaims{Purpose: "state", Host: "one.example", Value: "state-value", Expiry: now},
		surfaceCodeClaims{Purpose: "code", Host: "one.example", InstanceID: "agent-one", Part: "terminal", Subject: "local:alice", Path: "/", StateHash: "hash", Expiry: now},
		surfaceSessionClaims{Purpose: "session", Host: "one.example", InstanceID: "agent-one", Part: "terminal", Subject: "local:alice", Role: "user", Expiry: now},
	}
	for i, value := range values {
		token, err := signSurfaceValue(key, value)
		if err != nil {
			t.Fatal(err)
		}
		for j := range values {
			if i == j {
				continue
			}
			var purpose string
			switch j {
			case 0:
				var got surfaceStateClaims
				if verifySurfaceValue(key, token, &got) == nil {
					purpose = got.Purpose
				}
			case 1:
				var got surfaceCodeClaims
				if verifySurfaceValue(key, token, &got) == nil {
					purpose = got.Purpose
				}
			case 2:
				var got surfaceSessionClaims
				if verifySurfaceValue(key, token, &got) == nil {
					purpose = got.Purpose
				}
			}
			want := []string{"state", "code", "session"}[j]
			if purpose == want {
				t.Errorf("signed value %d was accepted as purpose %q", i, want)
			}
		}
	}
}

func TestCodeServerGateResponseRequiredAndHidden(t *testing.T) {
	part := "surfaces:code-server:ide"
	for _, status := range []int{http.StatusOK, http.StatusSwitchingProtocols} {
		resp := &http.Response{StatusCode: status, Header: make(http.Header)}
		if err := checkCodeServerGateResponse(part, resp); !errors.Is(err, errCodeServerGateMissing) {
			t.Fatalf("status %d missing marker error = %v", status, err)
		}
	}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"X-Agenthive-Password-Check": []string{"1"}}}
	if err := checkCodeServerGateResponse(part, resp); err != nil || resp.Header.Get("X-AgentHive-Password-Check") != "" {
		t.Fatalf("supported response marker: err=%v headers=%v", err, resp.Header)
	}
	rec := httptest.NewRecorder()
	writeCodeServerGateError(rec)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "choose Password") || strings.Contains(strings.ToLower(rec.Body.String()), "password prompt") || rec.Header().Get("WWW-Authenticate") != "" {
		t.Fatalf("gate error response = %d %q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
}

func TestSurfaceSignedValuesRejectTabAndMainSessions(t *testing.T) {
	key := []byte("surface-test-signing-key-which-is-long-enough")
	proxyToken := MintProxyToken(key, "agent-one", "local:alice")
	mainSession := mintSession("alice", "fingerprint", key)
	for name, token := range map[string]string{"tab token": proxyToken, "main session": mainSession} {
		var claims surfaceSessionClaims
		if err := verifySurfaceValue(hmacSHA256(key, []byte("agenthive/surface-sign-in/v1")), token, &claims); err == nil {
			t.Errorf("%s was accepted as a surface session", name)
		}
	}
}

func TestValidSurfacePath(t *testing.T) {
	for _, path := range []string{"/", "/a?b=1", "/foo/bar", "/a//b"} {
		if !validSurfacePath(path) {
			t.Errorf("valid path rejected: %q", path)
		}
	}
	for _, path := range []string{"", "//other.example/", "/\\other", "/a/..\\other", "/bad\npath", "https://other.example/"} {
		if validSurfacePath(path) {
			t.Errorf("unsafe path accepted: %q", path)
		}
	}
}

func TestSetSurfacePublicURLRequiresHTTPSOrigin(t *testing.T) {
	server := &Server{}
	server.SetSurfacePublicURL("http://hive.example.com/path")
	if server.publicURL != "" || server.publicURLHost != "" {
		t.Fatal("HTTP public URL was accepted")
	}
	server.SetSurfacePublicURL("https://hive.example.com/path")
	if server.publicURL != "https://hive.example.com" || server.publicURLHost != "hive.example.com" {
		t.Fatalf("public URL = %q, host = %q", server.publicURL, server.publicURLHost)
	}
}

func TestSurfaceProxyResponseHeadersAreFiltered(t *testing.T) {
	response := &http.Response{Header: http.Header{}}
	response.Header.Add("Content-Security-Policy", "default-src 'self'")
	response.Header.Add("Content-Security-Policy", "script-src 'none'")
	response.Header.Set("Access-Control-Allow-Origin", "*")
	response.Header.Add("Set-Cookie", "agent-session=opaque; Path=/")
	response.Header.Add("Set-Cookie", "__Host-agenthive-session=blocked; Path=/")
	if err := modifySurfaceProxyResponse(response, ""); err != nil {
		t.Fatal(err)
	}
	policies := response.Header.Values("Content-Security-Policy")
	if len(policies) != 3 || policies[0] != "default-src 'self'" || policies[1] != "script-src 'none'" || policies[2] != "frame-ancestors 'none'" {
		t.Fatalf("CSP policies = %#v", policies)
	}
	if response.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS origin was forwarded")
	}
	cookies := response.Header.Values("Set-Cookie")
	if len(cookies) != 1 || cookies[0] != "agent-session=opaque; Path=/" {
		t.Fatalf("cookies = %#v", cookies)
	}
}

func TestSurfaceFramePolicyAllowsOnlyEligibleIDE(t *testing.T) {
	s := &Server{authMode: AuthModeLocal, publicURL: "https://agenthive.example.com"}
	ide := surfaceHostTarget{Host: "ide.example.com", Part: "surfaces:code-server:ide"}
	if got := s.surfaceFrameOrigin(context.Background(), ide); got != "https://agenthive.example.com" {
		t.Fatalf("IDE frame origin = %q", got)
	}
	for _, target := range []surfaceHostTarget{
		{Host: "tty.example.com", Part: "terminal"},
		{Host: "browser.example.com", Part: "browser"},
		{Host: "ui.example.com", Part: "web-ui"},
		{Host: "share.example.com", Part: "surfaces:web-share:share"},
		{Host: "ide.other.com", Part: "surfaces:code-server:ide"},
	} {
		if got := s.surfaceFrameOrigin(context.Background(), target); got != "" {
			t.Errorf("target %+v frame origin = %q, want empty", target, got)
		}
	}
	s.authMode = AuthModeNone
	if got := s.surfaceFrameOrigin(context.Background(), ide); got != "" {
		t.Fatalf("IDE frame origin with auth disabled = %q", got)
	}
}

func TestSurfaceFramePolicy(t *testing.T) {
	if got := surfaceFramePolicy(""); got != "frame-ancestors 'none'" {
		t.Fatalf("empty frame policy = %q", got)
	}
	if got := surfaceFramePolicy("https://agenthive.example.com"); got != "frame-ancestors 'self' https://agenthive.example.com" {
		t.Fatalf("IDE frame policy = %q", got)
	}
}

func TestMonitorSurfaceConnectionClosesAfterRevokedAccess(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	upgraded := make(chan net.Conn, 1)
	upgraded <- server
	done := make(chan struct{})
	go func() {
		monitorProxyAccessWithCheck(context.Background(), upgraded, time.Millisecond, time.Second, time.Second, func(context.Context) (bool, error) { return false, nil })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not close revoked connection")
	}
	if _, err := client.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection remains open")
	}
}

func TestMonitorSurfaceConnectionToleratesTemporaryErrors(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	upgraded := make(chan net.Conn, 1)
	upgraded <- server
	checks := 0
	done := make(chan struct{})
	go func() {
		monitorProxyAccessWithCheck(context.Background(), upgraded, time.Millisecond, time.Second, time.Second, func(context.Context) (bool, error) {
			checks++
			if checks == 1 {
				return false, errors.New("temporary")
			}
			return false, nil
		})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not close after definitive denial")
	}
	if checks < 2 {
		t.Fatalf("checks = %d, want retry after temporary error", checks)
	}
}

func TestFilterSurfaceCookiesRemovesAgentHiveCookies(t *testing.T) {
	got := filterSurfaceCookies("session=ok; __Host-agenthive-surface=secret; theme=dark")
	if got != "session=ok; theme=dark" {
		t.Fatalf("filtered cookies = %q", got)
	}
	if got := filterSurfaceCookies("__Host-agenthive-state=x"); got != "" {
		t.Fatalf("reserved cookie remained: %q", got)
	}
}

func TestRewriteSurfaceProxyRequestDropsCallerForwardedHeaders(t *testing.T) {
	base, _ := url.Parse("http://surface.internal.svc:80")
	in := httptest.NewRequest(http.MethodGet, "https://share.example/page", nil)
	in.Header.Set("Forwarded", "for=192.0.2.5")
	in.Header.Set("X-Forwarded-For", "192.0.2.5")
	in.Header.Set("X-Forwarded-Host", "evil.example")
	in.Header.Set("X-Forwarded-Proto", "http")
	in.Header.Set("Cookie", "session=ok; __Host-agenthive-surface=secret")
	out := in.Clone(in.Context())
	pr := &httputil.ProxyRequest{In: in, Out: out}
	rewriteSurfaceProxyRequest(pr, base, in.Host, "Basic dXNlcjpwYXNz", true)
	if out.Header.Get("X-Forwarded-For") != "" || out.Header.Get("Forwarded") != "" || out.Header.Get("X-Forwarded-Host") != in.Host || out.Header.Get("X-Forwarded-Proto") != "https" {
		t.Fatalf("forwarded headers = %#v", out.Header)
	}
	if got := out.Header.Get("Cookie"); got != "session=ok" {
		t.Fatalf("cookies = %q", got)
	}
	if out.Header.Get("Authorization") != "Basic dXNlcjpwYXNz" {
		t.Fatalf("upstream authorization = %q", out.Header.Get("Authorization"))
	}
}
