package restore

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

const restorePass = "correct horse battery staple 42"

func makeBackup(t *testing.T, kind string, objects []map[string]interface{}) []byte {
	t.Helper()
	var out bytes.Buffer
	w, err := archive.NewWriter(&out, restorePass, archive.Manifest{Kind: archive.KindControlPlane, Namespace: "agenthive", Includes: &archive.Includes{SecretValues: true}})
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range objects {
		raw, _ := json.Marshal(object)
		name := object["metadata"].(map[string]interface{})["name"].(string)
		if err := w.AddJSON("objects/"+kind+"/"+name+".json", object); err != nil {
			t.Fatal(err)
		}
		_ = raw
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestLoadValidObject(t *testing.T) {
	data := makeBackup(t, "Secret", []map[string]interface{}{{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]interface{}{"name": "credential-a", "namespace": "agenthive"}, "data": map[string]interface{}{"token": "placeholder-value"}}})
	b, err := Load(bytes.NewReader(data), restorePass, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Objects) != 1 || b.Objects[0].GetName() != "credential-a" || !b.Manifest.Includes.SecretValues {
		t.Fatalf("loaded backup = %#v", b)
	}
}

func TestLoadSavedConfigAndWriteWithoutOverwrite(t *testing.T) {
	data := makeRawBackup(t, archive.Manifest{}, []rawEntry{{"files/saved-configs/nested/config.yaml", []byte("saved")}})
	b, err := Load(bytes.NewReader(data), restorePass, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.SavedConfigs) != 1 || b.SavedConfigs[0].Path != "nested/config.yaml" {
		t.Fatalf("saved configs %#v", b.SavedConfigs)
	}
	dir := t.TempDir()
	skipped, err := b.WriteSavedConfigs(dir)
	if err != nil || len(skipped) != 0 {
		t.Fatalf("write: skipped=%v err=%v", skipped, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested/config.yaml"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	skipped, err = b.WriteSavedConfigs(dir)
	if err != nil || len(skipped) != 1 || skipped[0] != "nested/config.yaml" {
		t.Fatalf("existing path: skipped=%v err=%v", skipped, err)
	}
}

func TestLoadSavedConfigEnforcesSizeLimits(t *testing.T) {
	data := makeRawBackup(t, archive.Manifest{}, []rawEntry{{"files/saved-configs/config", []byte("12345")}})
	if _, err := Load(bytes.NewReader(data), restorePass, Limits{ObjectBytes: 4}); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("Load error = %v", err)
	}
}

func TestLoadRejectsUnsafeSavedConfigPaths(t *testing.T) {
	for _, name := range []string{"", "../escape", "../../escape", "/absolute", "nested/../escape", `nested\escape`} {
		if safeSavedConfigPath(name) {
			t.Errorf("unsafe path %q accepted", name)
		}
	}
}

func TestLoadRejectsIdentityAndKeepsSecretOutOfErrors(t *testing.T) {
	data := makeBackup(t, "Secret", []map[string]interface{}{{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]interface{}{"name": "credential-a", "namespace": "elsewhere"}, "data": map[string]interface{}{"token": "placeholder-value"}}})
	_, err := Load(bytes.NewReader(data), restorePass, Limits{})
	if err == nil {
		t.Fatal("expected namespace mismatch")
	}
	if strings.Contains(err.Error(), "placeholder-value") {
		t.Fatalf("error leaked secret: %v", err)
	}
}

func TestLoadEnforcesLimits(t *testing.T) {
	data := makeBackup(t, "ConfigMap", []map[string]interface{}{{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]interface{}{"name": "agent-settings"}, "data": map[string]interface{}{"x": strings.Repeat("a", 100)}}})
	_, err := Load(bytes.NewReader(data), restorePass, Limits{ObjectBytes: 32})
	if err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("Load error = %v", err)
	}
}

type rawEntry struct {
	name string
	body []byte
}

