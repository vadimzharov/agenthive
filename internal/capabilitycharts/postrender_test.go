package capabilitycharts

import (
	"bytes"
	"strings"
	"testing"
)

func TestPostRendererKeepsPVCsAndValidatesObjects(t *testing.T) {
	renderer := PostRenderer{Namespace: "hive-test-registry"}
	input := []byte(`apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: registry-data
spec:
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 10Gi
`)
	output, err := renderer.Run(bytes.NewBuffer(input))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "helm.sh/resource-policy: keep") {
		t.Fatalf("PVC missing keep annotation:\n%s", output.String())
	}

	input = []byte(`apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: forbidden
`)
	if _, err := renderer.Run(bytes.NewBuffer(input)); err == nil || !strings.Contains(err.Error(), "DaemonSet") {
		t.Fatalf("Run error = %v, want DaemonSet validation failure", err)
	}
}
