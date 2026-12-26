package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func webShareInfo() []CapabilityInfo {
	return []CapabilityInfo{{
		ID: "web-share",
		Settings: []SettingSchema{
			{Key: "share", Type: "surface", Password: true, HostSuffix: "share"},
		},
	}}
}

func TestProtectedExtensionSurfaceResponseAndPasswordOmission(t *testing.T) {
	ctx := context.Background()
	capClient := newRendererClient(t, &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "web-share", Namespace: "agenthive"},
		Spec:       v1alpha1.AgentCapabilitySpec{DisplayName: "Web share", Settings: []v1alpha1.SettingSpec{{Key: "share", Type: "surface", Password: true}}, Agent: &v1alpha1.AgentSpec{Surfaces: []v1alpha1.SurfaceSpec{{Key: "share", Port: 8081, SignIn: &v1alpha1.SurfaceSignInSpec{Method: "basic"}}}}},
	})
	kube := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-agent-web-share-ext", Namespace: "hive-agent"},
		Data:       map[string][]byte{"surface-share-password": []byte("private-password")},
	})
	p := &Provisioner{k8s: kube, extensionRenderer: NewExtensionRenderer(capClient, "agenthive")}
	spec := StoredSpec{ID: "agent", Namespace: "hive-agent", Mode: "persistent", Capabilities: map[string]json.RawMessage{
		"web-share": json.RawMessage(`{"share":{"external":true,"host":"share.example","auth":"agenthive"}}`),
	}}
	urls := p.extensionSurfaceURLs(ctx, spec)
	if len(urls) != 1 || urls[0].Auth != "agenthive" || !urls[0].Password {
		t.Fatalf("surfaceUrls = %+v", urls)
	}
	if got := p.extensionSurfacePasswords(ctx, spec); len(got) != 0 {
		t.Fatalf("protected surface password leaked: %+v", got)
	}
}

func surfaceOf(t *testing.T, spec StoredSpec, capID, key string) map[string]interface{} {
	t.Helper()
	var obj map[string]map[string]interface{}
	if err := json.Unmarshal(spec.Capabilities[capID], &obj); err != nil {
		t.Fatalf("unmarshal %s: %v", capID, err)
	}
	return obj[key]
}

func TestFillExtensionSurfaceDefaultHosts(t *testing.T) {
	cases := []struct {
		name     string
		mode     string
		surface  string
		domain   string
		wantHost string
		wantErr  string
	}{
		{name: "external without host gets the default", surface: `{"external":true}`, domain: "example.com", wantHost: "hive-abc-share.example.com"},
		{name: "typed host is kept", surface: `{"external":true,"host":"files.example.org"}`, domain: "example.com", wantHost: "files.example.org"},
		{name: "not external stays without host", surface: `{"external":false}`, domain: "example.com", wantHost: ""},
		{name: "no domain is rejected", surface: `{"external":true}`, domain: "", wantErr: "capabilities.web-share.share.external needs a host"},
		{name: "task agents get nothing", mode: "task", surface: `{"external":true}`, domain: "example.com", wantHost: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{Namespace: "hive-abc", Mode: tc.mode, Capabilities: map[string]json.RawMessage{
				"web-share": json.RawMessage(`{"share":` + tc.surface + `}`),
			}}
			err := fillExtensionSurfaceDefaultHosts(&spec, nil, webShareInfo(), tc.domain)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			host, _ := surfaceOf(t, spec, "web-share", "share")["host"].(string)
			if host != tc.wantHost {
				t.Fatalf("host = %q, want %q", host, tc.wantHost)
			}
		})
	}
}

func TestFillExtensionSurfaceDefaultHostsCoreAndUnknown(t *testing.T) {
	// The core browser surface is filled by the core rule (#1193) with its
	// own suffix, never through an extension entry that happens to share
	// its ID.
	spec := StoredSpec{Namespace: "hive-abc", Capabilities: map[string]json.RawMessage{
		"browser": json.RawMessage(`{"web":{"external":true}}`),
		"unknown": json.RawMessage(`{"x":{"external":true}}`),
	}}
	infos := append(webShareInfo(), CapabilityInfo{ID: "browser", Settings: []SettingSchema{{Key: "web", Type: "surface", HostSuffix: "not-used"}}})
	if err := fillExtensionSurfaceDefaultHosts(&spec, nil, infos, "example.com"); err != nil {
		t.Fatal(err)
	}
	if host, _ := surfaceOf(t, spec, "browser", "web")["host"].(string); host != "hive-abc-browser.example.com" {
		t.Fatalf("core browser host = %q", host)
	}
	if string(spec.Capabilities["unknown"]) != `{"x":{"external":true}}` {
		t.Fatalf("unknown capability changed: %s", spec.Capabilities["unknown"])
	}
}

func TestFillExtensionSurfaceDefaultHostsLeavesUnchangedSurfaces(t *testing.T) {
	stored := map[string]json.RawMessage{"web-share": json.RawMessage(`{"share":{"external":true}}`)}
	spec := StoredSpec{Namespace: "hive-abc", Capabilities: map[string]json.RawMessage{
		"web-share": json.RawMessage(`{"share":{"external":true}}`),
	}}
	// No domain: an unchanged legacy surface must not fail the edit.
	if err := fillExtensionSurfaceDefaultHosts(&spec, stored, webShareInfo(), ""); err != nil {
		t.Fatalf("unchanged surface rejected: %v", err)
	}
	// With a domain: it doesn't silently gain a URL either.
	if err := fillExtensionSurfaceDefaultHosts(&spec, stored, webShareInfo(), "example.com"); err != nil {
		t.Fatal(err)
	}
	if host, _ := surfaceOf(t, spec, "web-share", "share")["host"].(string); host != "" {
		t.Fatalf("unchanged surface got host %q", host)
	}
	// Turning it on in this edit does get the default.
	stored = map[string]json.RawMessage{"web-share": json.RawMessage(`{"share":{"external":false}}`)}
	if err := fillExtensionSurfaceDefaultHosts(&spec, stored, webShareInfo(), "example.com"); err != nil {
		t.Fatal(err)
	}
	if host, _ := surfaceOf(t, spec, "web-share", "share")["host"].(string); host != "hive-abc-share.example.com" {
		t.Fatalf("host = %q", host)
	}
}

