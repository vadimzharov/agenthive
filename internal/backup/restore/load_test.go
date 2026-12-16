package restore

import (
	"bytes"
	"encoding/json"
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