func makeRawBackup(t *testing.T, m archive.Manifest, entries []rawEntry) []byte {
	t.Helper()
	var out bytes.Buffer
	if m.Kind == "" {
		m.Kind = archive.KindControlPlane
	}
	m.Namespace = "agenthive"
	w, err := archive.NewWriter(&out, restorePass, m)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o600, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if err := w.AddFile(hdr, bytes.NewReader(e.body)); err != nil {
			t.Fatalf("add %s: %v", e.name, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func secretJSON(kind, apiVersion, name string) []byte {
	return []byte(`{"apiVersion":"` + apiVersion + `","kind":"` + kind + `","metadata":{"name":"` + name + `"},"data":{"v":"Y3JlZGVudGlhbC1wcml2YXRlLXZhbHVl"},"stringData":{"v":"credential-private-value"}}`)
}

func TestLoadRefusesCraftedArchives(t *testing.T) {
	cm := func(name string) []byte { return secretJSON("ConfigMap", "v1", name) }
	cases := map[string]struct {
		manifest archive.Manifest
		entries  []rawEntry
		limits   Limits
	}{
		"kind outside the registry": {entries: []rawEntry{{"objects/ClusterRole/admin.json", secretJSON("ClusterRole", "rbac.authorization.k8s.io/v1", "admin")}}},
		"left-out kind":             {entries: []rawEntry{{"objects/Secret/agenthive-session-key.json", secretJSON("Secret", "v1", "agenthive-session-key")}}},
		"name not in the registry":  {entries: []rawEntry{{"objects/Secret/other.json", secretJSON("Secret", "v1", "other")}}},
		"dot-dot name":              {entries: []rawEntry{{"objects/ConfigMap/...json", cm("..")}}},
		"nested path":               {entries: []rawEntry{{"objects/ConfigMap/credential-a/b.json", cm("credential-a")}}},
		"entry outside objects":     {entries: []rawEntry{{"volumes/x.json", cm("credential-a")}}},
		"kind differs from path":    {entries: []rawEntry{{"objects/ConfigMap/credential-a.json", secretJSON("Secret", "v1", "credential-a")}}},
		"name differs from path":    {entries: []rawEntry{{"objects/ConfigMap/credential-a.json", cm("credential-b")}}},
		"wrong apiVersion":          {entries: []rawEntry{{"objects/ConfigMap/credential-a.json", secretJSON("ConfigMap", "v2", "credential-a")}}},
		"duplicate object": {entries: []rawEntry{
			{"objects/ConfigMap/credential-a.json", cm("credential-a")},
			{"objects/ConfigMap/credential-a.json", cm("credential-a")},
		}},
		"too many objects": {limits: Limits{Objects: 1}, entries: []rawEntry{
			{"objects/ConfigMap/credential-a.json", cm("credential-a")},
			{"objects/ConfigMap/credential-b.json", cm("credential-b")},
		}},
		"too large in total": {limits: Limits{TotalBytes: 300}, entries: []rawEntry{
			{"objects/ConfigMap/credential-a.json", cm("credential-a")},
			{"objects/ConfigMap/credential-b.json", cm("credential-b")},
		}},
		"invalid JSON":         {entries: []rawEntry{{"objects/ConfigMap/credential-a.json", []byte(`{"kind":"ConfigMap", credential-private-value`)}}},
		"newer data version":   {manifest: archive.Manifest{DataVersion: archive.DataVersion + 1}},
		"agent backup kind":    {manifest: archive.Manifest{Kind: archive.KindAgent}},
		"webhook secret alone": {entries: []rawEntry{{"objects/Secret/hook-one.json", secretJSON("Secret", "v1", "hook-one")}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			data := makeRawBackup(t, tc.manifest, tc.entries)
			_, err := Load(bytes.NewReader(data), restorePass, tc.limits)
			if err == nil {
				t.Fatal("crafted archive was accepted")
			}
			t.Logf("refused: %v", err)
			assertNoSecretValues(t, err.Error())
		})
	}
}
