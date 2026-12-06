package instances

import (
	"encoding/json"
	"strings"
	"testing"
)

func webShareInfo() []CapabilityInfo {
	return []CapabilityInfo{{
		ID: "web-share",
		Settings: []SettingSchema{
			{Key: "share", Type: "surface", Password: true, HostSuffix: "share"},
		},
	}}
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

func TestFillExtensionSurfaceDefaultHostsSkipsCoreAndUnknown(t *testing.T) {
	spec := StoredSpec{Namespace: "hive-abc", Capabilities: map[string]json.RawMessage{
		"browser": json.RawMessage(`{"web":{"external":true}}`),
		"unknown": json.RawMessage(`{"x":{"external":true}}`),
	}}
	infos := append(webShareInfo(), CapabilityInfo{ID: "browser", Settings: []SettingSchema{{Key: "web", Type: "surface", HostSuffix: "browser"}}})
	if err := fillExtensionSurfaceDefaultHosts(&spec, nil, infos, "example.com"); err != nil {
		t.Fatal(err)
	}
	if string(spec.Capabilities["browser"]) != `{"web":{"external":true}}` {
		t.Fatalf("core browser surface changed: %s", spec.Capabilities["browser"])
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
