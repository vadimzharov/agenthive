package capabilitycharts

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
)

func TestPostRendererMetadataOnly(t *testing.T) {
	depYAML := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-deploy
spec:
  replicas: 1
  selector:
    matchLabels:
      app: test
  template:
    metadata:
      labels:
        app: test
    spec:
      containers:
        - name: test
          image: test:latest
`
	stsYAML := `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: test-sts
spec:
  replicas: 1
  selector:
    matchLabels:
      app: test
  template:
    metadata:
      labels:
        app: test
    spec:
      containers:
        - name: test
          image: test:latest
`
	for _, tc := range []struct {
		kind  string
		input string
	}{
		{"Deployment", depYAML},
		{"StatefulSet", stsYAML},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			// Parse before.
			var before appsv1.Deployment
			if tc.kind == "StatefulSet" {
				var s appsv1.StatefulSet
				if err := yaml.Unmarshal([]byte(tc.input), &s); err != nil {
					t.Fatal(err)
				}
				// Compare StatefulSet.
				renderer := PostRenderer{Namespace: "hive-test-cap", InstanceID: "testid"}
				out, err := renderer.Run(bytes.NewBuffer([]byte(tc.input)))
				if err != nil {
					t.Fatal(err)
				}
				var after appsv1.StatefulSet
				if err := yaml.Unmarshal(out.Bytes(), &after); err != nil {
					t.Fatal(err)
				}
				// spec.template and spec.selector must be byte-identical.
				beforeJSON, _ := json.Marshal(s.Spec.Template)
				afterJSON, _ := json.Marshal(after.Spec.Template)
				if !bytes.Equal(beforeJSON, afterJSON) {
					t.Error("spec.template changed by post-renderer")
				}
				beforeSel, _ := json.Marshal(s.Spec.Selector)
				afterSel, _ := json.Marshal(after.Spec.Selector)
				if !bytes.Equal(beforeSel, afterSel) {
					t.Error("spec.selector changed by post-renderer")
				}
				// metadata.labels must have instance ID.
				if after.Labels[instanceIDLabel] != "testid" {
					t.Errorf("metadata.labels missing instance ID, got %v", after.Labels)
				}
				return
			}
			if err := yaml.Unmarshal([]byte(tc.input), &before); err != nil {
				t.Fatal(err)
			}
			renderer := PostRenderer{Namespace: "hive-test-cap", InstanceID: "testid"}
			out, err := renderer.Run(bytes.NewBuffer([]byte(tc.input)))
			if err != nil {
				t.Fatal(err)
			}
			var after appsv1.Deployment
			if err := yaml.Unmarshal(out.Bytes(), &after); err != nil {
				t.Fatal(err)
			}
			beforeJSON, _ := json.Marshal(before.Spec.Template)
			afterJSON, _ := json.Marshal(after.Spec.Template)
			if !bytes.Equal(beforeJSON, afterJSON) {
				t.Error("spec.template changed by post-renderer")
			}
			beforeSel, _ := json.Marshal(before.Spec.Selector)
			afterSel, _ := json.Marshal(after.Spec.Selector)
			if !bytes.Equal(beforeSel, afterSel) {
				t.Error("spec.selector changed by post-renderer")
			}
			if after.Labels[instanceIDLabel] != "testid" {
				t.Errorf("metadata.labels missing instance ID, got %v", after.Labels)
			}
		})
	}
}

func TestPostRendererSkipsWhenNoInstanceID(t *testing.T) {
	depYAML := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-deploy
spec:
  replicas: 1
  selector:
    matchLabels:
      app: test
  template:
    metadata:
      labels:
        app: test
    spec:
      containers:
        - name: test
          image: test:latest
`
	renderer := PostRenderer{Namespace: "hive-test-cap"}
	out, err := renderer.Run(bytes.NewBuffer([]byte(depYAML)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), instanceIDLabel) {
		t.Error("post-renderer should not inject label when InstanceID is empty")
	}
}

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

func TestPostRendererStoppedSetsReplicasZero(t *testing.T) {
	depYAML := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-deploy
spec:
  replicas: 2
  selector:
    matchLabels:
      app: test
  template:
    metadata:
      labels:
        app: test
    spec:
      containers:
        - name: test
          image: test:latest
`
	stsYAML := `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: test-sts
spec:
  replicas: 3
  selector:
    matchLabels:
      app: test
  template:
    metadata:
      labels:
        app: test
    spec:
      containers:
        - name: test
          image: test:latest
`

	for _, tc := range []struct {
		kind  string
		input string
	}{
		{"Deployment", depYAML},
		{"StatefulSet", stsYAML},
	} {
		t.Run(tc.kind+"-stopped", func(t *testing.T) {
			renderer := PostRenderer{Namespace: "hive-test-cap", InstanceID: "testid", Stopped: true}
			out, err := renderer.Run(bytes.NewBuffer([]byte(tc.input)))
			if err != nil {
				t.Fatal(err)
			}
			if tc.kind == "Deployment" {
				var dep appsv1.Deployment
				if err := yaml.Unmarshal(out.Bytes(), &dep); err != nil {
					t.Fatal(err)
				}
				if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 0 {
					t.Errorf("Deployment replicas = %v, want 0 when stopped", dep.Spec.Replicas)
				}
			} else {
				var sts appsv1.StatefulSet
				if err := yaml.Unmarshal(out.Bytes(), &sts); err != nil {
					t.Fatal(err)
				}
				if sts.Spec.Replicas == nil || *sts.Spec.Replicas != 0 {
					t.Errorf("StatefulSet replicas = %v, want 0 when stopped", sts.Spec.Replicas)
				}
			}
		})
	}
}

func TestPostRendererNotStoppedKeepsReplicas(t *testing.T) {
	depYAML := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-deploy
spec:
  replicas: 2
  selector:
    matchLabels:
      app: test
  template:
    metadata:
      labels:
        app: test
    spec:
      containers:
        - name: test
          image: test:latest
`
	renderer := PostRenderer{Namespace: "hive-test-cap", InstanceID: "testid", Stopped: false}
	out, err := renderer.Run(bytes.NewBuffer([]byte(depYAML)))
	if err != nil {
		t.Fatal(err)
	}
	var dep appsv1.Deployment
	if err := yaml.Unmarshal(out.Bytes(), &dep); err != nil {
		t.Fatal(err)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 2 {
		t.Errorf("Deployment replicas = %v, want 2 when not stopped", dep.Spec.Replicas)
	}
}
