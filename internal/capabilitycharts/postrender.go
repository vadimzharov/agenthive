package capabilitycharts

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"

	"helm.sh/helm/v3/pkg/postrender"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

const instanceIDLabel = "agenthive.io/instance-id"

type PostRenderer struct {
	Namespace string
}

var _ postrender.PostRenderer = PostRenderer{}

func (p PostRenderer) Run(manifests *bytes.Buffer) (*bytes.Buffer, error) {
	if err := ValidateManifests(p.Namespace, manifests.Bytes(), nil); err != nil {
		return nil, err
	}
	var rendered bytes.Buffer
	reader := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(manifests.Bytes())))
	for {
		doc, err := reader.Read()
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Errorf("reading rendered chart: %w", err)
		}
		if len(bytes.TrimSpace(doc)) == 0 {
			continue
		}
		obj, err := parseDocument(doc)
		if err != nil {
			return nil, err
		}
		if obj == nil {
			continue
		}
		if obj.GetKind() == "PersistentVolumeClaim" {
			annotations := obj.GetAnnotations()
			if annotations == nil {
				annotations = make(map[string]string)
			}
			annotations["helm.sh/resource-policy"] = "keep"
			obj.SetAnnotations(annotations)
		}
		if obj.GetKind() == "Deployment" || obj.GetKind() == "StatefulSet" {
			labels := obj.GetLabels()
			if labels == nil {
				labels = make(map[string]string)
			}
			if labels[instanceIDLabel] == "" {
				instanceID := extractInstanceID(p.Namespace)
				labels[instanceIDLabel] = instanceID
				obj.SetLabels(labels)
			}
		}
		encoded, err := yaml.Marshal(obj.Object)
		if err != nil {
			return nil, fmt.Errorf("encoding rendered %s/%s: %w", obj.GetKind(), obj.GetName(), err)
		}
		rendered.WriteString("---\n")
		rendered.Write(bytes.TrimSpace(encoded))
		rendered.WriteString("\n")
	}
	return &rendered, nil
}

func extractInstanceID(namespace string) string {
	parts := strings.Split(namespace, "-")
	if len(parts) >= 2 {
		return parts[1]
	}
	return namespace
}