func TestExtensionSurfaceHostFields(t *testing.T) {
	requested := map[string]json.RawMessage{
		"web-share":   json.RawMessage(`{"share":{"external":true,"host":"files.example.org"}}`),
		"code-server": json.RawMessage(`{"ide":{"external":true,"host":"ide.example.org"}}`),
		"browser":     json.RawMessage(`{"web":{"external":true,"host":"b.example.org"}}`),
		"other":       json.RawMessage(`{"ui":{"external":true}}`),
	}
	got := extensionSurfaceHostFields(requested, nil)
	if len(got) != 1 || got[0] != "capabilities.web-share.share.host" {
		t.Fatalf("create fields = %v", got)
	}
	stored := map[string]json.RawMessage{"web-share": json.RawMessage(`{"share":{"external":true,"host":"files.example.org"}}`)}
	if got := extensionSurfaceHostFields(requested, stored); len(got) != 0 {
		t.Fatalf("unchanged host gated: %v", got)
	}
}

// TestFillCoreSurfaceDefaultHosts covers #1193: the browser's Web UI and
// opencode's separate terminal follow the extension-surface rule.
func TestFillCoreSurfaceDefaultHosts(t *testing.T) {
	cases := []struct {
		name      string
		agentType AgentType
		mode      string
		capID     string
		key       string
		surface   string
		stored    string
		domain    string
		wantHost  string
		wantErr   string
	}{
		{name: "browser external without host", capID: "browser", key: "web", surface: `{"external":true}`, domain: "example.com", wantHost: "hive-abc-browser.example.com"},
		{name: "browser empty host string", capID: "browser", key: "web", surface: `{"external":true,"host":""}`, domain: "example.com", wantHost: "hive-abc-browser.example.com"},
		{name: "browser already on, Web UI ticked now", capID: "browser", key: "web", surface: `{"external":true}`, stored: `{"web":{"external":false}}`, domain: "example.com", wantHost: "hive-abc-browser.example.com"},
		{name: "browser typed host kept", capID: "browser", key: "web", surface: `{"external":true,"host":"b.example.org"}`, domain: "example.com", wantHost: "b.example.org"},
		{name: "browser not external", capID: "browser", key: "web", surface: `{"external":false}`, domain: "example.com"},
		{name: "browser no domain rejected", capID: "browser", key: "web", surface: `{"external":true}`, wantErr: "capabilities.browser.web.external needs a host"},
		{name: "browser unchanged legacy value left alone", capID: "browser", key: "web", surface: `{"external":true}`, stored: `{"web":{"external":true}}`},
		{name: "browser on a task agent", mode: "task", capID: "browser", key: "web", surface: `{"external":true}`, domain: "example.com"},
		{name: "opencode terminal", agentType: AgentOpenCode, capID: "terminal", key: "tty", surface: `{"external":true}`, domain: "example.com", wantHost: "hive-abc-tty.example.com"},
		{name: "opencode terminal no domain", agentType: AgentOpenCode, capID: "terminal", key: "tty", surface: `{"external":true}`, wantErr: "capabilities.terminal.tty.external needs a host"},
		{name: "claude terminal untouched", agentType: AgentClaude, capID: "terminal", key: "tty", surface: `{"external":true}`, domain: "example.com"},
		{name: "codex terminal untouched", agentType: AgentCodex, capID: "terminal", key: "tty", surface: `{"external":true}`, domain: "example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agentType := tc.agentType
			if agentType == "" {
				agentType = AgentOpenCode
			}
			spec := StoredSpec{Namespace: "hive-abc", AgentType: agentType, Mode: tc.mode, Capabilities: map[string]json.RawMessage{
				tc.capID: json.RawMessage(`{"` + tc.key + `":` + tc.surface + `}`),
			}}
			var before map[string]json.RawMessage
			if tc.stored != "" {
				before = map[string]json.RawMessage{tc.capID: json.RawMessage(tc.stored)}
			}
			err := fillCoreSurfaceDefaultHosts(&spec, before, tc.domain)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			host, _ := surfaceOf(t, spec, tc.capID, tc.key)["host"].(string)
			if host != tc.wantHost {
				t.Fatalf("host = %q, want %q", host, tc.wantHost)
			}
		})
	}
}

// The filled host reaches the flat fields the routes are rendered from.
func TestCoreSurfaceDefaultHostReachesFlatFields(t *testing.T) {
	spec := StoredSpec{Namespace: "hive-abc", AgentType: AgentOpenCode, Capabilities: map[string]json.RawMessage{
		"browser":  json.RawMessage(`{"web":{"external":true}}`),
		"terminal": json.RawMessage(`{"tty":{"external":true}}`),
	}}
	if err := fillExtensionSurfaceDefaultHosts(&spec, nil, nil, "example.com"); err != nil {
		t.Fatal(err)
	}
	normalizeCapabilities(&spec)
	if spec.BrowserHost != "hive-abc-browser.example.com" {
		t.Fatalf("BrowserHost = %q", spec.BrowserHost)
	}
	if spec.OpencodeTerminalHost != "hive-abc-tty.example.com" {
		t.Fatalf("OpencodeTerminalHost = %q", spec.OpencodeTerminalHost)
	}
}
