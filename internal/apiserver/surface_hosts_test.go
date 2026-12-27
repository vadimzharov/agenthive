package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	"k8s.io/apimachinery/pkg/types"
)

func TestNormalizeSurfaceHost(t *testing.T) {
	tests := map[string]string{
		"TTY.Example.COM.:443": "tty.example.com",
		"TTY.Example.COM.":     "tty.example.com",
		"":                     "",
	}
	for input, want := range tests {
		if got := normalizeSurfaceHost(input); got != want {
			t.Errorf("normalizeSurfaceHost(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSurfaceFrameOriginRequiresProtectedIDEWithoutAuthIssue(t *testing.T) {
	s := &Server{publicURL: "https://agenthive.example.com/path"}
	inst := &instances.Instance{
		SurfaceAuthAvailable: true,
		SurfaceURLs: []instances.SurfaceURL{
			{Capability: "code-server", Key: "ide", URL: "https://ide.example.com", Auth: "agenthive"},
			{Capability: "terminal", Key: "tty", URL: "https://tty.example.com", Auth: "agenthive"},
			{Capability: "code-server", Key: "ide", URL: "https://password.example.com", Auth: "password"},
			{Capability: "web-share", Key: "share", URL: "https://share.example.com", Auth: "agenthive"},
		},
	}
	s.setSurfaceFrameOrigins(inst, true)
	if got := inst.SurfaceURLs[0].FrameOrigin; got != "https://agenthive.example.com" {
		t.Fatalf("IDE frameOrigin = %q", got)
	}
	withoutConfirmedSignIn := &instances.Instance{
		SurfaceAuthAvailable: true,
		SurfaceURLs:          []instances.SurfaceURL{{Capability: "code-server", Key: "ide", URL: "https://ide.example.com", Auth: "agenthive"}},
	}
	s.setSurfaceFrameOrigins(withoutConfirmedSignIn, false)
	if got := withoutConfirmedSignIn.SurfaceURLs[0].FrameOrigin; got != "" {
		t.Fatalf("IDE without confirmed sign-in frameOrigin = %q", got)
	}
	for _, index := range []int{1, 2, 3} {
		if got := inst.SurfaceURLs[index].FrameOrigin; got != "" {
			t.Errorf("surface %d frameOrigin = %q, want omitted", index, got)
		}
	}

	inst.SurfaceAuthIssues = []instances.SurfaceAuthIssue{{Capability: "code-server", Key: "ide", Code: "host-conflict"}}
	inst.SurfaceURLs[0].FrameOrigin = ""
	s.setSurfaceFrameOrigins(inst, true)
	if got := inst.SurfaceURLs[0].FrameOrigin; got != "" {
		t.Fatalf("IDE with auth issue frameOrigin = %q, want omitted", got)
	}
}

func TestSameRegistrableDomain(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{name: "same registrable domain", a: "a.example.com", b: "b.example.com", want: true},
		{name: "different co uk registrable domains", a: "a.example.co.uk", b: "b.other.co.uk", want: false},
		{name: "private suffix tenants differ", a: "a.github.io", b: "b.github.io", want: false},
		{name: "private suffix same tenant", a: "a.github.io", b: "x.a.github.io", want: true},
		{name: "case and ports are ignored", a: "A.Example.COM:443", b: "b.example.com:8443", want: true},
		{name: "same IP matches", a: "192.0.2.1:443", b: "192.0.2.1", want: true},
		{name: "different IPs do not match", a: "192.0.2.1", b: "192.0.2.2", want: false},
		{name: "single label does not match", a: "agenthive", b: "agenthive", want: true},
		{name: "different single labels do not match", a: "agenthive", b: "ide", want: false},
		{name: "public suffix does not match", a: "com", b: "com", want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameRegistrableDomain(tc.a, tc.b); got != tc.want {
				t.Errorf("sameRegistrableDomain(%q, %q) = %t, want %t", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestSurfaceFrameOriginEligibilityCases(t *testing.T) {
	tests := []struct {
		name       string
		capability string
		key        string
		url        string
		auth       string
		available  bool
		issue      bool
		want       string
	}{
		{name: "protected IDE", capability: "code-server", key: "ide", url: "https://ide.example.com", auth: "agenthive", available: true, want: "https://agenthive.example.com"},
		{name: "password IDE", capability: "code-server", key: "ide", url: "https://ide.example.com", auth: "password", available: true},
		{name: "different domain IDE", capability: "code-server", key: "ide", url: "https://ide.other.com", auth: "agenthive", available: true},
		{name: "auth mode none", capability: "code-server", key: "ide", url: "https://ide.example.com", auth: "agenthive"},
		{name: "missing public URL", capability: "code-server", key: "ide", url: "https://ide.example.com", auth: "agenthive", available: true},
		{name: "host conflict", capability: "code-server", key: "ide", url: "https://ide.example.com", auth: "agenthive", available: true, issue: true},
		{name: "terminal", capability: "terminal", key: "tty", url: "https://tty.example.com", auth: "agenthive", available: true},
		{name: "browser", capability: "browser", key: "web", url: "https://browser.example.com", auth: "agenthive", available: true},
		{name: "opencode web UI", capability: "agent", key: "web-ui", url: "https://ui.example.com", auth: "agenthive", available: true},
		{name: "web share", capability: "web-share", key: "share", url: "https://share.example.com", auth: "agenthive", available: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			publicURL := "https://agenthive.example.com"
			if tc.name == "missing public URL" {
				publicURL = ""
			}
			inst := &instances.Instance{
				SurfaceAuthAvailable: tc.available,
				SurfaceURLs:          []instances.SurfaceURL{{Capability: tc.capability, Key: tc.key, URL: tc.url, Auth: tc.auth}},
			}
			if tc.issue {
				inst.SurfaceAuthIssues = []instances.SurfaceAuthIssue{{Capability: tc.capability, Key: tc.key, Code: "host-conflict"}}
			}
			s := &Server{publicURL: publicURL}
			s.setSurfaceFrameOrigins(inst, tc.name == "protected IDE")
			if got := inst.SurfaceURLs[0].FrameOrigin; got != tc.want {
				t.Errorf("frameOrigin = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSurfaceHostCacheCountsPasswordAndOtherSurfaceClaims(t *testing.T) {
	protected := instances.StoredSpec{
		ID: "protected", AgentType: instances.AgentClaude, IngressHost: "shared.example",
		Capabilities: map[string]json.RawMessage{"terminal": json.RawMessage(`{"tty":{"external":true,"host":"shared.example","auth":"agenthive"}}`)},
	}
	password := instances.StoredSpec{ID: "password", AgentType: instances.AgentClaude, IngressHost: "shared.example"}
	cache := buildSurfaceHostCache([]instances.StoredSpec{protected, password})
	entry := cache["shared.example"]
	if entry.Claims != 2 {
		t.Fatalf("shared host claims = %d, want both password and protected agents", entry.Claims)
	}
	if entry.Target.Spec.ID != protected.ID {
		t.Fatalf("protected target = %q, want %q", entry.Target.Spec.ID, protected.ID)
	}
}

func TestSurfaceHostCacheFindsProtectedOpencodeMainURL(t *testing.T) {
	spec := instances.StoredSpec{ID: "opencode", AgentType: instances.AgentOpenCode, IngressHost: "ui.example", IngressAuth: "agenthive"}
	entry := buildSurfaceHostCache([]instances.StoredSpec{spec})["ui.example"]
	if entry.Claims != 1 || entry.Target.Spec.ID != spec.ID || entry.Target.Part != "web-ui" {
		t.Fatalf("protected main URL cache entry = %+v", entry)
	}
}

func TestRestoredUnsupportedSurfaceAuthIsReported(t *testing.T) {
	s := newSurfaceTestServer(t)
	s.authMode = AuthModeLocal
	s.publicURL = "https://agenthive.example"
	s.publicURLHost = "agenthive.example"
	definition := &v1alpha1.AgentCapability{}
	key := types.NamespacedName{Namespace: ownershipTestNS, Name: "web-share"}
	if err := s.capabilityClient.Get(context.Background(), key, definition); err != nil {
		t.Fatal(err)
	}
	definition.Spec.Agent.Surfaces[0].SignIn = nil
	if err := s.capabilityClient.Update(context.Background(), definition); err != nil {
		t.Fatal(err)
	}
	if err := s.capabilityClient.Status().Update(context.Background(), definition); err != nil {
		t.Fatal(err)
	}
	spec := instances.StoredSpec{ID: "bcdfghjklmnp", AgentType: instances.AgentOpenCode, Capabilities: map[string]json.RawMessage{
		"web-share": json.RawMessage(`{"share":{"external":true,"host":"share.example","auth":"agenthive"}}`),
	}}
	inst := &instances.Instance{Spec: spec}
	s.addSurfaceAuthIssues(context.Background(), inst)
	if len(inst.SurfaceAuthIssues) != 1 || inst.SurfaceAuthIssues[0].Code != "sign-in-unsupported" || inst.SurfaceAuthIssues[0].Capability != "web-share" {
		t.Fatalf("unsupported restored auth issues = %+v", inst.SurfaceAuthIssues)
	}
	if inst.SurfaceAuthIssues[0].Reason == "" {
		t.Fatal("unsupported restored auth did not include a user-facing reason")
	}
}

func TestSurfaceHandlerReturnsServiceUnavailableOnCapabilityReadError(t *testing.T) {
	s := newSurfaceTestServer(t)
	s.authMode = AuthModeLocal
	s.publicURL = "https://agenthive.example"
	s.publicURLHost = "agenthive.example"
	spec := instances.StoredSpec{ID: "bcdfghjklmnp", Name: "share", AgentType: instances.AgentOpenCode, Capabilities: map[string]json.RawMessage{
		"web-share": json.RawMessage(`{"share":{"external":true,"host":"share.example","auth":"agenthive"}}`),
	}}
	s.surfaceHostCache = buildSurfaceHostCache([]instances.StoredSpec{spec})
	s.surfaceHostCacheAt = time.Now()
	s.capabilityClient = &failOnceCapabilityClient{Client: s.capabilityClient, fail: true}
	inst := &instances.Instance{Spec: spec}
	s.addSurfaceAuthIssues(context.Background(), inst)
	if len(inst.SurfaceAuthIssues) != 0 {
		t.Fatalf("transient read error was reported as an unsupported definition: %+v", inst.SurfaceAuthIssues)
	}
	s.capabilityClient.(*failOnceCapabilityClient).fail = true
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://share.example/", nil)
	s.SurfaceHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("surface response = %d %q, want 503", rec.Code, rec.Body.String())
	}
}
